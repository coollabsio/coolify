package webshell

import (
	"slices"

	"app/internal/cryptreader"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/sqltext"
	"app/internal/webauth"
)

// choice is one record in a breadcrumb switcher.
type choice struct {
	kind, uuid, name string
	ok               bool
	secret           string // The encrypted access token that decides ok.
}

// pick describes one switcher of ShellBreadcrumbs::forRequest().
type pick struct {
	title, okText, failText, failTone string
	event                             any
	unnamed                           map[string]string // The label of a record without a name, by its kind.
	route                             func(choice) string
}

func choices(c *webauth.Context, query sqltext.SQL) ([]choice, error) {
	rows, err := c.App.DB.QueryContext(c, query, c.Team.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []choice
	for rows.Next() {
		var item choice
		if err := rows.Scan(&item.kind, &item.uuid, &item.name, &item.ok, &item.secret); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (p pick) props(c *webauth.Context, uuid string, list []choice) (inertia.Props, bool, error) {
	at := slices.IndexFunc(list, func(item choice) bool { return item.uuid == uuid })
	if at < 0 {
		return nil, false, nil
	}
	current := list[at]
	ok := current.ok
	if current.secret != "" {
		token, err := cryptreader.String(c.App.Crypt, current.secret)
		if err != nil {
			return nil, false, err
		}
		ok = phpvalue.Trim(token) != ""
	}
	label := current.name
	if p.unnamed != nil && (label == "" || label == "0") {
		label = "Source"
	}
	items := []inertia.Props{}
	for _, item := range list {
		name := item.name
		if p.unnamed != nil && (name == "" || name == "0") {
			name = p.unnamed[item.kind]
		}
		items = append(items, inertia.P("label", name, "uuid", item.uuid, "href", p.route(item), "active", item.kind == current.kind && item.uuid == current.uuid))
	}
	return inertia.P("title", p.title, "label", label, "uuid", current.uuid, "items", items,
		"status", inertia.P("ok", ok, "okText", p.okText, "failText", p.failText, "failTone", p.failTone, "event", p.event)), true, nil
}

func sortChoices(list []choice) {
	slices.SortStableFunc(list, func(a, b choice) int { return phpvalue.Compare(a.name, b.name) })
}

// switchers lists the other storages, destinations or git sources of the team on the page of one of them.
func switchers(c *webauth.Context) ([]any, error) {
	out := []any{}
	if c.Team == nil {
		return out, nil
	}
	// The error page of a refused request has breadcrumbs too.
	if access, err := c.AccessTo(c.Team.ID); err != nil || !access.Allows("read", "", "", "") {
		return out, err
	}
	add := func(uuid string, query sqltext.SQL, sorted bool, p pick) error {
		list, err := choices(c, query)
		if err != nil {
			return err
		}
		if sorted {
			sortChoices(list)
		}
		props, found, err := p.props(c, uuid, list)
		if found {
			out = append(out, props)
		}
		return err
	}
	if uuid := c.Params["storage_uuid"]; uuid != "" {
		err := add(uuid, `SELECT 'storage',uuid,name,is_usable,'' FROM s3_storages WHERE team_id=$1 ORDER BY name,id`, false,
			pick{title: "Storage", okText: "Connected", failText: "Not usable", failTone: "error", event: "storage-status-changed",
				route: func(item choice) string { return c.RouteURL("storage.show", "storage_uuid", item.uuid) }})
		if err != nil {
			return nil, err
		}
	}
	if uuid := c.Params["destination_uuid"]; uuid != "" {
		// Server::isUsable(), with the standalone networks of each server before its Swarm networks.
		err := add(uuid, `SELECT d.kind,d.uuid,d.name,d.kind='standalone','' FROM servers s JOIN server_settings t ON t.server_id=s.id
 JOIN (SELECT 'standalone' AS kind,server_id,id,uuid,name FROM standalone_dockers UNION ALL SELECT 'swarm',server_id,id,uuid,name FROM swarm_dockers) d ON d.server_id=s.id
 WHERE s.team_id=$1 AND s.deleted_at IS NULL AND t.is_reachable AND t.is_usable AND NOT t.is_swarm_worker AND NOT t.force_disabled
 AND (t.server_role IN ('deployment','both') OR t.server_role IS NULL AND NOT t.is_build_server) ORDER BY s.name,s.id,d.kind,d.id`, true,
			pick{title: "Destinations", okText: "Docker", failText: "Deprecated", failTone: "warning",
				route: func(item choice) string { return c.RouteURL("destination.show", "destination_uuid", item.uuid) }})
		if err != nil {
			return nil, err
		}
	}
	for _, kind := range []string{"github", "gitlab", "gitea"} {
		uuid := c.Params[kind+"_app_uuid"]
		if uuid == "" {
			continue
		}
		err := add(uuid, `SELECT kind,uuid,COALESCE(name,''),ok,secret FROM (
 SELECT 1 AS o,'github' AS kind,id,uuid,name,installation_id IS NOT NULL AS ok,'' AS secret,team_id,is_system_wide,is_public FROM github_apps
 UNION ALL SELECT 2,'gitlab',id,uuid,name,false,COALESCE(access_token,''),team_id,is_system_wide,is_public FROM gitlab_apps
 UNION ALL SELECT 3,'gitea',id,uuid,name,false,COALESCE(access_token,''),team_id,is_system_wide,is_public FROM gitea_apps) s
 WHERE (team_id=$1 OR is_system_wide) AND NOT is_public ORDER BY o,id`, true,
			pick{title: "Sources", okText: "Connected", failText: "Setup incomplete", failTone: "warning",
				unnamed: map[string]string{"github": "GithubApp", "gitlab": "GitlabApp", "gitea": "GiteaApp"},
				route: func(item choice) string {
					return c.RouteURL("source."+item.kind+".show", item.kind+"_app_uuid", item.uuid)
				}})
		if err != nil {
			return nil, err
		}
		break
	}
	return out, nil
}
