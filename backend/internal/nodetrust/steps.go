package nodetrust

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"time"

	"app/internal/apiwrite"
	"app/internal/nodelink"
	"app/internal/workload"
	"app/models"
)

const settleTime = 2 * time.Minute

// recordableError marks a failure that belongs in the last_error of the rotation.
type recordableError struct{ err error }

func (e *recordableError) Error() string { return e.err.Error() }
func (e *recordableError) Unwrap() error { return e.err }

func locked(ctx context.Context, s *apiwrite.Service, fn func(context.Context) error) error {
	cache, err := s.Cache()
	if err != nil {
		return err
	}
	release, ok, err := cache.Lock(ctx, lockKey, 15*time.Minute)
	if err != nil {
		return err
	}
	if !ok {
		return &workload.Refusal{Message: "Another Flux CA rotation step is running. Try again shortly."}
	}
	defer release()
	return fn(ctx)
}

func startRotation(ctx context.Context, s *apiwrite.Service, userID *int64) (*models.FluxCaRotation, error) {
	var rotation *models.FluxCaRotation
	err := locked(ctx, s, func(ctx context.Context) error {
		if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
			_, err := ensureAuthorityLocked(u)
			return err
		}); err != nil {
			return err
		}
		return s.InTx(ctx, func(u *apiwrite.Unit) error {
			settings, err := models.Lock[models.InstanceSettings](u.Ctx, 0)
			if err != nil {
				return err
			}
			if settings == nil {
				return sql.ErrNoRows
			}
			current, err := currentRotation(u.Ctx)
			if err != nil {
				return err
			}
			if current != nil {
				return &workload.Refusal{Message: "A Flux CA rotation is already in progress."}
			}
			bundle, err := resolveBundleLocked(u)
			if err != nil {
				return err
			}
			previous, err := models.First[models.FluxCertificateAuthority](u.Ctx, "", "state='active'")
			if err != nil {
				return err
			}
			if previous == nil {
				return errors.New("the installation certificate authority does not exist")
			}
			next, err := createAuthority(u, StatePending)
			if err != nil {
				return err
			}
			var startedBy any
			if userID != nil {
				startedBy = *userID
			}
			rotation, err = models.Create[models.FluxCaRotation](u.Ctx, apiwrite.M(
				"from_certificate_authority_id", previous.ID, "to_certificate_authority_id", next.ID,
				"status", RotationDistributing, "dual_bundle_version", bundle.Version+1, "started_by", startedBy))
			if err != nil {
				return err
			}
			dispatchDistribution(u)
			return nil
		})
	})
	return rotation, err
}

func advanceRotation(ctx context.Context, s *apiwrite.Service, force bool) (*models.FluxCaRotation, error) {
	var rotation *models.FluxCaRotation
	err := locked(ctx, s, func(ctx context.Context) error {
		var id int64
		var status string
		if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
			current, err := currentRotation(u.Ctx)
			if err != nil {
				return err
			}
			if current == nil {
				return &workload.Refusal{Message: "No Flux CA rotation is in progress."}
			}
			id, status = current.ID, current.Status
			return nil
		}); err != nil {
			return err
		}
		var err error
		switch status {
		case RotationDistributing:
			rotation, err = switchAuthority(ctx, s, id, force)
		case RotationSwitched:
			rotation, err = startRetirement(ctx, s, id)
		case RotationRetiring, RotationCancelling:
			rotation, err = finishRotation(ctx, s, id, force)
		default:
			return &workload.Refusal{Message: "No Flux CA rotation is in progress."}
		}
		return err
	})
	return rotation, err
}

func switchAuthority(ctx context.Context, s *apiwrite.Service, id int64, force bool) (*models.FluxCaRotation, error) {
	var (
		next          *models.FluxCertificateAuthority
		candidate     *issuedCertificate
		identities    []string
		blockingCount int
		activeID      int64
		hasActive     bool
		nextAuthority *models.FluxCertificateAuthority
		previousAuth  *models.FluxCertificateAuthority
	)
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		settings, err := models.Lock[models.InstanceSettings](u.Ctx, 0)
		if err != nil {
			return err
		}
		if settings == nil {
			return sql.ErrNoRows
		}
		rotation, err := models.Lock[models.FluxCaRotation](u.Ctx, id)
		if err != nil {
			return err
		}
		if rotation == nil || rotation.Status != RotationDistributing {
			return &workload.Refusal{Message: "No Flux CA rotation is in progress."}
		}
		blockingCount, err = ensureNotBlocked(u.Ctx, rotation, force, "switch to the new CA")
		if err != nil {
			return err
		}
		previousAuth, err = models.Find[models.FluxCertificateAuthority](u.Ctx, rotation.FromCertificateAuthorityID)
		if err != nil {
			return err
		}
		nextAuthority, err = models.Find[models.FluxCertificateAuthority](u.Ctx, rotation.ToCertificateAuthorityID)
		if err != nil {
			return err
		}
		if previousAuth == nil || nextAuthority == nil {
			return &recordableError{errors.New("The certificate authority of the rotation does not exist.")}
		}
		active, err := models.First[models.FluxCertificate](u.Ctx, "id DESC", "state='active'")
		if err != nil {
			return err
		}
		if active != nil {
			hasActive = true
			activeID = active.ID
			identities = certificateIdentities(active)
		}
		if len(identities) == 0 {
			address, err := nodelink.PublicURL(u.Ctx)
			if err != nil {
				return &recordableError{err}
			}
			identities = []string{address.Hostname()}
		}
		next = nextAuthority
		if active == nil || active.CertificateAuthorityID != next.ID {
			candidate, err = issueServerCertificate(next, u.Crypt, identities, u.Now())
			if err != nil {
				return &recordableError{err}
			}
		}
		return nil
	})
	if err != nil {
		var recordable *recordableError
		if errors.As(err, &recordable) {
			message := limitText(recordable.Error(), 1000)
			_ = setRotationError(ctx, s, id, message)
			return nil, &workload.Refusal{Message: recordable.Error()}
		}
		return nil, err
	}

	var rotation *models.FluxCaRotation
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		settings, err := models.Lock[models.InstanceSettings](u.Ctx, 0)
		if err != nil {
			return err
		}
		if settings == nil {
			return sql.ErrNoRows
		}
		rotation, err = models.Lock[models.FluxCaRotation](u.Ctx, id)
		if err != nil {
			return err
		}
		if rotation == nil || rotation.Status != RotationDistributing {
			return &workload.Refusal{Message: "The rotation state changed. Reload the page."}
		}
		current, err := models.First[models.FluxCertificate](u.Ctx, "id DESC", "state='active'")
		if err != nil {
			return err
		}
		currentID := int64(0)
		if current != nil {
			currentID = current.ID
		}
		if (hasActive && currentID != activeID) || (!hasActive && current != nil) {
			return &workload.Refusal{Message: "The server certificate changed during the rotation. Try again shortly."}
		}
		if candidate != nil {
			version := int64(1)
			if current != nil {
				version = current.Version + 1
				if err := models.Update(u.Ctx, current, apiwrite.M("state", "previous")); err != nil {
					return err
				}
			}
			list := make([]any, len(identities))
			for i, identity := range identities {
				list[i] = identity
			}
			if _, err := models.Create[models.FluxCertificate](u.Ctx, apiwrite.M(
				"certificate_authority_id", next.ID, "version", version,
				"certificate_pem", candidate.certificatePEM, "private_key_pem", candidate.privateKeyPEM,
				"fingerprint", candidate.fingerprint, "serial_number", candidate.serialNumber,
				"identities", list, "valid_from", candidate.notBefore, "valid_until", candidate.notAfter, "state", "active")); err != nil {
				return err
			}
		}
		previous, err := models.Lock[models.FluxCertificateAuthority](u.Ctx, previousAuth.ID)
		if err != nil {
			return err
		}
		nextCA, err := models.Lock[models.FluxCertificateAuthority](u.Ctx, nextAuthority.ID)
		if err != nil {
			return err
		}
		if previous == nil || nextCA == nil {
			return &workload.Refusal{Message: "The certificate authority of the rotation does not exist."}
		}
		if err := models.Update(u.Ctx, previous, apiwrite.M("state", StateSuperseded)); err != nil {
			return err
		}
		if err := models.Update(u.Ctx, nextCA, apiwrite.M("state", StateActive)); err != nil {
			return err
		}
		return models.Update(u.Ctx, rotation, apiwrite.M(
			"status", RotationSwitched, "switched_at", u.Now(), "switch_forced", blockingCount > 0, "last_error", nil))
	})
	if err != nil {
		return nil, err
	}
	if err := ReloadCertificate(ctx); err != nil {
		_ = setRotationError(ctx, s, id, limitText(err.Error(), 1000))
		return nil, &workload.Refusal{Message: "The server could not load the new certificate. Continue the rotation to try again."}
	}
	return rotation, nil
}

func startRetirement(ctx context.Context, s *apiwrite.Service, id int64) (*models.FluxCaRotation, error) {
	if err := ReloadCertificate(ctx); err != nil {
		_ = setRotationError(ctx, s, id, limitText(err.Error(), 1000))
		return nil, &workload.Refusal{Message: "The server could not load the active certificate. Try again shortly."}
	}
	var rotation *models.FluxCaRotation
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		rotation, err = models.Lock[models.FluxCaRotation](u.Ctx, id)
		if err != nil {
			return err
		}
		if rotation == nil || rotation.Status != RotationSwitched {
			return &workload.Refusal{Message: "The rotation state changed. Reload the page."}
		}
		// Each other "coolify server" loads the new certificate within a minute. A Node that no longer trusts the old authority
		// could not connect to a server that still has the old one.
		if rotation.SwitchedAt != nil && u.Now().Sub(*rotation.SwitchedAt) < settleTime {
			return &workload.Refusal{Message: "Wait two minutes after the change of the certificate authority, then continue."}
		}
		if err := models.Update(u.Ctx, rotation, apiwrite.M(
			"status", RotationRetiring, "final_bundle_version", rotation.DualBundleVersion+1,
			"retirement_started_at", u.Now(), "last_error", nil)); err != nil {
			return err
		}
		dispatchDistribution(u)
		return nil
	})
	return rotation, err
}

func finishRotation(ctx context.Context, s *apiwrite.Service, id int64, force bool) (*models.FluxCaRotation, error) {
	var rotation *models.FluxCaRotation
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		rotation, err = models.Lock[models.FluxCaRotation](u.Ctx, id)
		if err != nil {
			return err
		}
		if rotation == nil || (rotation.Status != RotationRetiring && rotation.Status != RotationCancelling) {
			return &workload.Refusal{Message: "The rotation state changed. Reload the page."}
		}
		return finishLocked(u, rotation, force)
	})
	return rotation, err
}

func finishLocked(u *apiwrite.Unit, rotation *models.FluxCaRotation, force bool) error {
	retiring := rotation.Status == RotationRetiring
	step := "finish the cancel"
	if retiring {
		step = "retire the old CA"
	}
	blockingCount, err := ensureNotBlocked(u.Ctx, rotation, force, step)
	if err != nil {
		return err
	}
	if retiring {
		previous, err := models.Lock[models.FluxCertificateAuthority](u.Ctx, rotation.FromCertificateAuthorityID)
		if err != nil {
			return err
		}
		if previous == nil {
			return errors.New("the certificate authority of the rotation does not exist")
		}
		if err := eraseKey(u, previous, StateRetired); err != nil {
			return err
		}
	}
	status := RotationCancelled
	if retiring {
		status = RotationCompleted
	}
	return models.Update(u.Ctx, rotation, apiwrite.M(
		"status", status, "completed_at", u.Now(), "completion_forced", blockingCount > 0, "last_error", nil))
}

func eraseKey(u *apiwrite.Unit, authority *models.FluxCertificateAuthority, state string) error {
	return models.Update(u.Ctx, authority, apiwrite.M("state", state, "private_key_pem", ""))
}

func cancelRotation(ctx context.Context, s *apiwrite.Service) (*models.FluxCaRotation, error) {
	var id int64
	err := locked(ctx, s, func(ctx context.Context) error {
		return s.InTx(ctx, func(u *apiwrite.Unit) error {
			rotation, err := currentRotation(u.Ctx)
			if err != nil {
				return err
			}
			if rotation == nil {
				return &workload.Refusal{Message: "No Flux CA rotation is in progress."}
			}
			if rotation.Status != RotationDistributing {
				return &workload.Refusal{Message: "The new Flux CA already signs the Flux certificate. Finish the rotation instead."}
			}
			id = rotation.ID
			next, err := models.Lock[models.FluxCertificateAuthority](u.Ctx, rotation.ToCertificateAuthorityID)
			if err != nil {
				return err
			}
			if next == nil {
				return errors.New("the certificate authority of the rotation does not exist")
			}
			if err := eraseKey(u, next, StateDiscarded); err != nil {
				return err
			}
			if err := models.Update(u.Ctx, rotation, apiwrite.M(
				"status", RotationCancelling, "final_bundle_version", rotation.DualBundleVersion+1,
				"cancelled_at", u.Now(), "last_error", nil)); err != nil {
				return err
			}
			dispatchDistribution(u)
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	if err := finishCancelWhenAcknowledged(ctx, s); err != nil {
		log.Printf("WARN  nodetrust: cannot close the cancelled rotation: %v", err)
	}
	read := s.Context(ctx)
	return models.Find[models.FluxCaRotation](read, id)
}

func setRotationError(ctx context.Context, s *apiwrite.Service, id int64, message string) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		rotation, err := models.Find[models.FluxCaRotation](u.Ctx, id)
		if err != nil || rotation == nil {
			return err
		}
		return models.UpdateQuietly(u.Ctx, rotation, apiwrite.M("last_error", message))
	})
}

// finishCancelWhenAcknowledged closes a cancel once every usable Node trusts only the old CA again.
func finishCancelWhenAcknowledged(ctx context.Context, s *apiwrite.Service) error {
	read := s.Context(ctx)
	rotation, err := currentRotation(read)
	if err != nil || rotation == nil || rotation.Status != RotationCancelling {
		return err
	}
	blocking, err := blockingNodes(read, rotation)
	if err != nil || len(blocking) > 0 {
		return err
	}
	cache, err := s.Cache()
	if err != nil {
		return err
	}
	release, ok, err := cache.Lock(ctx, lockKey, 15*time.Minute)
	if err != nil || !ok {
		return err
	}
	defer release()
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		current, err := currentRotation(u.Ctx)
		if err != nil || current == nil || current.Status != RotationCancelling {
			return err
		}
		blocking, err := blockingNodes(u.Ctx, current)
		if err != nil || len(blocking) > 0 {
			return err
		}
		return finishLocked(u, current, false)
	})
}

func runStep(ctx context.Context, s *apiwrite.Service, step string, userID *int64) (string, error) {
	var message string
	var err error
	switch step {
	case StepStart:
		_, err = startRotation(ctx, s, userID)
		message = "Flux CA rotation started. Cluster servers are receiving the dual-CA trust bundle."
	case StepContinue:
		_, err = advanceRotation(ctx, s, false)
		message = "Flux CA rotation advanced."
	case StepForceContinue:
		_, err = advanceRotation(ctx, s, true)
		message = "Flux CA rotation advanced. Repair trust on cluster servers that had not acknowledged the bundle."
	case StepCancel:
		_, err = cancelRotation(ctx, s)
		message = "Flux CA rotation cancelled. Cluster servers are receiving a bundle with the old CA only."
	case StepRetryDelivery:
		err = s.InTx(ctx, func(u *apiwrite.Unit) error {
			dispatchDistribution(u)
			return nil
		})
		message = "Trust bundle delivery queued for connected cluster servers."
	default:
		return "", &workload.Refusal{Message: "Unknown trust step."}
	}
	if err != nil {
		return "", err
	}
	return message, nil
}

// onConnected is the trust part of the connected event: a Node that was offline receives the newer bundle, and a cancel
// closes when the last Node acknowledged the old bundle.
func onConnected(ctx context.Context, s *apiwrite.Service, nodeUUID string) error {
	hasRotation := false
	if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		node, err := models.First[models.Node](u.Ctx, "", "uuid=$1", nodeUUID)
		if err != nil || node == nil {
			return err
		}
		hasRotation, err = models.Exists[models.FluxCaRotation](u.Ctx, "true")
		if err != nil || !hasRotation {
			return err
		}
		bundle, err := resolveBundleLocked(u)
		if err != nil {
			return err
		}
		if node.FluxTrustBundleVersion == nil || *node.FluxTrustBundleVersion < bundle.Version {
			dispatchNodeDistribution(u, node.ID)
		}
		return nil
	}); err != nil {
		return err
	}
	if hasRotation {
		return finishCancelWhenAcknowledged(ctx, s)
	}
	return nil
}

func limitText(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "..."
}
