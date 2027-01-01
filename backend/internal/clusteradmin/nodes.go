package clusteradmin

import (
	"context"
	"errors"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodedns"
	"app/internal/nodelink"
	"app/internal/nodenetwork"
	"app/internal/nodesetup"
	"app/internal/phpvalue"
	"app/models"
)

// AssignNode is AssignNodeToCluster. The caller loads the Node of the team that is in no cluster.
func AssignNode(u *apiwrite.Unit, cluster *models.NodeCluster, node *models.Node) error {
	if cluster.TeamID != node.TeamID {
		return Refusal("The server and cluster must belong to the same team.")
	}
	wasActivated := Activated(cluster)
	known := nodesetup.KnownAddresses(u.Ctx, node)
	lockedCluster, err := lockCluster(u, cluster.ID)
	if err != nil {
		return err
	}
	lockedNode, err := models.Lock[models.Node](u.Ctx, node.ID)
	if err != nil {
		return err
	}
	if lockedNode == nil {
		return Refusal("The server no longer exists.")
	}
	if err := nodesetup.Assign(u, lockedCluster, lockedNode, known); err != nil {
		if problem, ok := errors.AsType[*nodesetup.Problem](err); ok {
			return Refusal(problem.Message)
		}
		return err
	}
	if wasActivated {
		if err := models.UpdateQuietly(u.Ctx, lockedCluster, apiwrite.M("network_status", nodenetwork.Reconciling)); err != nil {
			return err
		}
		u.Dispatch(clusternode.NetworkJob(lockedCluster.ID))
	}
	return nil
}

// RemoveNode takes a Node out of its cluster. A connected Node removes the network now, and an offline one when it connects again. No
// transaction may be open.
func RemoveNode(ctx context.Context, s *apiwrite.Service, link nodelink.Link, cluster *models.NodeCluster, node *models.Node, reconcileSurvivors bool) error {
	// The Node loses its network before the record changes, so a closed page does not stop the rest.
	ctx = context.WithoutCancel(ctx)
	leave := nodenetwork.LeaveRequest{Interface: cluster.WireGuardInterface, OwnerNodeIP: node.WireGuardIP}
	err := s.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		if err := removable(u.Ctx, cluster, node); err != nil {
			return err
		}
		leave.WorkloadCIDRs, err = models.Pluck[models.Node, string](u.Ctx, "workload_cidr", "id", "node_cluster_id=$1 AND workload_cidr IS NOT NULL AND workload_cidr<>''", cluster.ID)
		return err
	})
	if err != nil {
		return err
	}
	hasNetwork := phpvalue.OrEmpty(node.WireGuardIP) != "" &&
		(node.NetworkAppliedRevision != nil || cluster.NetworkStatus == nodenetwork.Active || cluster.NetworkStatus == nodenetwork.Degraded)
	deferred := hasNetwork && !nodenetwork.Connected(node)
	if hasNetwork && !deferred {
		if err := nodenetwork.Leave(ctx, s, link, node, leave); err != nil {
			return shown(err)
		}
	}
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		cluster, err := lockCluster(u, cluster.ID)
		if err != nil {
			return err
		}
		node, err := models.Lock[models.Node](u.Ctx, node.ID)
		if err != nil {
			return err
		}
		if node == nil {
			return Refusal("The server no longer exists.")
		}
		// An application can be placed here while the Node leaves. Its container would have no owner.
		if err := removable(u.Ctx, cluster, node); err != nil {
			return err
		}
		if _, err := models.DeleteWhere[models.NodeFirewallRule](u.Ctx, "source_node_id=$1", node.ID); err != nil {
			return err
		}
		changes := apiwrite.M(
			"node_cluster_id", nil, "wireguard_ip", nil, "wireguard_public_key", nil, "wireguard_endpoint", nil, "workload_cidr", nil,
			"network_applied_revision", nil, "network_observed_state", nil, "wireguard_last_handshake_at", nil, "corrosion_status", nil,
			"corrosion_version", nil, "network_status", nil, "network_error", nil, "network_attempts", int64(0), "network_next_attempt_at", nil,
			"is_ingress", false,
		)
		if deferred {
			changes.Set("network_pending_leave", leave.Map())
		}
		if err := models.Update(u.Ctx, node, changes); err != nil {
			return err
		}
		survivors, err := models.Exists[models.Node](u.Ctx, "node_cluster_id=$1", cluster.ID)
		if err != nil {
			return err
		}
		if survivors && reconcileSurvivors {
			_, err := nodenetwork.Queue(u, cluster.ID)
			return err
		}
		nodedns.QueueCluster(u, cluster.ID)
		return models.UpdateQuietly(u.Ctx, cluster, apiwrite.M("desired_revision", cluster.DesiredRevision+1, "network_status", nodenetwork.Pending,
			"ingress_tls_issuer_node_id", nil))
	})
}

// removable refuses a Node that still has applications or containers.
func removable(ctx context.Context, cluster *models.NodeCluster, node *models.Node) error {
	if !memberOf(cluster, node) {
		return errNotMember
	}
	if used, err := nodeHasWorkloads(ctx, node.ID); err != nil {
		return err
	} else if used {
		return Refusal("Move or delete the applications on this server before removing it from the cluster.")
	}
	if active, err := nodeHasActiveContainers(ctx, node.ID); err != nil {
		return err
	} else if active {
		return Refusal("Stop and remove managed containers from this server before removing it from the cluster.")
	}
	return nil
}

const errNotMember = Refusal("The server does not belong to this cluster.")

func memberOf(cluster *models.NodeCluster, node *models.Node) bool {
	return node.TeamID == cluster.TeamID && node.NodeClusterID != nil && *node.NodeClusterID == cluster.ID
}

func lockCluster(u *apiwrite.Unit, id int64) (*models.NodeCluster, error) {
	cluster, err := models.Lock[models.NodeCluster](u.Ctx, id)
	if err == nil && cluster == nil {
		err = Refusal("The cluster no longer exists.")
	}
	return cluster, err
}

// shown makes a refusal of the errors of a Node that the user can act on.
func shown(err error) error {
	var failure *nodelink.Failure
	switch {
	case errors.As(err, &failure):
		return Refusal(failure.Message)
	case errors.Is(err, nodelink.ErrUnsupported):
		return Refusal("Upgrade Sentinel on this server and try again.")
	case errors.Is(err, nodelink.ErrOffline), errors.Is(err, nodelink.ErrDisconnected), errors.Is(err, nodelink.ErrOutcomeUnknown), errors.Is(err, context.DeadlineExceeded):
		return Refusal("Sentinel on this server does not answer. Try again.")
	}
	return err
}

func nodeHasWorkloads(ctx context.Context, node int64) (bool, error) {
	return models.Exists[models.NodeWorkload](ctx, "id IN (SELECT node_workload_id FROM node_workload_nodes WHERE node_id=$1)", node)
}

func nodeHasActiveContainers(ctx context.Context, node int64) (bool, error) {
	return models.Exists[models.NodeContainer](ctx, `node_id=$1 AND is_managed AND state IN ('configured','created','running','paused','restarting','removing')`, node)
}

// SetIngress is SetNodeIngress.
func SetIngress(u *apiwrite.Unit, cluster *models.NodeCluster, node *models.Node, enabled bool) error {
	if !memberOf(cluster, node) {
		return errNotMember
	}
	if enabled {
		if supported, known := clusternode.Supports(node, "ingress.reconcile.v1"); !(supported && known) {
			return Refusal("Upgrade Sentinel on this server to use ingress.")
		}
	}
	if node.IsIngress == enabled {
		return nil
	}
	return nodenetwork.SetIngress(u, cluster, node.ID, enabled)
}

// SetBuilder is SetNodeBuilder. The next network revision starts or removes BuildKit and its build cache on the Node.
func SetBuilder(u *apiwrite.Unit, cluster *models.NodeCluster, node *models.Node, enabled bool) error {
	if !memberOf(cluster, node) {
		return errNotMember
	}
	if node.IsBuilder == enabled {
		return nil
	}
	locked, err := models.Lock[models.Node](u.Ctx, node.ID)
	if err != nil {
		return err
	}
	if locked == nil {
		return Refusal("The server no longer exists.")
	}
	if err := models.Update(u.Ctx, locked, apiwrite.M("is_builder", enabled)); err != nil {
		return err
	}
	_, err = nodenetwork.Queue(u, cluster.ID)
	return err
}

// SetTLSIssuer is SetNodeTlsIssuer.
func SetTLSIssuer(u *apiwrite.Unit, cluster *models.NodeCluster, node *models.Node) error {
	if !memberOf(cluster, node) {
		return errNotMember
	}
	if cluster.IngressTLSIssuerNodeID != nil && *cluster.IngressTLSIssuerNodeID == node.ID {
		return nil
	}
	supported, err := SupportsIngressTLS(u.Ctx, cluster)
	if err != nil {
		return err
	}
	if !supported || !CanIssueTLS(cluster, node) {
		return Refusal("Only an online ingress server with HTTPS can be the certificate issuer.")
	}
	if IsRotating(cluster) {
		return Refusal("Wait until the HTTPS key rotation is done.")
	}
	locked, err := lockCluster(u, cluster.ID)
	if err != nil {
		return err
	}
	if err := models.Update(u.Ctx, locked, apiwrite.M("ingress_tls_issuer_node_id", node.ID)); err != nil {
		return err
	}
	_, err = nodenetwork.Queue(u, cluster.ID)
	return err
}

// DeleteCluster takes each server out of the cluster and deletes it. No transaction may be open. The caller checked the access and, on
// the page, the password.
func DeleteCluster(ctx context.Context, s *apiwrite.Service, link nodelink.Link, cluster *models.NodeCluster) error {
	ctx = context.WithoutCancel(ctx)
	var nodes []*models.Node
	err := s.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		if err := deletable(u.Ctx, cluster); err != nil {
			return err
		}
		nodes, err = models.List[models.Node](u.Ctx, "id", "node_cluster_id=$1", cluster.ID)
		return err
	})
	if err != nil {
		return err
	}
	for _, node := range nodes {
		if err := RemoveNode(ctx, s, link, cluster, node, false); err != nil {
			return err
		}
	}
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		locked, err := models.Lock[models.NodeCluster](u.Ctx, cluster.ID)
		if err != nil || locked == nil {
			return err
		}
		if err := deletable(u.Ctx, locked); err != nil {
			return err
		}
		if joined, err := models.Exists[models.Node](u.Ctx, "node_cluster_id=$1", locked.ID); err != nil {
			return err
		} else if joined {
			return Refusal("A server joined the cluster in the meantime. Try again.")
		}
		return models.Delete(u.Ctx, locked)
	})
}

// deletable refuses a cluster with applications. The delete would also delete its stacks and their volumes.
func deletable(ctx context.Context, cluster *models.NodeCluster) error {
	used, err := models.Exists[models.NodeWorkload](ctx, `EXISTS (SELECT 1 FROM node_workload_nodes p JOIN nodes n ON n.id=p.node_id
 WHERE p.node_workload_id=node_workloads.id AND n.node_cluster_id=$1)`, cluster.ID)
	if err != nil {
		return err
	}
	if used {
		return Refusal("Remove all workloads from this cluster before deleting it.")
	}
	if used, err = models.Exists[models.NodeStack](ctx, "node_cluster_id=$1", cluster.ID); err != nil {
		return err
	}
	if used {
		return Refusal("Delete the applications and stacks of this cluster before deleting it.")
	}
	return nil
}
