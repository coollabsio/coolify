// Package nodenetwork brings the private network of a cluster to the revision that the cluster wants: WireGuard, the firewall,
// Corrosion (service discovery) and the internal DNS names. Each Node converges on its own, so an offline or broken Node does not
// stop the others.
package nodenetwork

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/contain"
	"app/internal/nodelink"
	"app/models"
)

const (
	keyTime     = time.Minute
	commandTime = 2 * time.Minute
	// lockTime is longer than one run: the key, four commands and the wait for Corrosion. A killed worker leaves the lock for this time.
	lockTime     = 11 * time.Minute
	parallelRuns = 20
)

// Reconcile applies the desired revision of the cluster to the Nodes, or to all its Nodes when nodes is empty. It sends nothing to a
// Node that has the revision. It returns nil when each of these Nodes has the revision, one *NodeError for each Node that has not
// (joined), or apiwrite.ErrLockTimeout when another run takes too long.
func Reconcile(ctx context.Context, s *apiwrite.Service, link nodelink.Link, cluster int64, nodes ...int64) error {
	return Run{Cluster: cluster, Nodes: nodes, Wait: 2 * time.Minute}.Do(ctx, s, link)
}

// Run is one reconciliation of a cluster.
type Run struct {
	Cluster int64
	Nodes   []int64       // Empty for all.
	OnlyDue bool          // Leave out the Nodes that wait for their next try after an error.
	Wait    time.Duration // For the lock of the cluster.
}

// NodeError tells why a Node does not have the desired revision. The Node has the same text in network_error, except when it is offline.
type NodeError struct {
	NodeID int64
	Name   string
	Err    error
}

func (e *NodeError) Error() string {
	return fmt.Sprintf("Server %s could not apply the cluster network: %s", e.Name, clusternode.Limit(e.Err.Error(), 2000))
}

func (e *NodeError) Unwrap() error { return e.Err }

func (r Run) Do(ctx context.Context, s *apiwrite.Service, link nodelink.Link) error {
	return clusternode.WithLock(ctx, s, fmt.Sprintf("node-cluster-network:%d", r.Cluster), lockTime, r.Wait, func(ctx context.Context) error {
		return (&reconciler{Run: r, s: s, link: link, failed: map[int64]error{}}).run(ctx)
	})
}

type reconciler struct {
	Run
	s    *apiwrite.Service
	link nodelink.Link

	mu      sync.Mutex
	failed  map[int64]error
	applied bool
}

func (r *reconciler) run(ctx context.Context) error {
	cluster, members, err := r.load(ctx)
	if err != nil || cluster == nil {
		return err
	}
	full := len(r.Nodes) == 0
	targets := r.targets(cluster, members)
	if full && len(targets) > 0 {
		if err := r.setStatus(ctx, func(*models.NodeCluster, []*models.Node) string { return Reconciling }); err != nil {
			return err
		}
	}
	selected := targets
	keyless := slices.DeleteFunc(slices.Clone(targets), func(node *models.Node) bool { return filled(node.WireGuardPublicKey) })
	if len(keyless) > 0 {
		before := cluster.DesiredRevision
		if err := r.each(ctx, keyless, r.ensureKey); err != nil {
			return err
		}
		if cluster, members, err = r.load(ctx); err != nil || cluster == nil {
			return err
		}
		if cluster.DesiredRevision != before { // The other Nodes need the new peer.
			targets = members
		}
	}
	if len(targets) > 0 {
		plan, err := r.plan(ctx)
		if err != nil || plan == nil {
			return err
		}
		if err := r.each(ctx, current(plan.members, targets), func(ctx context.Context, node *models.Node) error { return r.apply(ctx, plan, node) }); err != nil {
			return err
		}
	}
	err = r.setStatus(ctx, func(cluster *models.NodeCluster, nodes []*models.Node) string {
		if !full && cluster.NetworkStatus == Reconciling {
			return Reconciling // A run for all Nodes is on its way.
		}
		return DeriveStatus(cluster, nodes)
	})
	return cmp.Or(err, r.failures(selected))
}

// targets are the selected Nodes that do not have the desired revision.
func (r *reconciler) targets(cluster *models.NodeCluster, members []*models.Node) []*models.Node {
	now := time.Now()
	return slices.DeleteFunc(slices.Clone(members), func(node *models.Node) bool {
		return len(r.Nodes) > 0 && !slices.Contains(r.Nodes, node.ID) || Converged(cluster, node) || r.OnlyDue && !due(cluster, node, now)
	})
}

// current gives the new copies of the Nodes. A Node that left the cluster is gone.
func current(members, nodes []*models.Node) []*models.Node {
	return slices.DeleteFunc(slices.Clone(members), func(node *models.Node) bool {
		return !slices.ContainsFunc(nodes, func(old *models.Node) bool { return old.ID == node.ID })
	})
}

// each runs work for the connected Nodes at the same time, and records the result of each one that did not succeed. A Node that
// failed before is left out. The error is not nil only when the whole run must stop.
func (r *reconciler) each(ctx context.Context, nodes []*models.Node, work func(context.Context, *models.Node) error) error {
	var group sync.WaitGroup
	slots := make(chan struct{}, parallelRuns)
	for _, node := range nodes {
		if r.failure(node.ID) != nil {
			continue
		}
		group.Go(func() {
			err := error(nodelink.ErrOffline)
			if Connected(node) {
				slots <- struct{}{}
				err = contain.Panic(func() error { return work(ctx, node) })
				<-slots
			}
			// A stopped run leaves everything as it is, so that the next one continues it.
			if err == nil || ctx.Err() != nil {
				return
			}
			err = errors.Join(err, r.recordFailure(ctx, node.ID, err))
			r.mu.Lock()
			defer r.mu.Unlock()
			r.failed[node.ID] = err
		})
	}
	group.Wait()
	return context.Cause(ctx)
}

func (r *reconciler) failure(node int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.failed[node]
}

// failures leaves out the Nodes that only got a new peer.
func (r *reconciler) failures(nodes []*models.Node) error {
	var list []error
	for _, node := range nodes {
		if err := r.failure(node.ID); err != nil {
			list = append(list, &NodeError{NodeID: node.ID, Name: node.Name, Err: err})
		}
	}
	return errors.Join(list...)
}

func (r *reconciler) load(ctx context.Context) (cluster *models.NodeCluster, members []*models.Node, err error) {
	err = r.s.InTx(ctx, func(u *apiwrite.Unit) error {
		if cluster, err = models.Find[models.NodeCluster](u.Ctx, r.Cluster); err != nil || cluster == nil {
			return err
		}
		members, err = clusterNodes(u.Ctx, r.Cluster)
		return err
	})
	return cluster, members, err
}

func clusterNodes(ctx context.Context, cluster int64) ([]*models.Node, error) {
	return models.List[models.Node](ctx, "id", "node_cluster_id=$1", cluster)
}

func (r *reconciler) setStatus(ctx context.Context, status func(*models.NodeCluster, []*models.Node) string) error {
	return r.s.InTx(ctx, func(u *apiwrite.Unit) error {
		cluster, err := models.Lock[models.NodeCluster](u.Ctx, r.Cluster)
		if err != nil || cluster == nil {
			return err
		}
		nodes, err := clusterNodes(u.Ctx, r.Cluster)
		if err != nil {
			return err
		}
		changes, updated := apiwrite.M(), *cluster
		if r.applied {
			now := u.Now()
			changes.Set("last_reconciled_at", now)
			updated.LastReconciledAt = &now
		}
		if next := status(&updated, nodes); next != cluster.NetworkStatus {
			changes.Set("network_status", next)
		}
		if len(changes.Keys()) == 0 {
			return nil
		}
		return models.UpdateQuietly(u.Ctx, cluster, changes)
	})
}

func filled(text *string) bool { return text != nil && *text != "" }
