package traffic

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/compose"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/sqltext"
	"app/internal/webauth"
	"app/internal/webshell"
)

// resource is TrafficResource: an application or a service that Sentinel records traffic for.
type resource struct {
	id                      int64
	uuid, name              string
	service                 bool
	server, project, link   string
	domains, composeDomains string
	parts                   []part // the applications of a service
}

type part struct{ name, domains string }

type resources struct {
	c      *webauth.Context
	list   []*resource
	byUUID map[string]*resource
	found  map[string]owned
}

type owned struct {
	owner *resource
	host  string
}

const placed = ` JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id
 LEFT JOIN standalone_dockers d ON r.destination_type='App\Models\StandaloneDocker' AND d.id=r.destination_id
 LEFT JOIN swarm_dockers w ON r.destination_type='App\Models\SwarmDocker' AND w.id=r.destination_id
 LEFT JOIN servers ds ON ds.id=COALESCE(d.server_id,w.server_id) AND ds.deleted_at IS NULL`

// resourcesOf are the applications and services of the current team. They are the only source of names, so a key
// never shows a resource of another team.
func resourcesOf(c *webauth.Context) (*resources, error) { return resourcesIn(c, c.Team.ID, "") }

// resourcesIn are the resources of a team, or only the one with the uuid.
func resourcesIn(c *webauth.Context, team int64, uuid string) (*resources, error) {
	out := &resources{c: c, byUUID: map[string]*resource{}, found: map[string]owned{}}
	services := map[int64]*resource{}
	for _, query := range []sqltext.SQL{
		"SELECT false,r.id,r.uuid,r.name,p.uuid,p.name,e.uuid,COALESCE(ds.uuid,''),COALESCE(r.fqdn,''),COALESCE(r.docker_compose_domains,'') FROM applications r" + placed,
		"SELECT true,r.id,r.uuid,r.name,p.uuid,p.name,e.uuid,COALESCE(s.uuid,ds.uuid,''),'','' FROM services r" + placed +
			" LEFT JOIN servers s ON s.id=r.server_id AND s.deleted_at IS NULL",
	} {
		err := webshell.Rows(c, query+" WHERE p.team_id=$1 AND ($2='' OR r.uuid=$2) AND r.deleted_at IS NULL ORDER BY r.name", func(rows *sql.Rows) error {
			r := &resource{}
			var project, environment string
			if err := rows.Scan(&r.service, &r.id, &r.uuid, &r.name, &project, &r.project, &environment, &r.server, &r.domains, &r.composeDomains); err != nil {
				return err
			}
			if r.project == "" || r.project == "0" {
				r.project = "Ungrouped"
			}
			kind := "application"
			if r.service {
				kind, services[r.id] = "service", r
			}
			r.link = c.RouteURL("project."+kind+".analytics", "project_uuid", project, "environment_uuid", environment, kind+"_uuid", r.uuid)
			out.list, out.byUUID[r.uuid] = append(out.list, r), r
			return nil
		}, team, uuid)
		if err != nil {
			return nil, err
		}
	}
	return out, webshell.Rows(c, `SELECT a.service_id,a.name,COALESCE(a.fqdn,'') FROM service_applications a JOIN services r ON r.id=a.service_id
 JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id
 WHERE p.team_id=$1 AND r.deleted_at IS NULL AND a.deleted_at IS NULL ORDER BY a.id`, func(rows *sql.Rows) error {
		var service int64
		var p part
		if err := rows.Scan(&service, &p.name, &p.domains); err != nil {
			return err
		}
		if r := services[service]; r != nil {
			r.parts = append(r.parts, p)
		}
		return nil
	}, team)
}

// options are the resources on the servers under the names of their projects.
func (t *resources) options(servers []*Server, chosen string) ([]inertia.Props, map[string]bool) {
	known, projects, names := map[string]bool{}, map[string][]*resource{}, []string{}
	for _, r := range t.list {
		if !slices.ContainsFunc(servers, func(s *Server) bool { return s.UUID == r.server }) || chosen != "" && r.server != chosen {
			continue
		}
		known[r.uuid] = true
		if projects[r.project] == nil {
			names = append(names, r.project)
		}
		projects[r.project] = append(projects[r.project], r)
	}
	slices.SortStableFunc(names, phpvalue.Compare)
	out := []inertia.Props{}
	for _, name := range names {
		out = append(out, inertia.P("value", "__group_"+phpvalue.MD5(name), "label", name, "header", true))
		slices.SortStableFunc(projects[name], func(a, b *resource) int { return phpvalue.Compare(a.name, b.name) })
		for _, r := range projects[name] {
			label := r.name
			if r.service {
				label += " (Service)"
			}
			out = append(out, inertia.P("value", r.uuid, "label", label))
		}
	}
	return out, known
}

// lookup finds the resource of the team that owns a key of Sentinel, and the domain of the key.
func (t *resources) lookup(ctx context.Context, key string) (*resource, string, error) {
	if known, ok := t.found[key]; ok {
		return known.owner, known.host, nil
	}
	found := owned{owner: t.byUUID[key]}
	for end := strings.LastIndexByte(key, '-'); found.owner == nil && end > 0; end = strings.LastIndexByte(key[:end], '-') {
		found.owner = t.byUUID[key[:end]]
	}
	if found.owner != nil {
		var err error
		if found.host, err = t.domain(ctx, found.owner, strings.TrimPrefix(key[len(found.owner.uuid):], "-")); err != nil {
			return nil, "", err
		}
	}
	t.found[key] = found
	return found.owner, found.host, nil
}

var previewKey = regexp.MustCompile(`\A(?:pr-)?(\d+)(?:-(.+))?\z`)

// domain is TrafficResource::domainForKey(). suffix is the key after the UUID.
func (t *resources) domain(ctx context.Context, r *resource, suffix string) (string, error) {
	if suffix == "" {
		return r.primary(), nil
	}
	host := ""
	if r.service {
		if i := slices.IndexFunc(r.parts, func(p part) bool { return named(suffix, p.name) }); i >= 0 {
			host = firstHost(r.parts[i].domains)
		}
	} else {
		if match := previewKey.FindStringSubmatch(suffix); match != nil {
			if number, err := strconv.ParseInt(match[1], 10, 64); err == nil {
				var domains, composeDomains string
				err := t.c.App.DB.QueryRowContext(ctx, `SELECT COALESCE(fqdn,''),COALESCE(docker_compose_domains,'') FROM application_previews
 WHERE application_id=$1 AND pull_request_id=$2 AND deleted_at IS NULL ORDER BY pull_request_id DESC LIMIT 1`, r.id, number).Scan(&domains, &composeDomains)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return "", err
				}
				if host = firstHost(domains); match[2] != "" {
					host = hostOf(composeDomains, match[2])
				}
			}
		}
		if host == "" {
			host = hostOf(r.composeDomains, suffix)
		}
	}
	if host == "" {
		host = r.primary()
	}
	return host, nil
}

func (r *resource) primary() string {
	if host := firstHost(r.domains); host != "" {
		return host
	}
	for _, p := range slices.Concat(r.parts, composeParts(r.composeDomains)) {
		if host := firstHost(p.domains); host != "" {
			return host
		}
	}
	return ""
}

func named(suffix, service string) bool {
	return service != "" && (suffix == service || suffix == compose.RouterName(service))
}

func hostOf(composeDomains, suffix string) string {
	for _, p := range composeParts(composeDomains) {
		if named(suffix, p.name) {
			return firstHost(p.domains)
		}
	}
	return ""
}

func composeParts(text string) (out []part) {
	decoded, err := phpvalue.Decode([]byte(text))
	if err != nil {
		return nil
	}
	object, _ := decoded.(*phpvalue.Map)
	for _, name := range object.Keys() {
		if domains, ok := object.Child(name).Get("domain").(string); ok && phpvalue.Filled(domains) {
			out = append(out, part{name, domains})
		}
	}
	return out
}

func firstHost(domains string) string {
	first, _, _ := strings.Cut(domains, ",")
	url, ok := phpvalue.ParseURL(phpvalue.Trim(first))
	if !ok || url.Host == "0" {
		return ""
	}
	return url.Host
}
