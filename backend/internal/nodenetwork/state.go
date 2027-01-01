package nodenetwork

import (
	"context"
	"errors"
	"log"
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodedns"
	"app/models"
)

// The values of network_status. A cluster uses Active, Degraded, Reconciling, Pending and Error, a Node the last three words of the list.
const (
	Active      = "active"
	Degraded    = "degraded"
	Reconciling = "reconciling"
	Pending     = "pending"
	Error       = "error"
	converged   = "converged"
)

// AcceptsNewResources tells whether resources can be created on the cluster: its network works, or it worked and waits for a newer
// revision.
func AcceptsNewResources(cluster *models.NodeCluster) bool {
	switch cluster.NetworkStatus {
	case Active, Degraded:
		return true
	case Pending, Reconciling:
		return cluster.LastReconciledAt != nil
	}
	return false
}

// Badge is the network status of a cluster as the pages show it, with the type of the badge.
func Badge(cluster *models.NodeCluster) (label, kind string) {
	switch cluster.NetworkStatus {
	case Active, "applied":
		return "Active", "success"
	case Degraded:
		return "Degraded", "warning"
	case Reconciling:
		return "Syncing", "warning"
	case Error, "failed":
		return "Failed", "error"
	}
	return "Pending", "neutral"
}

// Deployable tells whether a resource can be placed on the Node. A Node that waits for a newer revision counts, because its network
// works. Before a deployment, call Reconcile for the Node.
func Deployable(cluster *models.NodeCluster, node *models.Node) bool {
	return AcceptsNewResources(cluster) && node.NodeClusterID != nil && *node.NodeClusterID == cluster.ID &&
		node.NetworkAppliedRevision != nil && node.NetworkError == nil && !hasStatus(node, Error)
}

// Connected tells whether the Node can get commands now.
func Connected(node *models.Node) bool { return node.IsUsable && node.IsReachable }

// NodeState is "converged", "pending" or "error", as the pages show it.
func NodeState(cluster *models.NodeCluster, node *models.Node) string {
	switch {
	case hasStatus(node, Error):
		return Error
	case !hasStatus(node, Pending) && node.NetworkAppliedRevision != nil && *node.NetworkAppliedRevision == cluster.DesiredRevision &&
		node.CorrosionStatus != nil && *node.CorrosionStatus == converged:
		return converged
	}
	return Pending
}

func hasStatus(node *models.Node, status string) bool {
	return node.NetworkStatus != nil && *node.NetworkStatus == status
}

// HasApplied tells whether the Node applied the revision or a newer one up to the last step. The last step is the command for ingress
// and internal names. Every Node gets it, also in a cluster without a domain, so ingress_applied_revision is always what Sentinel
// reported.
func HasApplied(node *models.Node, revision int64) bool {
	metadata := clusternode.Metadata(node)
	return node.NetworkAppliedRevision != nil && *node.NetworkAppliedRevision >= revision &&
		apiwrite.Int(metadata.Get("firewall_applied_revision")) >= revision && apiwrite.Int(metadata.Get("ingress_applied_revision")) >= revision
}

// Converged tells whether the Node needs no command.
func Converged(cluster *models.NodeCluster, node *models.Node) bool {
	return NodeState(cluster, node) == converged && HasApplied(node, cluster.DesiredRevision)
}

func due(cluster *models.NodeCluster, node *models.Node, now time.Time) bool {
	waits := hasStatus(node, Error) && node.NetworkNextAttemptAt != nil && node.NetworkNextAttemptAt.After(now)
	return !Converged(cluster, node) && !waits
}

// DeriveStatus is the status of the cluster from its Nodes. An activated network that only waits for a new revision is pending, not
// failed.
func DeriveStatus(cluster *models.NodeCluster, nodes []*models.Node) string {
	count, failed := 0, false
	for _, node := range nodes {
		switch NodeState(cluster, node) {
		case converged:
			count++
		case Error:
			failed = true
		}
	}
	activated := cluster.LastReconciledAt != nil || cluster.NetworkStatus == Active || cluster.NetworkStatus == Degraded
	switch {
	case len(nodes) == 0:
		return Pending
	case count == len(nodes):
		return Active
	case count > 0:
		return Degraded
	case !failed && (activated || slices.ContainsFunc(nodes, func(node *models.Node) bool { return !Connected(node) })):
		return Pending // A new network with an offline server did not fail, it waits.
	}
	return Error
}

// Queue publishes a change that the network must know, for example a new workload name: it raises the desired revision in the
// transaction of the caller, and starts the job after the commit. Several quick changes give one job. It returns the new revision, for
// HasApplied.
func Queue(u *apiwrite.Unit, cluster int64) (revision int64, err error) {
	if revision, err = raise(u, cluster); err != nil {
		return 0, err
	}
	u.Dispatch(clusternode.NetworkJob(cluster))
	nodedns.QueueCluster(u, cluster)
	return revision, nil
}

func raise(u *apiwrite.Unit, id int64) (int64, error) {
	cluster, err := models.Lock[models.NodeCluster](u.Ctx, id)
	if err != nil {
		return 0, err
	}
	if cluster == nil {
		return 0, errors.New("the cluster no longer exists")
	}
	members, err := clusterNodes(u.Ctx, id)
	if err != nil {
		return 0, err
	}
	changes := apiwrite.M("desired_revision", cluster.DesiredRevision+1, "ingress_tls_issuer_node_id", issuer(cluster, members))
	done, err := rotated(cluster, members, u.Crypt)
	if err != nil {
		return 0, err
	}
	if done {
		changes.Set("ingress_tls_previous_key", nil)
	}
	err = models.UpdateQuietly(u.Ctx, cluster, changes)
	return cluster.DesiredRevision, err
}

// ErrNoServers is for the user.
var ErrNoServers = errors.New("Assign at least one server before network activation.")

// Request starts a run for all Nodes when a user asks for it. The Nodes that have the revision get the commands again, which repairs a
// changed host. It returns false when a run is on its way.
func Request(u *apiwrite.Unit, id int64) (bool, error) {
	cluster, err := models.Lock[models.NodeCluster](u.Ctx, id)
	if err != nil || cluster == nil || cluster.NetworkStatus == Reconciling {
		return false, err
	}
	nodes, err := clusterNodes(u.Ctx, id)
	if err != nil {
		return false, err
	}
	if len(nodes) == 0 {
		return false, ErrNoServers
	}
	for _, node := range nodes {
		if Converged(cluster, node) {
			if err := models.UpdateQuietly(u.Ctx, node, apiwrite.M("network_status", Pending)); err != nil {
				return false, err
			}
		}
	}
	u.Dispatch(clusternode.NetworkJob(id))
	return true, models.UpdateQuietly(u.Ctx, cluster, apiwrite.M("network_status", Reconciling))
}

// QueueDue starts a job for each cluster that has connected Nodes without the desired revision whose next try is due. A cluster whose
// run for all Nodes got lost gets a new one. A cluster gets a new revision when another Node must order its certificates, for example
// because the current one is offline, and when the rotation of its HTTPS key is done. A connected Node that left a cluster removes its
// old network.
func QueueDue(ctx context.Context, s *apiwrite.Service) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		leaving, err := models.List[models.Node](u.Ctx, "id", "node_cluster_id IS NULL AND network_pending_leave IS NOT NULL")
		if err != nil {
			return err
		}
		for _, node := range leaving {
			if Connected(node) && clusternode.LeavePending(node) {
				u.Dispatch(clusternode.LeaveJob(node.ID))
			}
		}
		clusters, err := models.List[models.NodeCluster](u.Ctx, "id", "true")
		if err != nil || len(clusters) == 0 {
			return err
		}
		nodes, err := models.List[models.Node](u.Ctx, "id", "node_cluster_id IS NOT NULL")
		if err != nil {
			return err
		}
		now := u.Now()
		for _, cluster := range clusters {
			members := slices.DeleteFunc(slices.Clone(nodes), func(node *models.Node) bool { return *node.NodeClusterID != cluster.ID })
			done, err := rotated(cluster, members, u.Crypt)
			if err != nil {
				log.Printf("WARN  nodes: cannot read the HTTPS key of cluster %d: %v", cluster.ID, err)
			}
			if done || !same(issuer(cluster, members), cluster.IngressTLSIssuerNodeID) {
				if _, err := Queue(u, cluster.ID); err != nil {
					return err
				}
				continue
			}
			var ids []int64
			for _, node := range members {
				if Connected(node) && due(cluster, node, now) {
					ids = append(ids, node.ID)
				}
			}
			lost := cluster.NetworkStatus == Reconciling && cluster.UpdatedAt != nil && now.Sub(*cluster.UpdatedAt) > lockTime
			if len(ids) == 0 && !lost {
				continue
			}
			if lost {
				ids = nil
			}
			job := clusternode.NetworkJob(cluster.ID, ids...)
			job.Args["onlyDueNodes"] = !lost
			u.Dispatch(job)
		}
		return nil
	})
}
