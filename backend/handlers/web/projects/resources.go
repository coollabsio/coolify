package projects

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/canvasview"
	"app/internal/compose"
	composephp "app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/inertia"
	"app/internal/logos"
	"app/internal/nodestack"
	"app/internal/phpvalue"
	"app/internal/places"
	"app/internal/resourcestatus"
	"app/internal/teamresources"
	"app/internal/vulnerabilities"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

// configStatus is ConfigSyncStatus::forEnvironment(), or nil without a link. The message names resources of the
// environment, so a user who can read only some of them does not get it.
func configStatus(c *webauth.Context, p *places.Place) (any, error) {
	var suspended, git bool
	var kind, uuid, commit, failure *string
	var plan []byte
	err := c.App.DB.QueryRowContext(c, `SELECT l.suspended_at IS NOT NULL,l.mode='git',r.status,r.uuid,r.commit_sha,r.error,r.plan
 FROM environment_config_links l LEFT JOIN LATERAL (SELECT status,uuid,commit_sha,error,plan FROM environment_config_revisions
 WHERE link_id=l.id AND status NOT IN ('skipped','superseded') ORDER BY id DESC LIMIT 1) r ON TRUE WHERE l.environment_id=$1 LIMIT 1`, p.Environment.ID).
		Scan(&suspended, &git, &kind, &uuid, &commit, &failure, &plan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	reads := p.Allows("read")
	status := func(state, tone, label string, message any) inertia.Props {
		if !reads {
			message = nil
		}
		return inertia.P("state", state, "tone", tone, "label", label, "needs_attention", reads && (state == "waiting" || state == "failed"), "message", message)
	}
	none := func(p inertia.Props) (any, error) { return p.With("commit", nil).With("revision_uuid", nil), nil }
	switch {
	case suspended:
		return none(status("paused", "neutral", "Sync paused", nil))
	case kind == nil && git:
		return none(status("waiting_first", "neutral", "Waiting for the first push", nil))
	case kind == nil:
		return none(status("waiting_first", "neutral", "Waiting for the first file", nil))
	}
	var short any
	text := ""
	if commit != nil && *commit != "" && *commit != "0" {
		text = (*commit)[:min(7, len(*commit))]
		short = text
	}
	suffix := func(separator string) string {
		if text == "" {
			return ""
		}
		return separator + text
	}
	var out inertia.Props
	switch *kind {
	case "applied":
		out = status("synced", "success", "Synced"+suffix(" · "), nil)
	case "applying", "planned":
		out = status("applying", "progress", "Applying"+suffix(" "), nil)
	case "waiting_approval":
		var stored struct{ Changes []struct{ Kind, Key string } }
		_ = json.Unmarshal(plan, &stored)
		label := composephp.String(len(stored.Changes)) + " changes need approval"
		if len(stored.Changes) == 1 {
			label = "1 change needs approval"
		}
		var removed, parts []string
		others := 0
		for _, change := range stored.Changes {
			if change.Kind != "remove" {
				others++
			} else if !slices.Contains(removed, change.Key) {
				removed = append(removed, change.Key)
			}
		}
		if len(removed) > 0 {
			parts = append(parts, "removes "+strings.Join(removed, ", "))
		}
		if others == 1 {
			parts = append(parts, "changes 1 setting")
		} else if others > 0 {
			parts = append(parts, "changes "+composephp.String(others)+" settings")
		}
		if parts == nil {
			parts = []string{"has changes"}
		}
		who := "This file"
		if text != "" {
			who = "Commit " + text
		}
		out = status("waiting", "warning", label, who+" "+strings.Join(parts, " and ")+". Deploys from this push wait.")
	default:
		reason := "unknown error."
		if failure != nil && *failure != "" && *failure != "0" {
			reason = *failure
		}
		out = status("failed", "error", "Sync failed", "The last sync failed: "+reason)
	}
	return out.With("commit", short).With("revision_uuid", uuid), nil
}

func Resources(c *webauth.Context) (*webauth.Response, error) {
	p, err := places.Find(c, false)
	if err != nil {
		return nil, err
	}
	if canvasview.Opens(c, "environment") {
		return c.Redirect(c.Path("project.environment.canvas", p.Params()...)), nil
	}
	status, err := configStatus(c, p)
	if err != nil {
		return nil, err
	}
	rows, err := resourceRows(c, p, status)
	if err != nil {
		return nil, err
	}
	breadcrumbs, err := places.Breadcrumbs(c, p)
	if err != nil {
		return nil, err
	}
	link := func(allowed bool, name string) any {
		if !allowed {
			return nil
		}
		return c.Path(name, p.Params()...)
	}
	e := p.Environment
	return c.Render("Project/Resources", inertia.P(
		"title", phpvalue.Shorten(e.Name, 10)+" > Resources | Coolify",
		"project", inertia.P("uuid", p.Project.UUID, "name", p.Project.Name, "url", c.Path("project.show", "project_uuid", p.Project.UUID)),
		"environment", inertia.P("uuid", e.UUID, "name", e.Name,
			"editUrl", link(p.Access.Allows("write", p.Project.UUID, "", ""), "project.environment.edit"),
			"sharedVariablesUrl", link(true, "shared-variables.environment.show"),
			"createResourceUrl", link(p.Allows("write"), "project.resource.create"),
			"listUrl", link(true, "project.resource.index"), "canvasUrl", link(true, "project.environment.canvas"),
			"configStatus", status, "configUrl", link(p.Allows("read"), "project.environment.configuration")),
		"resources", rows, "viewMode", canvasview.ShownView(c, "environment", "table"), "listViewUrl", c.Path("shell.list-view", "page", "environment"),
		"resourcesUrl", c.Path("project.resource.index.rows", "environment_uuid", e.UUID), "breadcrumbs", breadcrumbs))
}

// RefreshResources sends the rows again after a status change. The route has no project, so it uses only the current team.
func RefreshResources(c *webauth.Context) (*webauth.Response, error) {
	var project string
	err := c.App.DB.QueryRowContext(c, `SELECT p.uuid FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.uuid=$1 AND p.team_id=$2`,
		c.Params["environment_uuid"], c.Team.ID).Scan(&project)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, webauth.Missing("Environment")
	}
	if err != nil {
		return nil, err
	}
	c.Params["project_uuid"] = project
	p, err := places.Find(c, false)
	if err != nil {
		var missing *webauth.Abort
		if errors.As(err, &missing) {
			return nil, webauth.Missing("Environment")
		}
		return nil, err
	}
	status, err := configStatus(c, p)
	if err != nil {
		return nil, err
	}
	rows, err := resourceRows(c, p, status)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("resources", rows))
}

func listResources(c *webauth.Context, table string, p *places.Place) ([]*teamresources.Row, error) {
	granted, inEnvironments, resources := p.Access.Scope()
	out, err := teamresources.Rows(c, table, `r.environment_id=$1 AND ($2 OR $3::text=ANY($4) OR $5::text=ANY($6) OR r.uuid=ANY($7))`,
		p.Environment.ID, p.Access.WholeTeam(), p.Project.UUID, granted, p.Environment.UUID, inEnvironments, resources)
	slices.SortStableFunc(out, func(a, b *teamresources.Row) int { return phpvalue.Compare(a.Name, b.Name) })
	return out, err
}

// listOrder is ListEnvironmentResources::handle().
var listOrder = []string{"applications", "standalone_postgresqls", "standalone_redis", "standalone_mongodbs", "standalone_mysqls", "standalone_mariadbs",
	"standalone_keydbs", "standalone_dragonflies", "standalone_clickhouses", "standalone_influxdbs", "standalone_sqlites", "services"}

func resourceRows(c *webauth.Context, p *places.Place, config any) ([]inertia.Props, error) {
	linked := false
	if status, ok := config.(inertia.Props); ok {
		linked = status.Get("state") != "paused"
	}
	markers, err := vulnerabilities.Markers(c.R, c.App.DB, p.Team, p.Environment.UUID)
	if err != nil {
		return nil, err
	}
	out := []inertia.Props{}
	for _, table := range listOrder {
		items, err := listResources(c, table, p)
		if err != nil {
			return nil, err
		}
		if len(items) == 0 {
			continue
		}
		tags, err := teamresources.Tags(c, `App\Models\`+teamresources.Models[table], teamresources.IDs(items))
		if err != nil {
			return nil, err
		}
		var catalog []composestore.Entry
		var others map[int64][]string
		var services map[int64]string
		kind, label, route, icon := "database", "Database", "project.database.configuration", "database"
		switch table {
		case "applications":
			kind, label, route, icon = "application", "Application", "project.application.configuration", "browser-code"
			others, err = teamresources.ApplicationStatuses(c, teamresources.IDs(items))
		case "services":
			kind, label, route, icon = "service", "Service", "project.service.configuration", "layers"
			if services, err = teamresources.ServiceStatuses(c, teamresources.IDs(items)); err == nil {
				catalog, err = logos.Templates(c)
			}
		}
		if err != nil {
			return nil, err
		}
		for _, r := range items {
			update := false
			var domains, logo any
			switch table {
			case "applications":
				r.Status = resourcestatus.DestinationStatus(r.Status, others[r.ID])
				if r.Domains != nil {
					r.Logo.Domains = *r.Domains
				}
				domains, logo = r.PublicDomains(), logos.Application(c, r.Logo)
			case "services":
				r.Status, update = services[r.ID], outdatedTemplate(catalog, r)
				logo = logos.Service(c, catalog, r.ServiceType, r.Name)
			default:
				r.Status = resourcestatus.DestinationStatus(r.Status, nil)
				logo = logos.File(c, logos.Databases[table].Name, logos.Databases[table].Dark, nil)
			}
			stopped := strings.HasPrefix(r.Status, "exited") && r.LimitReached
			restarts := r.Restarts
			if stopped {
				restarts = max(restarts, r.Maximum)
			}
			server := "Unknown"
			if r.Server != nil {
				server = *r.Server
			}
			var security any
			if marker, ok := markers[r.UUID]; ok {
				security = marker
			}
			own := tags[r.ID]
			if own == nil {
				own = []inertia.Props{}
			}
			out = append(out, inertia.P("uuid", r.UUID, "name", r.Name, "type", kind, "typeLabel", label, "updateAvailable", update, "fqdn", domains,
				"description", r.Description, "status", r.Status, "restartLimitReached", stopped, "restartCount", restarts, "maxRestartCount", r.Maximum,
				"server_status", r.Functional, "hrefLink", c.Path(route, append(p.Params(), kind+"_uuid", r.UUID)...),
				"destination", inertia.P("server", inertia.P("name", server)), "tags", own, "security", security,
				"managed", linked && r.Key != nil && phpvalue.Filled(*r.Key), "logo", logo, "icon", icon))
		}
	}
	onClusters, err := clusterRows(c, p)
	if err != nil {
		return nil, err
	}
	stacks, err := stackRows(c, p)
	return slices.Concat(out, onClusters, stacks), err
}

// clusterRows are the applications on clusters.
func clusterRows(c *webauth.Context, p *places.Place) ([]inertia.Props, error) {
	granted, inEnvironments, resources := p.Access.Scope()
	// The image is the one of the latest revision. The target is the cluster of the first server.
	list, err := models.Select[struct {
		ID      int64   `db:"id"`
		Image   *string `db:"image"`
		Cluster *string `db:"cluster"`
	}](c, `SELECT r.id,(SELECT v.image FROM node_workload_revisions v WHERE v.node_workload_id=r.id ORDER BY v.id DESC LIMIT 1) AS image,
 (SELECT k.name FROM node_workload_nodes w JOIN nodes n ON n.id=w.node_id JOIN node_clusters k ON k.id=n.node_cluster_id WHERE w.node_workload_id=r.id ORDER BY w.node_id LIMIT 1) AS cluster
 FROM node_workloads r WHERE r.environment_id=$1 AND r.team_id=$2 AND `+places.ClusterApplications+`
 AND ($3 OR $4::text=ANY($5) OR $6::text=ANY($7) OR r.uuid=ANY($8)) ORDER BY r.id`,
		p.Environment.ID, p.Team, p.Access.WholeTeam(), p.Project.UUID, granted, p.Environment.UUID, inEnvironments, resources)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	ids, images, clusters := []int64{}, map[int64]*string{}, map[int64]string{}
	for _, r := range list {
		ids, images[r.ID], clusters[r.ID] = append(ids, r.ID), r.Image, "Unknown"
		if r.Cluster != nil {
			clusters[r.ID] = *r.Cluster
		}
	}
	var workloads []*models.NodeWorkload
	var statuses map[int64]string
	if err := c.Write(func(u *apiwrite.Unit) (err error) {
		if workloads, err = models.List[models.NodeWorkload](u.Ctx, "id", "id=ANY($1)", ids); err == nil {
			statuses, err = workload.Statuses(u, workloads...)
		}
		return err
	}); err != nil {
		return nil, err
	}
	tags, err := teamresources.Tags(c, `App\Models\NodeWorkload`, ids)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(workloads, func(a, b *models.NodeWorkload) int { return phpvalue.Compare(a.Name, b.Name) })
	out := []inertia.Props{}
	for _, w := range workloads {
		own := tags[w.ID]
		if own == nil {
			own = []inertia.Props{}
		}
		kind, label, icon := "cluster-application", "Cluster application", "browser-code"
		var logo any
		if workload.IsDatabase(w) {
			kind, label, icon = "cluster-database", "Cluster database", "database"
			logo = clusterEngineLogo(c, phpvalue.OrEmpty(w.DatabaseType))
		}
		out = append(out, inertia.P("uuid", w.UUID, "name", w.Name, "type", kind, "typeLabel", label, "updateAvailable", false, "fqdn", nil,
			"description", images[w.ID], "status", statuses[w.ID], "restartLimitReached", false, "restartCount", 0, "maxRestartCount", 0, "server_status", nil,
			"hrefLink", c.Path("project.cluster-application.show", append(p.Params(), "workload_uuid", w.UUID)...),
			"destination", inertia.P("server", inertia.P("name", clusters[w.ID])), "tags", own, "security", nil, "managed", false, "logo", logo, "icon", icon))
	}
	return out, nil
}

// stackRows are the Docker Compose stacks on clusters, one row for each stack.
func stackRows(c *webauth.Context, p *places.Place) ([]inertia.Props, error) {
	granted, inEnvironments, resources := p.Access.Scope()
	list, err := models.ListOwned[models.NodeStack](c, p.Team, "name, id", "environment_id=$2 AND ($3 OR $4::text=ANY($5) OR $6::text=ANY($7) OR uuid=ANY($8))",
		p.Environment.ID, p.Access.WholeTeam(), p.Project.UUID, granted, p.Environment.UUID, inEnvironments, resources)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	ids, clusterIDs := []int64{}, []int64{}
	for _, stack := range list {
		ids, clusterIDs = append(ids, stack.ID), append(clusterIDs, stack.NodeClusterID)
	}
	clusters, err := models.Related[models.NodeCluster](c, clusterIDs)
	if err != nil {
		return nil, err
	}
	var statuses map[int64]string
	if err := c.Write(func(u *apiwrite.Unit) (err error) {
		statuses, err = nodestack.Statuses(u, ids...)
		return err
	}); err != nil {
		return nil, err
	}
	tags, err := teamresources.Tags(c, `App\Models\NodeStack`, ids)
	if err != nil {
		return nil, err
	}
	out := []inertia.Props{}
	for _, stack := range list {
		own, status, cluster := tags[stack.ID], statuses[stack.ID], "Unknown"
		if own == nil {
			own = []inertia.Props{}
		}
		if state := phpvalue.OrEmpty(stack.DeployStatus); state == nodestack.Queued || state == nodestack.Deploying {
			status = "starting"
		}
		if found := clusters[stack.NodeClusterID]; found != nil {
			cluster = found.Name
		}
		out = append(out, inertia.P("uuid", stack.UUID, "name", stack.Name, "type", "cluster-stack", "typeLabel", "Cluster stack", "updateAvailable", false, "fqdn", nil,
			"description", stack.Template, "status", status, "restartLimitReached", false, "restartCount", 0, "maxRestartCount", 0, "server_status", nil,
			"hrefLink", c.Path("project.cluster-stack.show", append(p.Params(), "stack_uuid", stack.UUID)...),
			"destination", inertia.P("server", inertia.P("name", cluster)), "tags", own, "security", nil, "managed", false, "logo", nil, "icon", "layers"))
	}
	return out, nil
}

func clusterEngineLogo(c *webauth.Context, kind string) any {
	name, dark := "", false
	switch kind {
	case "postgresql":
		name = "postgres"
	case "mysql", "mariadb", "mongodb", "redis", "clickhouse":
		name = kind
	case "keydb":
		name, dark = "keydb", true
	case "dragonfly":
		name, dark = "dragonfly", true
	}
	if name == "" {
		return nil
	}
	return logos.File(c, name, dark, nil)
}

// outdatedTemplate is TemplateUpdateChecker::showBadge().
func outdatedTemplate(catalog []composestore.Entry, r *teamresources.Row) bool {
	at := slices.IndexFunc(catalog, func(e composestore.Entry) bool { return r.ServiceType != "" && e.Key == r.ServiceType })
	if at < 0 {
		return false
	}
	text, _ := catalog[at].Data.Get("compose").(string)
	decoded, err := base64.StdEncoding.DecodeString(text)
	if text == "" || err != nil {
		return false
	}
	current := compose.Fingerprint(string(decoded))
	return (r.Hash == nil || *r.Hash != current) && (r.Dismissed == nil || *r.Dismissed != current)
}
