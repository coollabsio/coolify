package nodenetwork

import (
	"context"
	"net/netip"
	"slices"

	"app/internal/apiwrite"
	"app/models"
)

var sourceTables = map[string]string{
	"App\\Models\\Application":          "applications",
	"App\\Models\\Service":              "services",
	"App\\Models\\StandalonePostgresql": "standalone_postgresqls",
	"App\\Models\\StandaloneMysql":      "standalone_mysqls",
	"App\\Models\\StandaloneMariadb":    "standalone_mariadbs",
	"App\\Models\\StandaloneMongodb":    "standalone_mongodbs",
	"App\\Models\\StandaloneRedis":      "standalone_redis",
	"App\\Models\\StandaloneKeydb":      "standalone_keydbs",
	"App\\Models\\StandaloneDragonfly":  "standalone_dragonflies",
	"App\\Models\\StandaloneClickhouse": "standalone_clickhouses",
}

// SourceTable is the table of a resource that can move to a cluster.
func SourceTable(class string) string { return sourceTables[class] }

// ForwardingServer is the v4 server of the resource that moved to a cluster, or nil. Its proxy forwards the domains until DNS changes.
func ForwardingServer(ctx context.Context, move *models.ClusterMove) (*models.Server, error) {
	table := sourceTables[move.SourceType]
	if table == "" {
		return nil, nil
	}
	direct := ""
	if table == "services" {
		direct = ",r.server_id"
	}
	return models.First[models.Server](ctx, "", `id=(SELECT COALESCE(d.server_id,w.server_id`+direct+`) FROM `+table+` r
 LEFT JOIN standalone_dockers d ON r.destination_type='App\Models\StandaloneDocker' AND d.id=r.destination_id
 LEFT JOIN swarm_dockers w ON r.destination_type='App\Models\SwarmDocker' AND w.id=r.destination_id WHERE r.id=$1)`, move.SourceID)
}

// loadForwards reads the addresses of the v4 servers that forward to the cluster now. Caddy takes the client address from their headers.
func (p *plan) loadForwards(ctx context.Context) error {
	moves, err := models.List[models.ClusterMove](ctx, "id", "node_cluster_id=$1 AND forward_started_at IS NOT NULL AND forward_ended_at IS NULL", p.cluster.ID)
	if err != nil {
		return err
	}
	for _, move := range moves {
		server, err := ForwardingServer(ctx, move)
		if err != nil {
			return err
		}
		if server == nil {
			continue
		}
		if address, err := netip.ParseAddr(apiwrite.NormalizeIPAddress(server.IP)); err == nil && address.Zone() == "" {
			p.trusted = append(p.trusted, address.String())
		}
	}
	slices.Sort(p.trusted)
	p.trusted = slices.Compact(p.trusted)
	return nil
}
