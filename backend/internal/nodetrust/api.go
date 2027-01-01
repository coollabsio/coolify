// Package nodetrust rotates the instance certificate authority of the Nodes and delivers the trust bundle to them.
//
// The steps follow App\Actions\Sentinel\RotateFluxCertificateAuthority, without the file and process steps of Flux (decision
// 0047): Coolify creates the next CA, sends the bundle with both CAs to every usable Node, switches the server certificate to
// the new CA, sends the new CA alone, and then retires the old CA. Every step re-reads the durable state, so a failed or
// repeated step is safe.
package nodetrust

import (
	"context"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
)

// Statuses of a rotation, as in App\Models\FluxCaRotation.
const (
	RotationDistributing = "distributing"
	RotationSwitched     = "switched"
	RotationRetiring     = "retiring"
	RotationCompleted    = "completed"
	RotationCancelling   = "cancelling"
	RotationCancelled    = "cancelled"
)

// States of a certificate authority, as in App\Models\FluxCertificateAuthority.
const (
	StatePending    = "pending"
	StateActive     = "active"
	StateSuperseded = "superseded"
	StateRetired    = "retired"
	StateDiscarded  = "discarded"
)

// The steps of the Cluster trust page, as in App\Actions\Sentinel\RunFluxTrustStep::STEPS.
const (
	StepStart           = "start"
	StepContinue        = "continue"
	StepForceContinue   = "force-continue"
	StepCancel          = "cancel"
	StepRetryDelivery   = "retry-distribution"
	JobClass            = `App\Jobs\DistributeFluxTrustBundleJob`
	Capability          = protocol.CapabilityTrustBundleUpdate
	MaxBundleBytes      = 64 * 1024
	OutcomeAcknowledged = "acknowledged"
	OutcomeCurrent      = "current"
	OutcomeOffline      = "offline"
	OutcomeUnsupported  = "unsupported"
	OutcomeFailed       = "failed"
)

// Steps are the actions of the Cluster trust page.
var Steps = []string{StepStart, StepContinue, StepForceContinue, StepCancel, StepRetryDelivery}

// ReloadCertificate tells the running "coolify server" to use the active certificate now. cmd/coolify wires it to the
// node-link server; without it the server swaps the certificate at its next minute refresh.
var ReloadCertificate = func(context.Context) error { return nil }

// Bundle is the trust bundle that the Nodes must hold.
type Bundle struct {
	Version        int64
	CertificatePEM string
	Fingerprints   []string
}

// NodeStatus is one Node in a rotation status.
type NodeStatus struct {
	UUID           string
	Name           string
	Team           *string
	IsUsable       bool
	Connected      bool
	SupportsUpdate *bool
	Version        *int64
	Acknowledged   bool
	AcknowledgedAt *string
	Error          *string
	Blocking       bool
}

// RotationStatus is a rotation in the form of the status of RotateFluxCertificateAuthority::status().
type RotationStatus struct {
	UUID                string
	Status              string
	InProgress          bool
	TargetBundleVersion int64
	DualBundleVersion   int64
	FinalBundleVersion  *int64
	FromFingerprint     *string
	ToFingerprint       *string
	SwitchForced        bool
	CompletionForced    bool
	LastError           *string
	StartedAt           *string
	SwitchedAt          *string
	CompletedAt         *string
}

// Status is the state that the Cluster trust page shows.
type Status struct {
	BundleVersion int64
	Rotation      *RotationStatus
	NextStep      *string
	Nodes         []NodeStatus
	Blocking      int
}

// ResolveBundle returns the bundle of the current rotation state.
func ResolveBundle(ctx context.Context, s *apiwrite.Service) (Bundle, error) {
	var bundle Bundle
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		bundle, err = resolveBundleLocked(u)
		return err
	})
	return bundle, err
}

// CurrentVersion returns the version of the trust bundle that the Nodes must hold now.
func CurrentVersion(ctx context.Context, s *apiwrite.Service) (int64, error) {
	bundle, err := ResolveBundle(ctx, s)
	return bundle.Version, err
}

// ReadStatus returns the rotation and the acknowledgements of the Nodes.
func ReadStatus(ctx context.Context, s *apiwrite.Service) (Status, error) {
	return readStatusLocked(ctx, s)
}

// Start creates the next CA and starts a rotation. The caller checks that the user is an instance admin and that Nodes
// are enabled.
func Start(ctx context.Context, s *apiwrite.Service, userID *int64) (*models.FluxCaRotation, error) {
	return startRotation(ctx, s, userID)
}

// Advance runs the next step of the rotation. force accepts Nodes that have not acknowledged the bundle.
func Advance(ctx context.Context, s *apiwrite.Service, force bool) (*models.FluxCaRotation, error) {
	return advanceRotation(ctx, s, force)
}

// Cancel stops a rotation before the switch and sends the old CA alone.
func Cancel(ctx context.Context, s *apiwrite.Service) (*models.FluxCaRotation, error) {
	return cancelRotation(ctx, s)
}

// RunStep runs one action of the Cluster trust page and returns its success toast. Only Start uses userID.
func RunStep(ctx context.Context, s *apiwrite.Service, step string, userID *int64) (string, error) {
	return runStep(ctx, s, step, userID)
}

// Distribute sends the current bundle to one Node and records its acknowledgement.
func Distribute(ctx context.Context, s *apiwrite.Service, node *models.Node) (string, error) {
	return distribute(ctx, s, node)
}

// OnConnected delivers a newer bundle to a Node that connects again and closes a cancel whose Nodes acknowledged it.
func OnConnected(ctx context.Context, s *apiwrite.Service, nodeUUID string) error {
	return onConnected(ctx, s, nodeUUID)
}

// DistributeJob is the job that delivers the bundle to one Node, or to all Nodes that are behind when nodeID is nil.
func DistributeJob(nodeID *int64) handoff.Job {
	args := handoff.Args{"nodeId": nil}
	if nodeID != nil {
		args["nodeId"] = *nodeID
	}
	return handoff.Job{Class: JobClass, Args: args}
}
