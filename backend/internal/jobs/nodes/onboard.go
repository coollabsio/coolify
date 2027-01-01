package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/live"
	"app/internal/nodenetwork"
	"app/internal/nodesetup"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
)

// networkWait is the time to wait for another network run of the cluster, for example when a user adds two servers.
const networkWait = 5 * time.Minute

func init() {
	// A failed step ends the job. The other tries are for a run that a restart of the worker stopped.
	live.Register("OnboardNodeJob", onboard, live.Options{Tries: 3, Timeout: 20 * time.Minute, Failed: onboardFailed,
		Unique: &live.Unique{ID: nodeKey, For: 25 * time.Minute}})
}

type onboardStep struct {
	name, label string
	// failed is the text for the user when the error has none.
	failed string
	run    func(ctx context.Context, d *live.Deps, node *models.Node) error
}

var onboardSteps = []onboardStep{
	{"preparing", "Preparing the server", "Coolify could not prepare this server. Open the technical details or retry.",
		func(ctx context.Context, d *live.Deps, node *models.Node) error {
			return nodesetup.Prepare(ctx, d.Write, node)
		}},
	{"installing", "Installing server components", "Coolify could not install Sentinel on this server. Open the technical details or retry.",
		func(ctx context.Context, d *live.Deps, node *models.Node) error {
			if err := nodesetup.CheckConnection(ctx, d.Write, node); err != nil {
				return err
			}
			return nodesetup.InstallSentinel(ctx, d.Write, node)
		}},
	{"connecting", "Connecting to Coolify", "The server could not connect to Coolify.",
		func(ctx context.Context, d *live.Deps, node *models.Node) error {
			if err := nodesetup.ValidatePodman(ctx, d.Write, node); err != nil {
				return err
			}
			return nodesetup.WaitForConnection(ctx, d.Write, clusternode.Link(), node.ID)
		}},
	{"networking", "Configuring the cluster network", "Coolify could not configure the cluster network. Open the technical details or retry.", connectNetwork},
	{"verifying", "Running final checks", "The server could not connect to Coolify.",
		func(ctx context.Context, d *live.Deps, node *models.Node) error {
			return clusternode.RefreshInformation(ctx, d.Write, clusternode.Link(), node)
		}},
}

// stepFailure is a failed step with texts that have no secrets. The hook stores them.
type stepFailure struct{ step, shown, technical string }

func (f *stepFailure) Error() string { return f.step + ": " + f.technical }

func onboard(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	node, err := installing(ctx, d, raw)
	if err != nil || node == nil {
		return err
	}
	for _, step := range onboardSteps {
		if err := (nodesetup.Progress{Status: nodesetup.StatusRunning, Step: step.name, Label: step.label}).Save(ctx, d.Write, node.ID); err != nil {
			return err
		}
		if err := step.run(ctx, d, node); err != nil {
			if ctx.Err() != nil && !errors.Is(context.Cause(ctx), live.ErrTimeout) {
				return err // The worker stops. The next run starts again, and each step can run on a server that has it.
			}
			return live.Fail(failureOf(step, err))
		}
	}
	return nodesetup.Progress{Status: nodesetup.StatusReady, Step: "ready", Label: "Server ready"}.Save(ctx, d.Write, node.ID)
}

func failureOf(step onboardStep, err error) *stepFailure {
	shown := step.failed
	if failure, ok := errors.AsType[*nodesetup.Failure](err); ok {
		shown = failure.Shown
	}
	return &stepFailure{step.name, shown, clusternode.Limit(strings.TrimSpace(remote.Redact(err.Error(), nil, nil)), 4000)}
}

// installing returns the Node of the job, or nil when its installation does not wait or run any more.
func installing(ctx context.Context, d *live.Deps, raw json.RawMessage) (node *models.Node, err error) {
	var args nodeArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		node, err = models.Find[models.Node](u.Ctx, args.NodeID)
		return err
	})
	if err != nil || node == nil {
		return nil, err
	}
	status, _ := nodesetup.Onboarding(node).Get("status").(string)
	if !slices.Contains([]string{nodesetup.StatusQueued, nodesetup.StatusRunning}, status) {
		return nil, nil
	}
	return node, nil
}

func connectNetwork(ctx context.Context, d *live.Deps, node *models.Node) error {
	if node.NodeClusterID == nil {
		return errors.New("the server does not belong to a cluster")
	}
	for deadline := time.Now().Add(networkWait); ; {
		err := nodenetwork.Reconcile(ctx, d.Write, clusternode.Link(), *node.NodeClusterID, node.ID)
		if !errors.Is(err, apiwrite.ErrLockTimeout) {
			return err
		}
		if time.Now().After(deadline) {
			return &nodesetup.Failure{Shown: "Another network change of this cluster did not finish in time. Retry the installation in a few minutes."}
		}
		if err := phpvalue.Sleep(ctx, 5*time.Second); err != nil {
			return err
		}
	}
}

// onboardFailed lets the user retry. It also runs for a job that a stopped worker did not finish.
func onboardFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, cause error) error {
	node, err := installing(ctx, d, raw)
	if err != nil || node == nil {
		return err
	}
	step, _ := nodesetup.Onboarding(node).Get("step").(string)
	progress := nodesetup.Progress{Status: nodesetup.StatusFailed, Step: step, Label: "Installation needs attention",
		Error: "The installation stopped before completion. Retry the installation."}
	if failure, ok := errors.AsType[*stepFailure](cause); ok {
		progress.Step, progress.Error, progress.Technical = failure.step, failure.shown, failure.technical
	}
	return progress.Save(ctx, d.Write, node.ID)
}
