// Package tags has the pages of the tags.
package tags

import (
	"cmp"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/canvasview"
	"app/internal/clusternode"
	composephp "app/internal/compose/php"
	"app/internal/deployresource"
	"app/internal/inertia"
	"app/internal/logos"
	"app/internal/notify"
	"app/internal/phpvalue"
	"app/internal/places"
	"app/internal/teamresources"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/internal/webshell"
	"app/models"
)

type tag struct {
	id                     int64
	uuid, name             string
	applications, services int64
	position               int // The order of the database, which the tag switcher has.
}

// teamTags is ListTags. Two names that PHP finds equal, for example 1 and 01, are one row.
func teamTags(c *webauth.Context) ([]*tag, error) {
	enabled, err := clusternode.Enabled(c.Acting().Context(c))
	if err != nil {
		return nil, err
	}
	count := func(table, class, kept string) string {
		return `(SELECT count(*) FROM ` + table + ` r JOIN taggables x ON x.taggable_id=r.id WHERE x.tag_id=t.id AND x.taggable_type='App\Models\` + class + `' AND ` + kept + `)`
	}
	applications, services := count("applications", "Application", "r.deleted_at IS NULL"), count("services", "Service", "r.deleted_at IS NULL")
	if enabled { // A cluster application counts as an application, a cluster stack as a service.
		applications += "+" + count("node_workloads", "NodeWorkload", "r.preview_of_id IS NULL")
		services += "+" + count("node_stacks", "NodeStack", "true")
	}
	var out []*tag
	err = webshell.Rows(c, `SELECT t.id,t.uuid,t.name,`+applications+`,`+services+` FROM tags t WHERE t.team_id=$1 ORDER BY t.name`, func(rows *sql.Rows) error {
		t := &tag{}
		if err := rows.Scan(&t.id, &t.uuid, &t.name, &t.applications, &t.services); err != nil {
			return err
		}
		if findTag(out, t.name) == nil {
			t.position = len(out)
			out = append(out, t)
		}
		return nil
	}, c.Team.ID)
	slices.SortStableFunc(out, func(a, b *tag) int { return phpvalue.Compare(a.name, b.name) })
	return out, err
}

func findTag(tags []*tag, name string) *tag {
	if i := slices.IndexFunc(tags, func(t *tag) bool { return phpvalue.Compare(t.name, name) == 0 }); i >= 0 {
		return tags[i]
	}
	return nil
}

func tagRows(c *webauth.Context, tags []*tag) []inertia.Props {
	out := []inertia.Props{}
	for _, t := range tags {
		out = append(out, inertia.P("id", t.id, "name", t.name, "href", c.Path("tags.show", "tagName", t.name),
			"applicationsCount", t.applications, "servicesCount", t.services, "resourceCount", t.applications+t.services))
	}
	return out
}

func WithTag(handler func(*webauth.Context, *tag) (*webauth.Response, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		tags, err := teamTags(c)
		if err != nil {
			return nil, err
		}
		if t := findTag(tags, c.Params["tagName"]); t != nil {
			return handler(c, t)
		}
		return nil, webauth.NotFound
	}
}

func Show(c *webauth.Context) (*webauth.Response, error) {
	name := c.Params["tagName"]
	if name == "" && canvasview.Opens(c, "tags") {
		return c.Redirect(c.Path("tags.canvas")), nil
	}
	tags, err := teamTags(c)
	if err != nil {
		return nil, err
	}
	if name == "" {
		return tagList(c, tags, nil)
	}
	t := findTag(tags, name)
	if t == nil {
		return c.Redirect(c.Path("tags.show")), nil
	}
	return tagPage(c, t, tags)
}

func tagList(c *webauth.Context, tags []*tag, errors inertia.Props) (*webauth.Response, error) {
	writes, err := places.WritesTeam(c)
	if err != nil {
		return nil, err
	}
	var store any
	if writes {
		store = c.Path("tags.store")
	}
	props := inertia.P("title", "Tags | Coolify", "tags", tagRows(c, tags), "tag", nil, "viewMode", canvasview.ShownView(c, "tags", "grid"),
		"urls", inertia.P("store", store, "saveView", c.Path("shell.list-view", "page", "tags"), "canvas", c.Path("tags.canvas")))
	if errors != nil {
		props = props.With("errors", errors)
	}
	return c.Render("Tags/Show", props)
}

// tagged is an application or a service with the tag.
type tagged struct {
	id                                             int64
	uuid, name, project, projectName, env, envName string
	description                                    *string
	logo                                           logos.Source
	serviceType                                    string
}

func taggedResources(c *webauth.Context, t *tag, table string) ([]*tagged, error) {
	columns, class := `COALESCE(r.fqdn,''),COALESCE(r.is_archive_source,false),COALESCE(r.is_http_basic_auth_enabled,false),COALESCE(r.build_pack,''),COALESCE(r.source_type,''),''`, "Application"
	if table == "services" {
		columns, class = `'',false,false,'','',COALESCE(r.service_type,'')`, "Service"
	}
	var out []*tagged
	err := webshell.Rows(c, `SELECT r.id,r.uuid,COALESCE(r.name,''),r.description,p.uuid,p.name,e.uuid,e.name,`+columns+` FROM `+table+` r
 JOIN taggables x ON r.id=x.taggable_id JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id
 WHERE x.tag_id=$1 AND x.taggable_type=$2 AND r.deleted_at IS NULL ORDER BY r.id`, func(rows *sql.Rows) error {
		r := &tagged{}
		out = append(out, r)
		return rows.Scan(&r.id, &r.uuid, &r.name, &r.description, &r.project, &r.projectName, &r.env, &r.envName, &r.logo.Domains, &r.logo.Archive,
			&r.logo.BasicAuth, &r.logo.BuildPack, &r.logo.Source, &r.serviceType)
	}, t.id, `App\Models\`+class)
	return out, err
}

func tagPage(c *webauth.Context, t *tag, tags []*tag) (*webauth.Response, error) {
	applications, err := taggedResources(c, t, "applications")
	if err != nil {
		return nil, err
	}
	services, err := taggedResources(c, t, "services")
	if err != nil {
		return nil, err
	}
	catalog, err := logos.Templates(c)
	if err != nil {
		return nil, err
	}
	resources := []inertia.Props{}
	add := func(r *tagged, kind, icon string, logo any) {
		description := phpvalue.UCFirst(kind)
		if r.description != nil && apiwrite.Bool(*r.description) {
			description = *r.description
		}
		resources = append(resources, inertia.P("uuid", r.uuid, "name", r.name,
			"href", c.RouteURL("project."+kind+".configuration", "project_uuid", r.project, "environment_uuid", r.env, kind+"_uuid", r.uuid),
			"context", r.projectName+"/"+r.envName, "description", description, "logo", logo, "icon", icon))
	}
	for _, r := range applications {
		add(r, "application", "browser-code", logos.Application(c, r.logo))
	}
	for _, r := range services {
		add(r, "service", "layers", logos.Service(c, catalog, r.serviceType, r.name))
	}
	cluster, clusterApplications, err := clusterRows(c, t)
	if err != nil {
		return nil, err
	}
	resources = append(resources, cluster...)
	deployments, err := tagDeployments(c, t)
	if err != nil {
		return nil, err
	}
	writes, err := places.WritesTeam(c)
	if err != nil {
		return nil, err
	}
	webhook, err := tagWebhook(c, t.name)
	if err != nil {
		return nil, err
	}
	items := []inertia.Props{inertia.P("label", "All tags", "uuid", nil, "href", c.Path("tags.show"), "active", false)}
	for _, other := range slices.SortedFunc(slices.Values(tags), func(a, b *tag) int { return cmp.Compare(a.position, b.position) }) {
		items = append(items, inertia.P("label", other.name, "uuid", nil, "href", c.Path("tags.show", "tagName", other.name), "active", other.name == t.name))
	}
	link := func(name string) string { return c.Path(name, "tagName", t.name) }
	return c.Render("Tags/Show", inertia.P("title", "Tags | Coolify", "tags", tagRows(c, tags),
		"tag", inertia.P("name", t.name, "webhook", webhook, "applicationCount", len(applications)+clusterApplications, "resources", resources, "canDelete", writes),
		"deployments", deployments,
		"urls", inertia.P("connectCanvas", c.RouteURL("tags.canvas")+"?select="+url.QueryEscape("tag:"+t.uuid), "deployments", link("tags.deployments"),
			"resources", link("tags.resources"), "toggleResource", link("tags.resources.toggle"), "destroy", link("tags.destroy"), "redeploy", link("tags.redeploy")),
		"breadcrumbs", inertia.P("context", inertia.P("label", "Tags", "href", c.RouteURL("tags.show")),
			"switchers", []inertia.Props{inertia.P("title", "Tags", "label", t.name, "uuid", nil, "items", items, "status", nil)})))
}

// tagWebhook is generateTagDeployWebhook().
func tagWebhook(c *webauth.Context, name string) (webhook string, err error) {
	err = c.Write(func(u *apiwrite.Unit) error {
		settings, err := models.Find[models.InstanceSettings](u.Ctx, 0)
		if err != nil {
			return err
		}
		base, err := composephp.NewURL(notify.BaseURL(settings))
		webhook = base.String() + "/api/v1/deploy?tag=" + name
		return err
	})
	return webhook, err
}

func Deployments(c *webauth.Context, t *tag) (*webauth.Response, error) {
	rows, err := tagDeployments(c, t)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("deployments", rows))
}

// tagDeployments lists the queued and running deployments. They are grouped by server, in the order of the oldest one.
func tagDeployments(c *webauth.Context, t *tag) ([]inertia.Props, error) {
	var servers []string
	groups := map[string][]inertia.Props{}
	add := func(id int64, name, server *string, status string, url *string) {
		key := phpvalue.OrEmpty(server)
		if groups[key] == nil {
			servers = append(servers, key)
		}
		groups[key] = append(groups[key], inertia.P("id", id, "application_name", name, "server_name", server, "status", status, "deployment_url", url))
	}
	err := webshell.Rows(c, `SELECT q.id,q.application_name,q.server_name,q.status,q.deployment_url FROM application_deployment_queues q
 WHERE q.status IN ('in_progress','queued') AND q.application_id IN (SELECT r.id::text FROM applications r JOIN taggables x ON x.taggable_id=r.id
 WHERE x.tag_id=$1 AND x.taggable_type='App\Models\Application' AND r.deleted_at IS NULL) ORDER BY q.id`, func(rows *sql.Rows) error {
		var id int64
		var name, server, url *string
		var status string
		if err := rows.Scan(&id, &name, &server, &status, &url); err != nil {
			return err
		}
		add(id, name, server, status, url)
		return nil
	}, t.id)
	if err != nil {
		return nil, err
	}
	if err := clusterDeployments(c, t, add); err != nil {
		return nil, err
	}
	out := []inertia.Props{}
	for _, server := range servers {
		out = append(out, groups[server]...)
	}
	return out, nil
}

// newTag is CreateTag with the policy `create`.
func newTag(c *webauth.Context) (name string, err error) {
	writes, err := places.WritesTeam(c)
	if err != nil {
		return "", err
	}
	if !writes {
		return "", webauth.Forbidden
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		in := c.Form()
		if errs := in.Validate(map[string]string{"newTagName.regex": "A tag name cannot contain spaces."},
			apiwrite.F("newTagName", "required", "string", "min:2", "max:255", `regex:/^\S+$/`)); errs.Any() {
			return apiwrite.Invalid(errs)
		}
		name = phpvalue.ASCIILower(phpvalue.Trim(apiwrite.StripTags(in.Text("newTagName"))))
		if utf8.RuneCountInString(name) < 2 {
			return webauth.Fail("newTagName", "The tag name must be at least 2 characters after sanitization.")
		}
		taken, err := models.ExistsOwned[models.Tag](u.Ctx, c.Team.ID, "name=$2", name)
		if err != nil {
			return err
		}
		if taken {
			return webauth.Fail("newTagName", "A tag with this name already exists.")
		}
		_, err = models.Create[models.Tag](u.Ctx, apiwrite.M("name", name, "team_id", c.Team.ID))
		return err
	})
	return name, err
}

func Store(c *webauth.Context) (*webauth.Response, error) {
	name, err := newTag(c)
	if err == nil {
		return c.Redirect(c.Path("tags.show", "tagName", name)), nil
	}
	messages, err := canvasview.FormErrors(c, err)
	if err != nil {
		return nil, err
	}
	c.RenderAs(c.Path("tags.show"))
	tags, err := teamTags(c)
	if err != nil {
		return nil, err
	}
	return tagList(c, tags, messages)
}

func Resources(c *webauth.Context, t *tag) (*webauth.Response, error) {
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	resources, err := teamresources.List(c, c.Team.ID, access)
	if err != nil {
		return nil, err
	}
	has := map[string]bool{}
	if err := webshell.Rows(c, `SELECT taggable_type,taggable_id::text FROM taggables WHERE tag_id=$1`, func(rows *sql.Rows) error {
		var class, id string
		err := rows.Scan(&class, &id)
		has[class+"#"+id] = true
		return err
	}, t.id); err != nil {
		return nil, err
	}
	var contexts []string
	groups := map[string][]inertia.Props{}
	for _, r := range resources {
		context := r.Context()
		if groups[context] == nil {
			contexts = append(contexts, context)
		}
		groups[context] = append(groups[context], inertia.P("uuid", r.UUID, "name", r.Name, "tagged", has[r.Key()], "can_update", r.CanUpdate(access)))
	}
	slices.SortStableFunc(contexts, phpvalue.CompareNatural)
	out := []inertia.Props{}
	for _, context := range contexts {
		out = append(out, inertia.P("context", context, "resources", groups[context]))
	}
	return c.JSON(http.StatusOK, inertia.P("groups", out))
}

func errorReply(c *webauth.Context, status int, text string) (*webauth.Response, error) {
	return c.JSON(status, inertia.P("toast", webshell.Toast("error", text)))
}

func ToggleResource(c *webauth.Context, t *tag) (*webauth.Response, error) {
	uuid, _ := c.Input["uuid"].(string)
	found := false
	err := c.Write(func(u *apiwrite.Unit) error {
		place, err := teamresources.FindPlace(c, u, c.Team.ID, uuid)
		if err != nil || place == nil {
			return err
		}
		found = true
		if err := place.Authorize("update"); err != nil {
			return err
		}
		r := place.Resource
		result, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM taggables WHERE tag_id=$1 AND taggable_id=$2 AND taggable_type=$3", t.id, r.ID(), r.Model.Class)
		if err != nil {
			return err
		}
		if removed, err := result.RowsAffected(); err != nil || removed > 0 {
			return err
		}
		_, err = u.Tx.ExecContext(u.Ctx, "INSERT INTO taggables(tag_id,taggable_id,taggable_type) VALUES($1,$2,$3)", t.id, r.ID(), r.Model.Class)
		return err
	})
	if err != nil {
		status := http.StatusInternalServerError
		var abort *webauth.Abort
		if errors.As(err, &abort) && abort.Status == http.StatusForbidden {
			status = http.StatusForbidden
		}
		text, err := webshell.ErrorText(c, err)
		if err != nil {
			return nil, err
		}
		return errorReply(c, status, text)
	}
	if !found {
		return errorReply(c, http.StatusUnprocessableEntity, "Resource not found.")
	}
	return Resources(c, t)
}

func Destroy(c *webauth.Context, t *tag) (*webauth.Response, error) {
	writes, err := places.WritesTeam(c)
	if err != nil {
		return nil, err
	}
	if !writes {
		err = webauth.Forbidden
	} else {
		err = c.Write(func(u *apiwrite.Unit) error {
			tag, err := models.LoadOwned[models.Tag](u.Ctx, c.Team.ID, "id=$2", t.id)
			if err != nil || tag == nil {
				return err
			}
			record, err := models.Record(u.Ctx, tag)
			if err != nil {
				return err
			}
			// The audit event shows the counts.
			record.WithCount("applications", int64(t.applications))
			record.WithCount("services", int64(t.services))
			return u.Delete(record)
		})
	}
	if err != nil {
		text, err := webshell.ErrorText(c, err)
		if err != nil {
			return nil, err
		}
		return errorReply(c, http.StatusOK, text)
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", c.Path("tags.show")))
}

func Redeploy(c *webauth.Context, t *tag) (*webauth.Response, error) {
	started := false
	var refused []string
	cluster, err := clusterTargets(c, t)
	if err == nil {
		err = c.Write(func(u *apiwrite.Unit) error {
			var targets []*webplace.Place
			for _, table := range []string{"applications", "services"} {
				resources, err := taggedResources(c, t, table)
				if err != nil {
					return err
				}
				for _, r := range resources {
					place, err := webplace.FromUUID(c, u, teamresources.RecordKind(table), r.uuid)
					if err != nil {
						return err
					}
					if err := place.Authorize("deploy"); err != nil {
						return err
					}
					targets = append(targets, place)
				}
			}
			call := &apiwrite.Call{Unit: u, R: c.R, P: *u.Principal()}
			for _, place := range targets {
				refusal, err := deployresource.Redeploy(call, &apiwrite.Resource{Record: place.Resource, Project: place.Project.UUID, Environment: place.Environment.UUID})
				if err != nil {
					return err
				}
				if refusal == "" {
					started = true
				} else {
					refused = append(refused, phpvalue.EscapeHTML(place.Resource.Text("name")+": "+refusal))
				}
			}
			return nil
		})
	}
	if err == nil {
		var any bool
		var errs []string
		any, errs, err = cluster.deploy(c)
		started, refused = started || any, append(refused, errs...)
	}
	if err != nil {
		text, err := webshell.ErrorText(c, err)
		if err != nil {
			return nil, err
		}
		return errorReply(c, http.StatusOK, text)
	}
	switch {
	case len(refused) > 0:
		return c.JSON(http.StatusOK, inertia.P("toast", inertia.P("type", "error", "title", "Some applications were not deployed.", "description", strings.Join(refused, "<br>"))))
	case !started:
		return c.JSON(http.StatusOK, inertia.Props{})
	}
	return c.JSON(http.StatusOK, inertia.P("toast", inertia.P("type", "success", "title", "Mass deployment started.")))
}
