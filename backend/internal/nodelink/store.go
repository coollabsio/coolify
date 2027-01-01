package nodelink

import (
	"context"
	"crypto/subtle"
	"log"
	"time"

	"app/internal/apiwrite"
	"app/models"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

func (s *Server) unit(ctx context.Context, fn func(u *apiwrite.Unit) error) error {
	ctx, cancel := context.WithTimeout(ctx, databaseTime)
	defer cancel()
	return s.service.InTx(ctx, fn)
}

func (s *Server) inUse(ctx context.Context) (used bool, err error) {
	err = s.unit(ctx, func(u *apiwrite.Unit) (err error) {
		used, err = InUse(u.Ctx)
		return err
	})
	return used, err
}

// ReloadCertificate uses a new certificate for the next connections. Without it, the server loads it within a minute.
func (s *Server) ReloadCertificate(ctx context.Context) error { return s.refreshCertificate(ctx) }

func (s *Server) refreshCertificate(ctx context.Context) error {
	return s.unit(ctx, func(u *apiwrite.Unit) error {
		certificate, err := serverCertificate(u.Ctx, u.Crypt)
		if err != nil {
			return err
		}
		u.AfterCommit(func(context.Context) error {
			s.certificate.Store(certificate)
			return nil
		})
		return nil
	})
}

// allowed tells whether the Node exists and still has the token of the credential.
func (s *Server) allowed(ctx context.Context, sender claims) (allowed bool, err error) {
	err = s.unit(ctx, func(u *apiwrite.Unit) error {
		node, err := models.First[models.Node](u.Ctx, "", "uuid=$1", sender.node)
		if err != nil || node == nil {
			return err
		}
		hash := tokenHash(u.Crypt, node)
		allowed = hash != "" && subtle.ConstantTimeCompare([]byte(hash), []byte(sender.tokenHash)) == 1
		return nil
	})
	return allowed, err
}

// connected stores what Sentinel tells in its first message. The writes are quiet, because a Node connects again every few minutes.
func (s *Server) connected(ctx context.Context, uuid string, hello *controlv1.Hello, accepted []string) error {
	return s.unit(ctx, func(u *apiwrite.Unit) error {
		node, err := models.Load[models.Node](u.Ctx, "uuid=$1", uuid)
		if err != nil || node == nil {
			return err
		}
		capabilities := make([]any, len(accepted))
		for i, capability := range accepted {
			capabilities[i] = capability
		}
		values := apiwrite.M("is_reachable", true, "sentinel_version", hello.GetSentinelVersion(), "sentinel_capabilities", capabilities)
		if bundle := int64(hello.GetTrustBundleVersion()); bundle > 0 && (node.FluxTrustBundleVersion == nil || *node.FluxTrustBundleVersion != bundle) {
			values.Set("flux_trust_bundle_version", bundle)
			values.Set("flux_trust_bundle_acknowledged_at", u.Now())
		}
		return models.UpdateQuietly(u.Ctx, node, values)
	})
}

func (s *Server) markOffline(uuid string) {
	if s.service.Cloud {
		return // The Node can be connected to another host, which this one does not know yet.
	}
	err := s.unit(context.WithoutCancel(s.stopping), func(u *apiwrite.Unit) error {
		node, err := models.Load[models.Node](u.Ctx, "uuid=$1", uuid)
		// The Node can connect again while this waits for the row.
		if err != nil || node == nil || !node.IsReachable || s.connections.get(uuid) != nil {
			return err
		}
		log.Printf("nodes: %s is not connected", uuid)
		return models.UpdateQuietly(u.Ctx, node, apiwrite.M("is_reachable", false))
	})
	if err != nil {
		log.Printf("WARN  nodes: cannot mark %s as unreachable: %v", uuid, err)
	}
}

// NewCredential returns the credential for the next connection of the Node and its end.
func NewCredential(u *apiwrite.Unit, node *models.Node) (credential string, until time.Time) {
	until = u.Now().Add(CredentialLifetime).Truncate(time.Second)
	return Credential(u.Crypt, node, until), until
}
