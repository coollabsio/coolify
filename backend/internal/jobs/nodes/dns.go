package nodes

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"app/internal/apiwrite"
	"app/internal/live"
	"app/internal/nodedns"
	"app/models"
)

func init() {
	live.Register("SyncNodeClusterDnsRecordsJob", syncClusterDNS, live.Options{
		Tries: 1, Timeout: 300 * time.Second,
		Unique: &live.Unique{ID: clusterDNSKey, UntilProcessing: true},
	})
}

func clusterDNSKey(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
	var args struct {
		ClusterID int64 `json:"clusterId"`
	}
	err := json.Unmarshal(raw, &args)
	return strconv.FormatInt(args.ClusterID, 10), err
}

// syncClusterDNS is SyncNodeClusterDnsRecordsJob::handle(): it converges the managed DNS records of every workload
// of one cluster. A team without a DNS zone and without managed records of a cluster application has nothing to
// converge.
func syncClusterDNS(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		ClusterID int64 `json:"clusterId"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		cluster, err := models.First[models.NodeCluster](u.Ctx, "", "id=$1", args.ClusterID)
		if err != nil || cluster == nil {
			return err
		}
		uses, err := teamUsesManagedDNS(u, cluster)
		if err != nil || !uses {
			return err
		}
		return nodedns.SyncCluster(u, cluster)
	})
}

func teamUsesManagedDNS(u *apiwrite.Unit, cluster *models.NodeCluster) (bool, error) {
	zones, err := models.Exists[models.DnsProviderZone](u.Ctx,
		"integration_token_id IN (SELECT id FROM integration_tokens WHERE team_id=$1)", cluster.TeamID)
	if err != nil || zones {
		return zones, err
	}
	return models.Exists[models.ManagedDnsRecordReference](u.Ctx,
		"resource_type=$1 AND managed_dns_record_id IN (SELECT id FROM managed_dns_records WHERE team_id=$2)",
		apiwrite.ModelOf("node_workload").Class, cluster.TeamID)
}
