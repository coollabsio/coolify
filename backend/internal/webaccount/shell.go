package webaccount

import (
	"database/sql"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/nophp"
	"app/internal/notify"
	"app/internal/outbound"
	"app/internal/serversetup"
	"app/internal/webauth"
)

func registerShell(app *webauth.App) {
	app.Handle("shell.team.switch", switchTeam)
	app.Handle("shell.list-view", saveListView)
	app.Handle("shell.deployments", deployments)
	app.Handle("shell.feedback", feedback)
	app.Handle("profile.starred-menu-items", starMenuItems)
	app.Handle("profile.appearance", appearance)
	app.Handle("profile.appearance.interface", chooseInterface)
	app.Handle("team.select", selectTeam)
	app.Handle("team.select.store", storeTeam)
	app.Handle("admin.index", rootOnly(adminPage))
	app.Handle("admin.search", rootOnly(findUsers))
	app.Handle("admin.switch-user", rootOnly(switchUser))
	app.Handle("admin.back", rootOnly(returnToRoot))
}

// askedTeam is the switch to the team of a form. It is false for a team that the user is not a member of.
func askedTeam(c *webauth.Context) (bool, error) {
	form := c.Form()
	if errs := form.Validate(nil, apiwrite.F("team_id", "required|integer")); errs.Any() {
		return false, webauth.Errors(errs)
	}
	return c.SwitchTeam(apiwrite.Int(form.Get("team_id")))
}

func switchTeam(c *webauth.Context) (*webauth.Response, error) {
	switched, err := askedTeam(c)
	if err == nil && !switched {
		err = refused
	}
	if err != nil {
		return nil, err
	}
	return c.Redirect(c.Path("dashboard")), nil
}

// selectTeam shows the teams only to a user of several teams without a current one. The pipeline sends the others away.
func selectTeam(c *webauth.Context) (*webauth.Response, error) {
	if c.Team != nil || len(c.User.Teams()) <= 1 {
		return c.Redirect(c.Path("dashboard")), nil
	}
	teams := []inertia.Props{}
	for _, team := range c.User.Teams() {
		teams = append(teams, inertia.P("id", team.ID, "name", team.Name))
	}
	return c.Render("Account/SelectTeam", inertia.P("teams", teams, "url", c.Path("team.select.store")))
}

func storeTeam(c *webauth.Context) (*webauth.Response, error) {
	switched, err := askedTeam(c)
	if err != nil {
		return nil, err
	}
	if !switched {
		return selectTeam(c)
	}
	return c.Redirect(c.Path("dashboard")), nil
}

var (
	listPages = []string{"servers", "server_resources", "projects", "project", "environment", "tags", "team_variables", "project_variables",
		"environment_variables", "server_variables", "dashboard", "dashboard_servers"}
	listViews = []string{"table", "grid", "list"}
)

func saveListView(c *webauth.Context) (*webauth.Response, error) {
	page, view := c.Params["page"], c.Input.String("view")
	if slices.Contains(listPages, page) && slices.Contains(listViews, view) {
		c.Cookies.Forever("coolify_"+strconv.FormatInt(c.User.ID, 10)+"_"+page+"_view", view)
	}
	return c.Empty(http.StatusNoContent), nil
}

// deployments is ListActiveDeployments of the session team, with only what the user may see.
func deployments(c *webauth.Context) (*webauth.Response, error) {
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	projects, environments, resources := access.Scope()
	list := []inertia.Props{}
	err = scan(c, `SELECT q.application_name,CASE WHEN a.deleted_at IS NULL THEN a.uuid END,q.deployment_url,q.status,q.server_name,NULLIF(q.pull_request_id,0)
 FROM application_deployment_queues q JOIN applications a ON a.id::text=q.application_id JOIN environments e ON e.id=a.environment_id JOIN projects p ON p.id=e.project_id
 WHERE p.team_id=$1 AND q.status IN ('in_progress','queued')
 AND ($2 OR a.deleted_at IS NULL AND (p.uuid=ANY($3) OR e.uuid=ANY($4) OR a.uuid=ANY($5))) ORDER BY q.id`, func(rows *sql.Rows) error {
		var name, uuid, url, server *string
		var status string
		var pull *int64
		if err := rows.Scan(&name, &uuid, &url, &status, &server, &pull); err != nil {
			return err
		}
		list = append(list, inertia.P("applicationName", name, "applicationUuid", uuid, "url", url, "status", status, "serverName", server, "pullRequestId", pull))
		return nil
	}, c.Team.ID, access.WholeTeam(), projects, environments, resources)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("deployments", list))
}

const feedbackURL = "https://app.coolify.io/api/feedback"

func feedback(c *webauth.Context) (*webauth.Response, error) {
	answer := func(status int, kind, title, text string) (*webauth.Response, error) {
		return c.JSON(status, inertia.P("toast", inertia.P("type", kind, "title", serversetup.EscapeHTML(title), "description", serversetup.EscapeHTML(text))))
	}
	form := c.Form()
	if errs := form.Validate(nil, apiwrite.F("description", "required|string|min:10|max:1000"), apiwrite.F("subject", "required|string|min:3|max:600")); errs.Any() {
		return answer(http.StatusUnprocessableEntity, "error", "Error", errs.Summary())
	}
	message, err := c.LimitForm("feedback", 3, 30)
	if err != nil {
		return nil, err
	}
	if message != "" {
		return answer(http.StatusTooManyRequests, "error", "Error", message)
	}
	const sent = "We will get in touch with you as soon as possible."
	d := Jobs(c)
	settings, err := notify.InstanceSettings(c, d)
	if err != nil {
		return nil, err
	}
	if notify.Provider(settings) != "" {
		if err := notify.SendInstance(c, d, settings, notify.Feedback(form.Text("subject"), form.Text("description")), false, c.User.Email, "feedback@coollabs.io"); err != nil {
			return answer(http.StatusInternalServerError, "error", "Error", err.Error())
		}
		return answer(http.StatusOK, "success", "Feedback sent.", sent)
	}
	response, err := c.App.Write.HTTP.Do(c, outbound.Request{Method: "POST", URL: feedbackURL, Timeout: 10 * time.Second, JSON: apiwrite.M("content",
		"User: `"+c.User.Email+"` with subject: `"+form.Text("subject")+"` has the following problem: `"+form.Text("description")+"`")})
	if err != nil || !response.Successful() {
		return answer(http.StatusBadGateway, "error", "Feedback could not be sent.", "Please try again later or contact us on Discord.")
	}
	return answer(http.StatusOK, "success", "Feedback sent.", sent)
}

var starredMenus = map[string]string{"application": "project.application.", "service": "project.service.", "database": "project.database.", "server": "server."}

func starMenuItems(c *webauth.Context) (*webauth.Response, error) {
	form := c.Form()
	errs := form.Validate(nil, apiwrite.F("menu", "required|string|in:application,service,database,server"), apiwrite.F("items", "present|array|max:50"),
		apiwrite.F("items.*", "required|string|distinct|max:100"))
	if errs.Any() {
		return nil, webauth.Errors(errs)
	}
	menu, items := form.Text("menu"), []any{}
	names, _ := form.Get("items").([]any)
	if fields, ok := form.Get("items").(*apiwrite.Map); ok {
		for _, key := range fields.Keys() {
			names = append(names, fields.Get(key))
		}
	}
	for _, name := range names {
		if text := apiwrite.String(name); strings.HasPrefix(text, starredMenus[menu]) && c.App.Table.Named(text) != nil {
			items = append(items, text)
		}
	}
	err := c.Write(func(u *apiwrite.Unit) error {
		user, err := u.Load("user", "id=$1", c.User.ID)
		if err != nil {
			return err
		}
		starred, ok := user.Get("starred_menu_items").(*apiwrite.Map)
		if !ok {
			starred = apiwrite.M()
		}
		starred.Set(menu, items)
		if err := user.Set("starred_menu_items", starred); err != nil {
			return err
		}
		return u.Save(user)
	})
	if err != nil {
		return nil, err
	}
	return c.Empty(http.StatusNoContent), nil
}

// appearance offers the choice of the interface only with PHP, which serves the classic one.
func appearance(c *webauth.Context) (*webauth.Response, error) {
	if nophp.On() {
		return c.Render("Profile/Appearance", inertia.P("title", "Appearance | Coolify"))
	}
	stack := c.PreferredUI()
	if stack == "" {
		stack = "livewire"
	}
	return c.Render("Profile/Appearance", inertia.P("title", "Appearance | Coolify", "interface", stack, "interfaceUrl", c.Path("profile.appearance.interface")))
}

func chooseInterface(c *webauth.Context) (*webauth.Response, error) {
	if nophp.On() {
		return nil, &webauth.Abort{Status: http.StatusNotFound}
	}
	form := c.Form()
	if errs := form.Validate(nil, apiwrite.F("interface", "required|string|in:livewire,svelte")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	c.Cookies.Set("coolify_ui_stack", form.Text("interface"), 365*24*time.Hour)
	return c.JSON(http.StatusOK, inertia.P("interface", form.Text("interface"), "redirect", c.Path("profile.appearance")))
}
