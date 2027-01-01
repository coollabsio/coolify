package nodetrust

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/phptime"
	"app/internal/workload"
	"app/models"
)

const lockKey = "flux:ca-rotation"

func inProgress(status string) bool {
	switch status {
	case RotationDistributing, RotationSwitched, RotationRetiring, RotationCancelling:
		return true
	}
	return false
}

// latestRotation is FluxCaRotation::query()->latest('id')->first().
func latestRotation(ctx context.Context) (*models.FluxCaRotation, error) {
	return models.First[models.FluxCaRotation](ctx, "id DESC", "true")
}

// currentRotation is the rotation in progress, if there is one.
func currentRotation(ctx context.Context) (*models.FluxCaRotation, error) {
	return models.First[models.FluxCaRotation](ctx, "id DESC",
		"status IN ('distributing','switched','retiring','cancelling')")
}

// targetBundleVersion is FluxCaRotation::targetBundleVersion().
func targetBundleVersion(rotation *models.FluxCaRotation) int64 {
	if rotation.Status == RotationDistributing || rotation.Status == RotationSwitched {
		return rotation.DualBundleVersion
	}
	if rotation.FinalBundleVersion != nil {
		return *rotation.FinalBundleVersion
	}
	return 0
}

// trustedAuthorityIDs is FluxCaRotation::trustedAuthorityIds().
func trustedAuthorityIDs(rotation *models.FluxCaRotation) []int64 {
	switch rotation.Status {
	case RotationDistributing, RotationSwitched:
		return []int64{rotation.FromCertificateAuthorityID, rotation.ToCertificateAuthorityID}
	case RotationRetiring, RotationCompleted:
		return []int64{rotation.ToCertificateAuthorityID}
	default:
		return []int64{rotation.FromCertificateAuthorityID}
	}
}

func normalizeCertificate(certificate string) string {
	return strings.TrimRight(certificate, " \t\r\n") + "\n"
}

// ensureAuthorityLocked is EnsureFluxCertificateAuthority::handle(). The caller holds a transaction.
func ensureAuthorityLocked(u *apiwrite.Unit) (*models.FluxCertificateAuthority, error) {
	settings, err := models.Lock[models.InstanceSettings](u.Ctx, 0)
	if err != nil {
		return nil, err
	}
	if settings == nil {
		return nil, sql.ErrNoRows
	}
	authority, err := models.First[models.FluxCertificateAuthority](u.Ctx, "", "state='active'")
	if err != nil || authority != nil {
		return authority, err
	}
	return createAuthority(u, StateActive)
}

// createAuthority makes the next CA. It is trusted by Nodes before it signs a certificate.
func createAuthority(u *apiwrite.Unit, state string) (*models.FluxCertificateAuthority, error) {
	issued, err := issueAuthority(u.Now())
	if err != nil {
		return nil, err
	}
	last, err := models.First[models.FluxCertificateAuthority](u.Ctx, "version DESC", "true")
	if err != nil {
		return nil, err
	}
	version := int64(1)
	if last != nil {
		version = last.Version + 1
	}
	return models.Create[models.FluxCertificateAuthority](u.Ctx, apiwrite.M(
		"version", version, "certificate_pem", issued.certificatePEM, "private_key_pem", issued.privateKeyPEM,
		"fingerprint", issued.fingerprint, "serial_number", issued.serialNumber,
		"valid_from", issued.notBefore, "valid_until", issued.notAfter, "state", state))
}

// resolveBundleLocked is ResolveFluxTrustBundle::handle(). The caller holds a transaction.
func resolveBundleLocked(u *apiwrite.Unit) (Bundle, error) {
	rotation, err := latestRotation(u.Ctx)
	if err != nil {
		return Bundle{}, err
	}
	if rotation == nil {
		authority, err := ensureAuthorityLocked(u)
		if err != nil {
			return Bundle{}, err
		}
		if authority == nil {
			return Bundle{}, errors.New("The Flux trust bundle cannot be resolved.")
		}
		return Bundle{Version: authority.Version, CertificatePEM: normalizeCertificate(authority.CertificatePEM),
			Fingerprints: []string{authority.Fingerprint}}, nil
	}
	version := targetBundleVersion(rotation)
	if version < 1 {
		return Bundle{}, errors.New("The Flux trust bundle cannot be resolved.")
	}
	ids := trustedAuthorityIDs(rotation)
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	condition := "id=$1"
	if len(ids) == 2 && args[0] != args[1] {
		condition = "id IN ($1,$2)"
	} else if len(ids) == 2 {
		args = args[:1]
	}
	authorities, err := models.List[models.FluxCertificateAuthority](u.Ctx, "version", condition, args...)
	if err != nil {
		return Bundle{}, err
	}
	if len(authorities) == 0 {
		return Bundle{}, errors.New("The Flux trust bundle cannot be resolved.")
	}
	var bundle strings.Builder
	fingerprints := make([]string, 0, len(authorities))
	for _, authority := range authorities {
		bundle.WriteString(normalizeCertificate(authority.CertificatePEM))
		fingerprints = append(fingerprints, authority.Fingerprint)
	}
	return Bundle{Version: version, CertificatePEM: bundle.String(), Fingerprints: fingerprints}, nil
}

// blockingNodes are the usable Nodes that have not acknowledged the bundle the next step needs.
func blockingNodes(ctx context.Context, rotation *models.FluxCaRotation) ([]*models.Node, error) {
	if rotation == nil || rotation.Status == RotationSwitched || !inProgress(rotation.Status) {
		return nil, nil
	}
	return models.List[models.Node](ctx, "name",
		"is_usable AND (flux_trust_bundle_version IS NULL OR flux_trust_bundle_version < $1)", targetBundleVersion(rotation))
}

func ensureNotBlocked(ctx context.Context, rotation *models.FluxCaRotation, force bool, step string) (int, error) {
	blocking, err := blockingNodes(ctx, rotation)
	if err != nil {
		return 0, err
	}
	if len(blocking) > 0 && !force {
		shown := min(len(blocking), 10)
		names := make([]string, 0, shown)
		for _, node := range blocking[:shown] {
			names = append(names, node.Name)
		}
		more := ""
		if len(blocking) > 10 {
			more = ", ..."
		}
		return 0, &workload.Refusal{Message: fmt.Sprintf(
			"Cannot %s: %d cluster server(s) have not acknowledged trust bundle %d: %s%s. Wait for them to reconnect, or force this step and repair trust on them over SSH.",
			step, len(blocking), targetBundleVersion(rotation), strings.Join(names, ", "), more)}
	}
	return len(blocking), nil
}

func isoPtr(at *time.Time) *string {
	if at == nil {
		return nil
	}
	value := phptime.ISO(*at)
	return &value
}

// readStatusLocked is the read of RotateFluxCertificateAuthority::status().
func readStatusLocked(ctx context.Context, s *apiwrite.Service) (Status, error) {
	var result Status
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		bundle, err := resolveBundleLocked(u)
		if err != nil {
			return err
		}
		result.BundleVersion = bundle.Version
		rotation, err := latestRotation(u.Ctx)
		if err != nil {
			return err
		}
		target := bundle.Version
		var rotationStatus *RotationStatus
		if rotation != nil {
			if inProgress(rotation.Status) {
				target = targetBundleVersion(rotation)
			}
			from, err := models.Find[models.FluxCertificateAuthority](u.Ctx, rotation.FromCertificateAuthorityID)
			if err != nil {
				return err
			}
			to, err := models.Find[models.FluxCertificateAuthority](u.Ctx, rotation.ToCertificateAuthorityID)
			if err != nil {
				return err
			}
			var fromFingerprint, toFingerprint *string
			if from != nil {
				value := from.Fingerprint
				fromFingerprint = &value
			}
			if to != nil {
				value := to.Fingerprint
				toFingerprint = &value
			}
			rotationStatus = &RotationStatus{
				UUID: rotation.UUID, Status: rotation.Status, InProgress: inProgress(rotation.Status),
				TargetBundleVersion: targetBundleVersion(rotation), DualBundleVersion: rotation.DualBundleVersion,
				FinalBundleVersion: rotation.FinalBundleVersion, FromFingerprint: fromFingerprint, ToFingerprint: toFingerprint,
				SwitchForced: rotation.SwitchForced, CompletionForced: rotation.CompletionForced,
				LastError: rotation.LastError, StartedAt: isoPtr(rotation.CreatedAt), SwitchedAt: isoPtr(rotation.SwitchedAt),
				CompletedAt: isoPtr(rotation.CompletedAt),
			}
			if inProgress(rotation.Status) {
				next := ""
				switch rotation.Status {
				case RotationDistributing:
					next = "switch"
				case RotationSwitched:
					next = "retire"
				case RotationRetiring:
					next = "complete"
				case RotationCancelling:
					next = "finish_cancel"
				}
				if next != "" {
					result.NextStep = &next
				}
			}
		}
		result.Rotation = rotationStatus

		blocking, err := blockingNodes(u.Ctx, rotation)
		if err != nil {
			return err
		}
		blockingIDs := map[int64]bool{}
		for _, node := range blocking {
			blockingIDs[node.ID] = true
		}
		result.Blocking = len(blocking)

		nodes, err := models.List[models.Node](u.Ctx, "name", "true")
		if err != nil {
			return err
		}
		teams := map[int64]*string{}
		result.Nodes = make([]NodeStatus, 0, len(nodes))
		for _, node := range nodes {
			teamName, known := teams[node.TeamID]
			if !known {
				team, err := models.Find[models.Team](u.Ctx, node.TeamID)
				if err != nil {
					return err
				}
				if team != nil {
					name := team.Name
					teamName = &name
				}
				teams[node.TeamID] = teamName
			}
			list, capabilityKnown := node.SentinelCapabilities.Decode().([]any)
			supported := slices.Contains(list, any(Capability))
			var supportsUpdate *bool
			if capabilityKnown {
				value := supported
				supportsUpdate = &value
			}
			var version *int64
			if node.FluxTrustBundleVersion != nil {
				value := *node.FluxTrustBundleVersion
				version = &value
			}
			var errorText *string
			if node.FluxTrustBundleError != nil {
				value := *node.FluxTrustBundleError
				errorText = &value
			}
			result.Nodes = append(result.Nodes, NodeStatus{
				UUID: node.UUID, Name: node.Name, Team: teamName, IsUsable: node.IsUsable,
				Connected: node.IsReachable, SupportsUpdate: supportsUpdate, Version: version,
				Acknowledged: version != nil && *version >= target, AcknowledgedAt: isoPtr(node.FluxTrustBundleAcknowledgedAt),
				Error: errorText, Blocking: blockingIDs[node.ID],
			})
		}
		return nil
	})
	return result, err
}

func dispatchDistribution(u *apiwrite.Unit) {
	u.Dispatch(handoff.Job{Class: JobClass, Args: handoff.Args{"nodeId": nil}})
}

func dispatchNodeDistribution(u *apiwrite.Unit, nodeID int64) {
	u.Dispatch(DistributeJob(&nodeID))
}
