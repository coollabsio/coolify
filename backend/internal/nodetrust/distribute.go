package nodetrust

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/nodelink"
	"app/models"

	"github.com/coollabsio/sentinel/protocol/controlv1"
)

const unsupportedMessage = "Sentinel cannot receive trust bundles over Flux. Upgrade Sentinel or repair trust over SSH."

func distribute(ctx context.Context, s *apiwrite.Service, node *models.Node) (string, error) {
	if node == nil {
		return OutcomeOffline, nil
	}
	var bundle Bundle
	if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		bundle, err = resolveBundleLocked(u)
		return err
	}); err != nil {
		return "", err
	}
	read := s.Context(ctx)
	current, err := models.Find[models.Node](read, node.ID)
	if err != nil {
		return "", err
	}
	if current == nil {
		return OutcomeOffline, nil
	}
	node = current
	if node.FluxTrustBundleVersion != nil && *node.FluxTrustBundleVersion >= bundle.Version {
		return OutcomeCurrent, nil
	}
	if !node.IsReachable {
		return OutcomeOffline, nil
	}
	list, known := node.SentinelCapabilities.Decode().([]any)
	supported := slices.Contains(list, any(Capability))
	if !known || !supported {
		if err := recordNodeError(ctx, s, node.ID, unsupportedMessage); err != nil {
			return "", err
		}
		return OutcomeUnsupported, nil
	}
	if len(bundle.CertificatePEM) > MaxBundleBytes {
		return "", errors.New("The Flux trust bundle exceeds the size limit.")
	}
	sendCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	command := &controlv1.Command{
		CommandType: Capability,
		Payload: &controlv1.Command_TrustBundleUpdate{TrustBundleUpdate: &controlv1.TrustBundleUpdateRequest{
			Version: uint64(bundle.Version), BundlePem: bundle.CertificatePEM,
		}},
	}
	result, err := nodelink.Send(sendCtx, nodelink.NewClient(config.Get().Nodes.Socket), node.UUID, command)
	if err != nil {
		switch {
		case errors.Is(err, nodelink.ErrOffline), errors.Is(err, nodelink.ErrDisconnected),
			errors.Is(err, nodelink.ErrOutcomeUnknown), errors.Is(err, context.DeadlineExceeded):
			return OutcomeOffline, nil
		case errors.Is(err, nodelink.ErrUnsupported):
			if err := recordNodeError(ctx, s, node.ID, unsupportedMessage); err != nil {
				return "", err
			}
			return OutcomeUnsupported, nil
		default:
			message := "Trust bundle update failed: " + limitText(strings.TrimSpace(err.Error()), 400)
			if err := recordNodeError(ctx, s, node.ID, message); err != nil {
				return "", err
			}
			return OutcomeFailed, nil
		}
	}
	answer := result.GetTrustBundleUpdate()
	if answer == nil || int64(answer.GetInstalledVersion()) != bundle.Version {
		if err := recordNodeError(ctx, s, node.ID, "Flux returned an invalid trust bundle acknowledgement."); err != nil {
			return "", err
		}
		return OutcomeFailed, nil
	}
	if err := recordInstalledVersion(ctx, s, node.ID, bundle.Version); err != nil {
		return "", err
	}
	if err := finishCancelWhenAcknowledged(ctx, s); err != nil {
		log.Printf("WARN  nodetrust: cannot close the cancelled rotation: %v", err)
	}
	return OutcomeAcknowledged, nil
}

func recordNodeError(ctx context.Context, s *apiwrite.Service, nodeID int64, message string) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		node, err := models.Lock[models.Node](u.Ctx, nodeID)
		if err != nil || node == nil {
			return err
		}
		return models.UpdateQuietly(u.Ctx, node, apiwrite.M("flux_trust_bundle_error", limitText(message, 490)))
	})
}

func recordInstalledVersion(ctx context.Context, s *apiwrite.Service, nodeID, version int64) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		node, err := models.Lock[models.Node](u.Ctx, nodeID)
		if err != nil || node == nil {
			return err
		}
		values := apiwrite.M("flux_trust_bundle_acknowledged_at", u.Now(), "flux_trust_bundle_error", nil)
		if node.FluxTrustBundleVersion == nil || *node.FluxTrustBundleVersion <= version {
			values.Set("flux_trust_bundle_version", version)
		}
		return models.UpdateQuietly(u.Ctx, node, values)
	})
}
