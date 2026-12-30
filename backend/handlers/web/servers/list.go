package servers

import (
	"database/sql"
	"fmt"

	"app/internal/apiwrite"
	"app/internal/canvasview"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodelink"
	"app/internal/phptime"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

// renderIndex is ServerController::index(). view is the remembered view of the list.
func renderIndex(c *webauth.Context, view string) (*webauth.Response, error) {
	servers, err := teamServers(c)
	if err != nil {
		return nil, err
	}
	counts, err := resourceCounts(c, servers)
	if err != nil {
		return nil, err
	}
	rows, patches := []inertia.Props{}, false
	for _, s := range servers {
		row := s.listRow(c, counts[s.ID])
		patches = patches || row.Get("patchStatus") != nil
		var metrics any
		if s.Is("is_metrics_enabled") {
			metrics = c.Path("server.dashboard-metrics", "uuid", s.UUID)
		}
		rows = append(rows, append(row, inertia.P("addressUrl", c.Path("server.address", "uuid", s.UUID), "metricsUrl", metrics)...))
	}
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	enabled, err := clusternode.Enabled(c)
	if err != nil {
		return nil, err
	}
	used, err := nodelink.InUse(c)
	if err != nil {
		return nil, err
	}
	title, groups, addsNodes := "Servers", any(nil), enabled && c.Team.Admin()
	if enabled {
		title = "Servers & Clusters"
	}
	// Existing clusters stay in the list while Nodes are off. The page loads the groups again while a network syncs.
	if used && clusternode.View(access) {
		groups = inertia.Lazy(func() (any, error) { return clusterGroups(c, addsNodes) })
	}
	return c.Render("Server/Index", inertia.P("title", title+" | Coolify", "clusterServersEnabled", enabled, "clusterGroups", groups,
		"canCreateClusterServer", addsNodes, "canCreateCluster", addsNodes && c.App.Serves("server.clusters.store"), "servers", rows, "showPatches", patches, "viewMode", view,
		"canCreate", access.Allows("write", "", "", ""),
		"urls", inertia.P("create", c.Path("server.create"), "createClusterServer", c.Path("node.onboarding"), "storeCluster", c.Path("server.clusters.store"), "list", c.Path("server.index"), "canvas", c.Path("server.canvas.index"),
			"saveView", c.Path("shell.list-view", "page", "servers"))))
}

// teamServers returns the servers of the current team in the order of their name.
func teamServers(c *webauth.Context) ([]*Server, error) {
	ids, err := models.PluckOwned[models.Server, int64](c, c.Team.ID, "id", "name", "true")
	if err != nil {
		return nil, err
	}
	servers := []*Server{}
	for _, id := range ids {
		s, err := Load(c, c.App.DB, id)
		if err != nil {
			return nil, err
		}
		servers = append(servers, s)
	}
	return servers, nil
}

// resourceCounts is Server::definedResourceCounts().
func resourceCounts(c *webauth.Context, servers []*Server) (map[int64]int64, error) {
	ids, counts := []int64{}, map[int64]int64{}
	for _, s := range servers {
		ids = append(ids, s.ID)
	}
	placed := ""
	for _, table := range []string{"applications", "standalone_postgresqls", "standalone_redis", "standalone_mongodbs", "standalone_mysqls", "standalone_mariadbs",
		"standalone_keydbs", "standalone_dragonflies", "standalone_clickhouses", "standalone_sqlites"} {
		where := "deleted_at IS NULL"
		if table == "standalone_postgresqls" {
			where += " AND id<>0"
		}
		placed += "SELECT destination_type,destination_id FROM " + table + " WHERE " + where + " UNION ALL "
	}
	return counts, webshell.Rows(c, `SELECT server_id,count(*) FROM (
 SELECT d.server_id FROM (`+placed+`SELECT '',0 WHERE FALSE) r JOIN (SELECT 'App\Models\StandaloneDocker' AS kind,id,server_id FROM standalone_dockers
 UNION ALL SELECT 'App\Models\SwarmDocker',id,server_id FROM swarm_dockers) d ON d.kind=r.destination_type AND d.id=r.destination_id
 UNION ALL SELECT a.server_id FROM additional_destinations a JOIN applications p ON p.id=a.application_id AND p.deleted_at IS NULL
 UNION ALL SELECT server_id FROM services WHERE deleted_at IS NULL) n WHERE server_id=ANY($1) GROUP BY server_id`, func(rows *sql.Rows) error {
		var id, count int64
		err := rows.Scan(&id, &count)
		counts[id] = count
		return err
	}, ids)
}

// listRow is one row of BuildServerListRows.
func (s *Server) listRow(c *webauth.Context, resources int64) inertia.Props {
	now := c.App.Now()
	away, disabled := s.IsTransferredAway(), s.Server.Settings.ForceDisabled
	ready := s.Server.Settings.Reachable && s.Server.Settings.Usable && !disabled && !away
	attention := ready && s.ProxySet() && (s.Proxy.Get("status") != "running" || s.TraefikOutdated()) ||
		ready && s.SentinelEnabled() && s.SentinelStatus(now) == "out_of_sync"
	status, kind := "Validation required", "error"
	switch {
	case away:
		status = "Transferred away"
	case disabled:
		status = "Disabled"
	case attention:
		status, kind = "Attention required", "warning"
	case ready:
		status, kind = "Operational", "success"
	}
	var patch, checked any
	badges := []inertia.Props{}
	rebooting := false
	if at := Time(s.Settings.Get("patch_checked_at")); s.Admin(c) && !at.IsZero() {
		var updates, security int64
		reboot, failed := false, apiwrite.Filled(s.Settings.Get("patch_check_error"))
		if result, _ := decoded(s.Settings.Get("patch_check_result")).(*apiwrite.Map); result != nil && !failed {
			updates, security = apiwrite.Int(result.Get("total_updates")), apiwrite.Int(result.Get("security_updates"))
			reboot = result.Get("reboot_required") == true
		}
		badge := func(label, kind string) { badges = append(badges, inertia.P("label", label, "type", kind)) }
		switch {
		case failed:
			badge("Patch check failed", "error")
		case security > 0:
			badge(plural(security, "security update"), "error")
		case updates > 0:
			badge(plural(updates, "update"), "warning")
		default:
			badge("Up to date", "success")
		}
		if env, err := webaction.Environment(c); err == nil {
			_, rebooting, _ = env.Cache.Get(c, "server-rebooting:"+s.UUID)
		}
		if rebooting {
			badge("Rebooting…", "warning")
		} else if reboot {
			badge("Reboot required", "warning")
		}
		patch = inertia.P("failed", failed, "updates", updates, "security", security, "rebootRequired", reboot)
		checked = "Patches checked " + phptime.Ago(at, now)
	}
	return inertia.P("uuid", s.UUID, "name", s.Name, "description", s.Row.Get("description"), "href", c.Path("server.show", "server_uuid", s.UUID),
		"patchesHref", c.Path("server.security.patches", "server_uuid", s.UUID), "status", status, "statusType", kind, "resourceCount", resources,
		"patchStatus", patch, "rebooting", rebooting, "patchBadges", badges, "patchCheckedAt", checked)
}

// decoded reads a JSON value that a text column holds.
func decoded(value any) any {
	if text, ok := value.(string); ok {
		value, _ = apiwrite.Decode([]byte(text))
	}
	return value
}

func plural(count int64, noun string) string {
	if count != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", count, noun)
}

// Address is ServerController::address().
func Address(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["uuid"])
	if err != nil {
		return nil, err
	}
	return c.JSON(200, inertia.P("address", s.IP))
}

// Index is the list of the servers, or their canvas when the user looked at that last.
func Index(c *webauth.Context) (*webauth.Response, error) {
	view, canvas := canvasview.ListView(c, "servers", "table")
	if canvas {
		return c.Redirect(c.Path("server.canvas.index")), nil
	}
	return renderIndex(c, view)
}
