package nodenetwork

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
	"uuid"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodelink"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

const (
	// offlineTime is how long a run waits for a Node that lost its connection. The next connection starts a new job.
	offlineTime = 30 * time.Second
	// resumeTime limits how old a stopped run can be. After it, the Node gets every command again, because its host can have changed.
	resumeTime  = time.Hour
	inspections = 30
	inspectTime = 15 * time.Second
	maxBackoff  = 30 // Minutes.
)

var errMoved = errors.New("The server left the cluster.")

func (r *reconciler) ensureKey(ctx context.Context, node *models.Node) error {
	if err := supports(node); err != nil {
		return err
	}
	attempt, err := r.attempt(ctx, node)
	if err != nil {
		return err
	}
	var cluster *models.NodeCluster
	if cluster, _, err = r.load(ctx); err != nil {
		return err
	}
	if cluster == nil {
		return errMoved
	}
	return r.do(ctx, node, attempt, cluster.DesiredRevision, keyStep(cluster))
}

// supports refuses a Node only when it is known that its Sentinel is too old.
func supports(node *models.Node) error {
	for _, capability := range required {
		if supported, known := clusternode.Supports(node, capability); known && !supported {
			return fmt.Errorf("This server does not support %s. Upgrade Sentinel and try again.", capability)
		}
	}
	return nil
}

func (r *reconciler) apply(ctx context.Context, p *plan, node *models.Node) error {
	if p.refused != nil {
		return p.refused
	}
	if err := supports(node); err != nil {
		return err
	}
	if err := p.supportsPorts(node); err != nil {
		return err
	}
	if !filled(node.WireGuardPublicKey) || !filled(node.WireGuardIP) || !filled(node.WorkloadCIDR) {
		return errors.New("The server has no address or key in the cluster network. Remove it from the cluster and add it again.")
	}
	attempt, err := r.attempt(ctx, node)
	if err != nil {
		return err
	}
	for _, next := range []step{p.wireguard(node), p.firewall(node), p.corrosion(node)} {
		if err := r.do(ctx, node, attempt, p.cluster.DesiredRevision, next); err != nil {
			return err
		}
	}
	if err := r.waitForCorrosion(ctx, node, p.cluster.DesiredRevision); err != nil {
		return err
	}
	// Caddy reads its endpoints from Corrosion, so this is the last step.
	if err := r.do(ctx, node, attempt, p.cluster.DesiredRevision, p.ingress(node)); err != nil {
		return err
	}
	return r.finish(ctx, node)
}

// attempt is the name of the current try of this Node. The metadata keeps it until the try succeeds or fails, so a run after a stop or
// a lost connection finds the same operations and sends the same command IDs.
func (r *reconciler) attempt(ctx context.Context, node *models.Node) (id string, err error) {
	err = r.onNode(ctx, node, func(u *apiwrite.Unit, node *models.Node) error {
		if stored, ok := clusternode.Metadata(node).Get("network_attempt").(*apiwrite.Map); ok && stored != nil {
			started, valid := phptime.Parse(apiwrite.String(stored.Get("started_at")))
			if id = apiwrite.String(stored.Get("id")); id != "" && valid && u.Now().Sub(started) < resumeTime {
				return nil
			}
		}
		id = uuid.New().String()
		_, err := clusternode.MergeMetadata(u.Ctx, node.ID, apiwrite.M("network_attempt", apiwrite.M("id", id, "started_at", phptime.ISO(u.Now()))), nil)
		return err
	})
	return id, err
}

// onNode runs fn with the locked Node while it is in the cluster.
func (r *reconciler) onNode(ctx context.Context, node *models.Node, fn func(*apiwrite.Unit, *models.Node) error) error {
	return r.s.InTx(ctx, func(u *apiwrite.Unit) error {
		locked, err := models.Lock[models.Node](u.Ctx, node.ID)
		if err != nil {
			return err
		}
		if locked == nil || locked.NodeClusterID == nil || *locked.NodeClusterID != r.Cluster {
			return errMoved
		}
		return fn(u, locked)
	})
}

// do runs one command. An operation of the same attempt that succeeded is not sent again, and one without a result is sent with its
// earlier command ID. The key has the content, because Sentinel refuses an ID that comes with another content.
func (r *reconciler) do(ctx context.Context, node *models.Node, attempt string, revision int64, next step) error {
	content, err := json.Marshal(next.request)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(content)
	key := fmt.Sprintf("cluster-network:%d:%d:%s:%s:%s", r.Cluster, revision, attempt, next.command.CommandType, hex.EncodeToString(sum[:8]))
	if next.stored == nil {
		next.stored = next.request
	}
	request, _ := document(next.stored).(*apiwrite.Map)
	var operation *models.NodeOperation
	err = r.onNode(ctx, node, func(u *apiwrite.Unit, node *models.Node) (err error) {
		operation, _, err = clusternode.CreateOperation(u.Ctx, clusternode.Operation{Node: node.ID, Command: next.command.CommandType, Key: key, Request: request})
		if err == nil && (operation.Status == clusternode.Queued || operation.Status == clusternode.Uncertain) {
			operation, err = clusternode.Transition(u, operation.ID, clusternode.Dispatched, nil)
		}
		return err
	})
	if err != nil {
		return err
	}
	if operation.Status == clusternode.Succeeded {
		return nil
	}
	if clusternode.Final(operation.Status) { // The run stopped before it stored the failure on the Node.
		if filled(operation.Error) {
			return errors.New(*operation.Error)
		}
		return errors.New("The command for the cluster network did not finish.")
	}
	next.command.CommandId = operation.UUID
	result, err := r.send(ctx, node, next.command, next.time)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, nodelink.ErrOffline) {
		return err // The operation stays open. The job of the next connection continues it.
	}
	if err == nil {
		if err = r.store(ctx, node, operation.ID, next, result); err == nil || ctx.Err() != nil {
			return err
		}
	}
	// These commands compare the Node with the wanted state, so a new attempt after an unknown outcome is safe.
	status := clusternode.Failed
	if errors.Is(err, nodelink.ErrOutcomeUnknown) {
		status = clusternode.TimedOut
	}
	failed := r.s.InTx(ctx, func(u *apiwrite.Unit) error {
		_, err := clusternode.Transition(u, operation.ID, status, apiwrite.M("error", clusternode.Limit(err.Error(), 2000)))
		return err
	})
	if errors.Is(failed, clusternode.ErrTransition) {
		failed = nil
	}
	return errors.Join(err, failed)
}

func (r *reconciler) store(ctx context.Context, node *models.Node, operation int64, next step, result *controlv1.CommandResult) error {
	message, values, columns, err := next.check(result)
	if err != nil {
		return err
	}
	return r.s.InTx(ctx, func(u *apiwrite.Unit) error {
		if next.newPeer {
			if _, err := raise(u, r.Cluster); err != nil { // First, because an assignment also locks the cluster before the Node.
				return err
			}
		}
		locked, err := models.Lock[models.Node](u.Ctx, node.ID)
		if err != nil {
			return err
		}
		if locked == nil || locked.NodeClusterID == nil || *locked.NodeClusterID != r.Cluster {
			return errMoved
		}
		if _, err := clusternode.MergeMetadata(u.Ctx, node.ID, values, columns); err != nil {
			return err
		}
		_, err = clusternode.Transition(u, operation, clusternode.Succeeded, apiwrite.M("result", document(message)))
		return err
	})
}

// send returns ErrOffline when the Node lost its connection and did not come back in offlineTime.
func (r *reconciler) send(ctx context.Context, node *models.Node, command *controlv1.Command, limit time.Duration) (*controlv1.CommandResult, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	link := &watched{Link: r.link}
	result, err := nodelink.Send(ctx, link, node.UUID, command)
	if err != nil && !link.lost.IsZero() {
		return nil, nodelink.ErrOffline
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, fmt.Errorf("%w after %.0f seconds", nodelink.ErrOutcomeUnknown, limit.Seconds())
	}
	return result, err
}

// watched ends a Send early when the Node stays offline.
type watched struct {
	nodelink.Link
	lost time.Time
}

func (w *watched) Do(ctx context.Context, node string, command *controlv1.Command) (*controlv1.CommandResult, error) {
	result, err := w.Link.Do(ctx, node, command)
	switch {
	case !errors.Is(err, nodelink.ErrOffline) && !errors.Is(err, nodelink.ErrDisconnected):
		w.lost = time.Time{}
	case w.lost.IsZero():
		w.lost = time.Now()
	case time.Since(w.lost) > offlineTime:
		return nil, errors.New("the server stays offline")
	}
	return result, err
}

// waitForCorrosion waits until Corrosion sees the other Nodes that can answer. It reads only, so it has no operation.
func (r *reconciler) waitForCorrosion(ctx context.Context, node *models.Node, revision int64) error {
	for try := 1; ; try++ {
		result, err := r.send(ctx, node, &controlv1.Command{
			CommandType: protocol.CapabilityCorrosionInspect, Payload: &controlv1.Command_CorrosionInspect{CorrosionInspect: &controlv1.CorrosionInspectRequest{}},
		}, inspectTime)
		if err != nil {
			return err
		}
		done := false
		err = r.onNode(ctx, node, func(u *apiwrite.Unit, node *models.Node) error {
			peers, err := models.Count[models.Node](u.Ctx, `node_cluster_id=$1 AND id<>$2 AND is_usable AND is_reachable AND network_applied_revision=$3
 AND corrosion_status IS NOT NULL AND COALESCE(network_status, '')<>'error'`, r.Cluster, node.ID, revision)
			state := result.GetCorrosionInspect()
			if err != nil || !joined(state, peers) {
				return err
			}
			done = true
			values, columns := corrosionState(state, converged)
			_, err = clusternode.MergeMetadata(u.Ctx, node.ID, values, columns)
			return err
		})
		if err != nil || done {
			return err
		}
		if try == inspections {
			return fmt.Errorf("Corrosion did not converge on server %s.", node.Name)
		}
		if err := phpvalue.Sleep(ctx, time.Second); err != nil {
			return err
		}
	}
}

func (r *reconciler) finish(ctx context.Context, node *models.Node) error {
	err := r.onNode(ctx, node, func(u *apiwrite.Unit, node *models.Node) error {
		return r.endAttempt(u, node, apiwrite.M("network_status", converged, "network_error", nil, "network_attempts", int64(0), "network_next_attempt_at", nil))
	})
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.applied = true
	return nil
}

// recordFailure stores the error and the time of the next try. An offline Node did not fail: it waits, and keeps its attempt.
func (r *reconciler) recordFailure(ctx context.Context, id int64, cause error) error {
	err := r.onNode(ctx, &models.Node{ID: id}, func(u *apiwrite.Unit, node *models.Node) error {
		if errors.Is(cause, nodelink.ErrOffline) {
			cluster, err := models.Find[models.NodeCluster](u.Ctx, r.Cluster)
			if err != nil || cluster == nil || Converged(cluster, node) || hasStatus(node, Pending) && node.NetworkError == nil {
				return err
			}
			return models.UpdateQuietly(u.Ctx, node, apiwrite.M("network_status", Pending, "network_error", nil))
		}
		attempts := node.NetworkAttempts + 1
		minutes := min(1<<min(attempts-1, 10), maxBackoff)
		return r.endAttempt(u, node, apiwrite.M("network_status", Error, "network_error", clusternode.Limit(cause.Error(), 2000),
			"network_attempts", attempts, "network_next_attempt_at", u.Now().Add(time.Duration(minutes)*time.Minute)))
	})
	if errors.Is(err, errMoved) {
		return nil
	}
	return err
}

// endAttempt also closes the operations of older revisions that a lost connection left open. Nobody waits for them.
func (r *reconciler) endAttempt(u *apiwrite.Unit, node *models.Node, columns *apiwrite.Map) error {
	if _, err := clusternode.MergeMetadata(u.Ctx, node.ID, apiwrite.M("network_attempt", nil), columns); err != nil {
		return err
	}
	open, err := models.List[models.NodeOperation](u.Ctx, "id", "node_id=$1 AND idempotency_key LIKE 'cluster-network:%' AND completed_at IS NULL", node.ID)
	if err != nil {
		return err
	}
	for _, operation := range open {
		if slices.Contains(clusternode.Active, operation.Status) {
			if _, err := clusternode.Transition(u, operation.ID, clusternode.Cancelled, nil); err != nil {
				return err
			}
		}
	}
	return nil
}
