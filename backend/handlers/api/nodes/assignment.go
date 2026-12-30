// Package nodes has the API routes of Nodes, the servers of clusters.
package nodes

import (
	"crypto/subtle"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/cryptreader"
	"app/internal/nodelink"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
)

// Assignment tells the Sentinel of a Node where to connect, with a short credential. The Sentinel token of the Node is the login.
func Assignment(c *apiwrite.Call) (*apiwrite.Response, error) {
	if used, err := nodelink.InUse(c.Ctx); err != nil {
		return nil, err
	} else if !used {
		return apiwrite.Message(404, "Not found.")
	}
	node, err := sender(c)
	if err != nil {
		return nil, err
	}
	if node == nil {
		return apiwrite.Message(401, "Unauthorized")
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	// The capabilities follow on the connection, so this route does not need them.
	if errs := in.Validate(nil, apiwrite.F("protocol_min", "required|integer|min:1"), apiwrite.F("protocol_max", "required|integer|min:1"),
		apiwrite.F("trust_bundle_version", "integer|min:1")); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if _, ok := protocol.SelectProtocol(protocol.ProtocolMin, protocol.ProtocolMax, uint32(apiwrite.Int(in.Get("protocol_min"))), uint32(apiwrite.Int(in.Get("protocol_max")))); !ok {
		return apiwrite.Message(409, "Incompatible Sentinel control protocol.")
	}
	installed := node.FluxTrustBundleVersion
	if in.Has("trust_bundle_version") {
		installed = new(apiwrite.Int(in.Get("trust_bundle_version")))
	}
	bundle, err := nodelink.TrustBundleVersion(c.Ctx, installed)
	if err != nil {
		return nil, err
	}
	address, err := nodelink.PublicURL(c.Ctx)
	if err != nil {
		return nil, err
	}
	credential, until := nodelink.NewCredential(c.Unit, node)
	return apiwrite.JSON(200, apiwrite.M(
		"enabled", true, "server_id", node.UUID, "flux_url", address.String(), "credential", credential, "credential_expires_at", until.Format(time.RFC3339),
		"protocol_min", int64(protocol.ProtocolMin), "protocol_max", int64(protocol.ProtocolMax), "heartbeat_interval_seconds", int64(30), "trust_bundle_version", bundle,
	))
}

// sender is the Node of the token. It is nil for an invalid token, and on Coolify Cloud for a team without a paid plan.
func sender(c *apiwrite.Call) (*models.Node, error) {
	token, bearer := strings.CutPrefix(c.R.Header.Get("Authorization"), "Bearer ")
	payload, err := cryptreader.SerializedString(c.Crypt, token)
	if !bearer || err != nil {
		return nil, nil
	}
	decoded, _ := apiwrite.Decode([]byte(payload))
	fields, _ := decoded.(*apiwrite.Map)
	uuid, _ := fields.Get("node_uuid").(string)
	if uuid == "" {
		return nil, nil
	}
	node, err := models.First[models.Node](c.Ctx, "", "uuid=$1", uuid)
	if err != nil || node == nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare([]byte(node.SentinelToken.Text(c.Crypt)), []byte(token)) != 1 {
		return nil, nil
	}
	if c.Cloud && node.TeamID != 0 {
		if paid, err := models.ExistsOwned[models.Subscription](c.Ctx, node.TeamID, "stripe_invoice_paid"); err != nil || !paid {
			return nil, err
		}
	}
	return node, nil
}
