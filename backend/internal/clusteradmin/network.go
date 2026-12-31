package clusteradmin

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/nodeadmin"
	"app/internal/nodenetwork"
	"app/internal/phptime"
	"app/models"
)

// ReconcileNetwork starts a run for all servers. It returns false when a run is already on its way.
func ReconcileNetwork(u *apiwrite.Unit, cluster *models.NodeCluster) (bool, error) {
	queued, err := nodenetwork.Request(u, cluster.ID)
	if errors.Is(err, nodenetwork.ErrNoServers) {
		return false, Refusal(err.Error())
	}
	return queued, err
}

// RepairNetwork is ManageNodeClusterNetwork::repair(). It runs SSH commands, so it must run outside a transaction.
func RepairNetwork(ctx context.Context, s *apiwrite.Service, cluster *models.NodeCluster) error {
	needs, err := NeedsNetworkRepair(s.Context(ctx), cluster)
	if err != nil {
		return err
	}
	if !needs {
		return Refusal("The cluster network is healthy and needs no repair. Reconcile the network to check it again.")
	}
	if err := nodenetwork.Repair(ctx, s, cluster); err != nil {
		if errors.Is(err, apiwrite.ErrLockTimeout) {
			return Refusal("A network reconciliation of this cluster is running. Try again when it finishes.")
		}
		if failed, ok := errors.AsType[*nodenetwork.RepairError](err); ok {
			return Refusal(failed.Error())
		}
		return err
	}
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		locked, err := models.Lock[models.NodeCluster](u.Ctx, cluster.ID)
		if err != nil || locked == nil {
			return err
		}
		return models.Update(u.Ctx, locked, apiwrite.M("network_status", nodenetwork.Pending))
	})
}

// RotateIngressTLSKey is NodeCluster::rotateIngressTlsKey().
func RotateIngressTLSKey(u *apiwrite.Unit, cluster *models.NodeCluster) error {
	locked, err := lockCluster(u, cluster.ID)
	if err != nil {
		return err
	}
	can, err := CanRotateTLSKey(u.Ctx, locked)
	if err != nil {
		return err
	}
	if !can {
		return Refusal("The HTTPS key cannot be rotated now. A rotation may be in progress, or a server of the cluster needs a Sentinel upgrade.")
	}
	previous := locked.IngressTLSKey.Text(u.Crypt)
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	if err := models.Update(u.Ctx, locked, apiwrite.M(
		"ingress_tls_previous_key", previous,
		"ingress_tls_key", base64.StdEncoding.EncodeToString(key),
	)); err != nil {
		return err
	}
	_, err = nodenetwork.Queue(u, locked.ID)
	return err
}

// UpgradeSentinel is ManageNodeClusterNetwork::upgradeSentinel(). It returns the servers to upgrade, in order. Empty
// means that each one is up to date.
func UpgradeSentinel(u *apiwrite.Unit, cluster *models.NodeCluster, userID int64) ([]*models.Node, error) {
	release, err := nodeadmin.LatestRelease(u.Ctx)
	if err != nil {
		return nil, err
	}
	nodes, err := nodeadmin.ClusterNodesToUpgrade(u.Ctx, cluster, release)
	if err != nil {
		return nil, err
	}
	if len(nodes) == 0 {
		return nodes, nil
	}
	active, err := nodeadmin.ClusterUpgradeIsActive(u.Ctx, cluster.ID)
	if err != nil {
		return nil, err
	}
	if active {
		return nil, Refusal("A Sentinel upgrade is already running in this cluster.")
	}
	u.Dispatch(handoff.Job{Class: `App\Jobs\UpgradeClusterSentinelJob`, Args: handoff.Args{"clusterId": cluster.ID, "userId": userID}})
	return nodes, nil
}

// SentinelUpgradeOperation is one row of the Sentinel upgrade log.
type SentinelUpgradeOperation struct {
	Operation   *models.NodeOperation
	Server      string
	Previous    string
	Version     string
	Status      string
	StatusType  string
	RequestedBy string
	StartedAt   string
	StartedAgo  string
	Error       any
}

// UpgradeBadge is ClusterPageData::upgradeBadge().
func UpgradeBadge(operation *models.NodeOperation) (string, string) {
	result, _ := operation.Result.Decode().(*apiwrite.Map)
	switch {
	case operation.Status == clusternode.Running:
		return "Installing", "warning"
	case operation.Status == clusternode.Verifying:
		return "Waiting for reconnect", "warning"
	case operation.Status == clusternode.Succeeded:
		return "Upgraded", "success"
	case result != nil && result.Get("rolled_back") == true:
		return "Rolled back", "error"
	case clusternode.Final(operation.Status):
		return "Failed", "error"
	}
	return "Starting", "warning"
}

// UpgradeOperationRows loads the operations of the Sentinel upgrade log of a cluster, newest first.
func UpgradeOperationRows(ctx context.Context, clusterID int64, now time.Time) ([]SentinelUpgradeOperation, error) {
	operations, err := models.List[models.NodeOperation](ctx, "id DESC LIMIT 10",
		"command_type=$1 AND node_id IN (SELECT id FROM nodes WHERE node_cluster_id=$2)", nodeadmin.CommandType, clusterID)
	if err != nil {
		return nil, err
	}
	out := []SentinelUpgradeOperation{}
	for _, operation := range operations {
		badge, kind := UpgradeBadge(operation)
		node, err := models.Find[models.Node](ctx, operation.NodeID)
		if err != nil {
			return nil, err
		}
		server := "Deleted server"
		if node != nil {
			server = node.Name
		}
		request, _ := operation.Request.Decode().(*apiwrite.Map)
		previous := lastText(request, "previous_version")
		if previous == "" {
			previous = "unknown"
		}
		requestedBy := "Automatic"
		if operation.RequestedByID != nil {
			user, err := models.Find[models.User](ctx, *operation.RequestedByID)
			if err != nil {
				return nil, err
			}
			if user != nil {
				requestedBy = user.Name
			}
		}
		startedAt, startedAgo := "", ""
		if operation.CreatedAt != nil {
			startedAt = phptime.DateTime(*operation.CreatedAt)
			startedAgo = phptime.Ago(*operation.CreatedAt, now)
		}
		var failure any
		if operation.Error != nil {
			failure = *operation.Error
		}
		out = append(out, SentinelUpgradeOperation{Operation: operation, Server: server, Previous: previous, Version: lastText(request, "version"),
			Status: badge, StatusType: kind, RequestedBy: requestedBy, StartedAt: startedAt, StartedAgo: startedAgo, Error: failure})
	}
	return out, nil
}

func lastText(fields *apiwrite.Map, key string) string {
	if fields == nil {
		return ""
	}
	return apiwrite.String(fields.Get(key))
}
