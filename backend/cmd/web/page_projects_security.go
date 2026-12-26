package main

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/serverupdates"
	"app/internal/vulnerabilities"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("security", securityPage)
		app.Handle("security.data", securityData)
	})
}

// The order is the urgency, as in App\Enums\SecurityFindingSeverity.
const (
	severityCritical = iota
	severityHigh
	severityMedium
	severityLow
)

var severities = []struct{ value, label, badge string }{{"critical", "Critical", "error"}, {"high", "High", "error"}, {"medium", "Medium", "warning"}, {"low", "Low", "neutral"}}

var findingCategories = [][2]string{{"server", "Servers"}, {"resource", "Resources"}, {"team", "Team"}}

// finding is one row of App\Services\Security\TeamSecurity. An empty text is null.
type finding struct {
	key                    string
	severity               int
	category               int
	title, detail, subject string
	subjectURL             string
	action, actionURL      string
}

const updateNowKey = "resource-update-now-"

// counted is "1 security update" or "3 security updates".
func counted(n int64, singular, plural string) string {
	if n == 1 {
		return "1 " + singular
	}
	return strconv.FormatInt(n, 10) + " " + plural
}

// security is TeamSecurity::load().
func (d *dashboardChecks) security() ([]finding, error) {
	if d.loadedFound {
		return d.found, nil
	}
	servers, err := d.servers()
	if err != nil {
		return nil, err
	}
	c, now := d.c, d.c.App.Now()
	var out []finding
	for _, s := range servers {
		if s.IsTransferredAway() {
			continue
		}
		found, err := serverFindings(c, s, now)
		if err != nil {
			return nil, err
		}
		out = append(out, found...)
	}
	updates, err := d.updateNow()
	if err != nil {
		return nil, err
	}
	for _, r := range updates {
		url := c.Path(r.page("vulnerabilities"), r.params()...)
		out = append(out, finding{updateNowKey + r.uuid, severityHigh, 1, "An image needs a security update now",
			"A vulnerability with a known exploit has a fix in a newer image.", r.name, url, "View", url})
	}
	resources, err := d.resources()
	if err != nil {
		return nil, err
	}
	for _, part := range []func() ([]finding, error){
		func() ([]finding, error) { return publicDatabases(c, resources) },
		func() ([]finding, error) { return riskyTokens(c, now) },
		func() ([]finding, error) { return membersWithoutTwoFactor(c) },
	} {
		found, err := part()
		if err != nil {
			return nil, err
		}
		out = append(out, found...)
	}
	slices.SortStableFunc(out, func(a, b finding) int {
		return cmp.Or(a.severity-b.severity, phpvalue.Compare(strings.ToLower(a.subject), strings.ToLower(b.subject)), phpvalue.Compare(a.key, b.key))
	})
	d.found, d.loadedFound = out, true
	return out, nil
}

// limited is Str::limit().
func limited(text string, columns int) string {
	if short := phpvalue.Limit(text, columns); len(short) < len(text) {
		return short + "..."
	}
	return text
}

func serverFindings(c *webauth.Context, s *fleetServer, now time.Time) (out []finding, err error) {
	page := func(route string) string { return c.Path(route, "server_uuid", s.UUID) }
	add := func(key string, severity int, title, detail, action, url string) {
		out = append(out, finding{key + s.UUID, severity, 0, title, detail, s.Name, page("server.show"), action, url})
	}
	status := s.patches()
	if status != nil && status.failure == "" && status.updates != 0 {
		severity, title, detail := severityLow, counted(status.updates, "package update", "package updates")+" pending", "Checked "
		if status.security > 0 {
			severity, title = severityHigh, counted(status.security, "security update", "security updates")+" pending"
			detail = counted(status.updates, "update", "updates") + " in total, checked "
		}
		detail += phptime.Ago(status.checked, now) + "."
		if status.reboot {
			detail += " A reboot is required."
		}
		add("server-updates-", severity, title, detail, "Update packages", page("server.security.patches"))
	}
	if s.Settings.Reachable && s.Settings.Usable && !s.Settings.ForceDisabled {
		title, detail := "", ""
		switch {
		case status == nil:
			title = "Packages were never checked for updates"
		case status.failure != "":
			title, detail = "The patch check failed", limited(status.failure, 200)
		case status.checked.Before(now.AddDate(0, 0, -7)):
			title, detail = "Packages were not checked for updates in the last 7 days", "Last checked "+phptime.Ago(status.checked, now)+"."
		}
		if title != "" {
			add("server-patch-check-", severityLow, title, detail, "Check now", page("server.security.patches"))
		}
	}
	if !s.securityUpdates {
		add("server-auto-updates-", severityLow, "Automatic security updates are off", "", "Turn on", page("server.security.patches"))
	}
	if s.hostScanned.Valid {
		found, err := vulnerabilities.HostFindings(s.hostFindings)
		if err != nil {
			return nil, err
		}
		fixable := map[string]int64{}
		for _, f := range found {
			if f.FixedIn != nil && !serverupdates.IsOtherKernelPackage(f.Package, f.Version, s.kernel) {
				fixable[f.Severity]++
			}
		}
		for severity, level := range []string{"critical", "high"} {
			n := fixable[level]
			if n == 0 {
				continue
			}
			it := "them"
			if n == 1 {
				it = "it"
			}
			add("server-host-"+level+"-", severity, counted(n, level+" vulnerability", level+" vulnerabilities")+" in OS packages",
				"A package update fixes "+it+". Scanned "+phptime.Ago(s.hostScanned.Time, now)+".", "View",
				page("server.security.vulnerabilities")+"#server-host-vulnerabilities-section")
		}
	}
	section := page("server.security") + "#server-host-key-section"
	if s.PendingHostKey.Valid && phpvalue.Filled(s.PendingHostKey.String) {
		add("server-host-key-", severityHigh, "The SSH host key changed", "The server sent a host key that does not match the pinned key. Confirm the change only if you expected it.", "Review", section)
	} else if s.keyCheckOff {
		add("server-host-key-", severityMedium, "The SSH host key check is off", "Coolify connects to the server without checking its host key.", "Turn on", section)
	}
	if !s.scansImages {
		add("server-image-scan-", severityLow, "Image scanning is off", "Images on this server are not checked for vulnerabilities.", "Turn on", page("server.security.vulnerabilities"))
	}
	return out, nil
}

func publicDatabases(c *webauth.Context, resources []*teamResource) ([]finding, error) {
	var out []finding
	add := func(uuid string, port *string, subject, url string) {
		detail := ""
		if port != nil && phpvalue.Filled(*port) {
			detail = "Port " + *port + " is published on the server. A firewall can still block it."
		}
		out = append(out, finding{"resource-public-port-" + uuid, severityMedium, 1, "The database is configured with a public port", detail, subject, url, "Review", url})
	}
	keys, queries, services := byKey(resources), []string{}, map[int64]*teamResource{}
	for _, table := range canvasTables[2:] {
		if table == "standalone_sqlites" {
			continue // They have no port.
		}
		queries = append(queries, `SELECT '`+table+`' AS source,id,public_port::text FROM `+table+` WHERE is_public AND deleted_at IS NULL`)
	}
	if err := webshell.Rows(c, strings.Join(queries, " UNION ALL "), func(rows *sql.Rows) error {
		var table string
		var id int64
		var port *string
		if err := rows.Scan(&table, &id, &port); err != nil {
			return err
		}
		if r := keys[modelOf(`App\Models\`+resourceModels[table], id)]; r != nil {
			add(r.uuid, port, r.name, c.Path("project.database.configuration", r.params()...))
		}
		return nil
	}); err != nil {
		return nil, err
	}
	ids := []int64{}
	for _, r := range resources {
		if r.table == "services" {
			ids, services[r.id] = append(ids, r.id), r
		}
	}
	return out, webshell.Rows(c, `SELECT service_id,uuid,COALESCE(NULLIF(btrim(human_name),''),name),human_name,public_port::text FROM service_databases
 WHERE is_public AND deleted_at IS NULL AND service_id=ANY($1) ORDER BY service_id,id`, func(rows *sql.Rows) error {
		var service int64
		var uuid, name string
		var human, port *string
		if err := rows.Scan(&service, &uuid, &name, &human, &port); err != nil {
			return err
		}
		if human != nil && phpvalue.Filled(*human) {
			name = *human
		}
		r := services[service]
		add(uuid, port, name+" in "+r.name, c.Path("project.service.index", append(r.params(), "stack_service_uuid", uuid)...))
		return nil
	}, ids)
}

func riskyTokens(c *webauth.Context, now time.Time) ([]finding, error) {
	var out []finding
	return out, webshell.Rows(c, `SELECT t.id,COALESCE(t.name,''),COALESCE(t.abilities,''),t.expires_at IS NULL,t.paused_at IS NOT NULL,u.id,u.name FROM personal_access_tokens t
 LEFT JOIN users u ON u.id=t.tokenable_id AND t.tokenable_type='App\Models\User' WHERE t.team_id=$1 AND (t.expires_at IS NULL OR t.expires_at>$2) ORDER BY t.id`, func(rows *sql.Rows) error {
		var id int64
		var name, raw string
		var endless, paused bool
		var owner *int64
		var ownerName *string
		if err := rows.Scan(&id, &name, &raw, &endless, &paused, &owner, &ownerName); err != nil {
			return err
		}
		var abilities []any
		_ = json.Unmarshal([]byte(raw), &abilities) // PHP reads other text as no abilities.
		root := slices.Contains(abilities, any("root"))
		f := finding{key: "team-token-" + strconv.FormatInt(id, 10), severity: severityLow, category: 2}
		switch {
		case root && endless:
			f.title = "An API token has root access and never expires"
		case root:
			f.title = "An API token has root access"
		case endless:
			f.title = "An API token never expires"
		default:
			return nil
		}
		if paused {
			f.detail = "It is paused, and gets its access again when it is resumed. "
		}
		if owner != nil && *owner == c.User.ID {
			f.action, f.actionURL = "Review", c.Path("security.api-tokens")
		} else {
			f.detail += "Only its owner can change it."
		}
		f.detail = strings.TrimSpace(f.detail)
		if ownerName == nil {
			f.subject = name + " (deleted user)"
		} else {
			f.subject = name + " (" + *ownerName + ")"
		}
		out = append(out, f)
		return nil
	}, strconv.FormatInt(c.Team.ID, 10), now.UTC())
}

func membersWithoutTwoFactor(c *webauth.Context) ([]finding, error) {
	var names []string
	if err := webshell.Rows(c, `SELECT u.name FROM users u JOIN team_user m ON m.user_id=u.id WHERE m.team_id=$1 AND u.two_factor_confirmed_at IS NULL ORDER BY u.name`, func(rows *sql.Rows) error {
		var name string
		err := rows.Scan(&name)
		names = append(names, name)
		return err
	}, c.Team.ID); err != nil || len(names) == 0 {
		return nil, err
	}
	detail := strings.Join(names[:min(5, len(names))], ", ")
	if len(names) > 5 {
		detail += " and " + strconv.Itoa(len(names)-5) + " more"
	}
	return []finding{{"team-two-factor", severityLow, 2, counted(int64(len(names)), "member has", "members have") + " no two-factor authentication", detail + ".",
		c.Team.Name, c.Path("team.index"), "View members", c.Path("team.member.index")}}, nil
}

// denied is abort(403).
var denied = &webauth.Abort{Status: http.StatusForbidden}

func orNil(text string) any {
	if text == "" {
		return nil
	}
	return text
}

func securityState(c *webauth.Context, checks *dashboardChecks) (inertia.Props, error) {
	findings, err := checks.security()
	if err != nil {
		return nil, err
	}
	search := c.Input.String("search")
	chosen := keep(queryList(c, "severities"), func(value string) bool {
		return slices.ContainsFunc(severities, func(s struct{ value, label, badge string }) bool { return s.value == value })
	})
	categories := keep(queryList(c, "categories"), func(value string) bool {
		return slices.ContainsFunc(findingCategories, func(category [2]string) bool { return category[0] == value })
	})
	needle, counts := strings.ToLower(phpvalue.Trim(search)), make([]int, len(severities))
	var shown []finding
	for _, f := range findings {
		if len(categories) > 0 && !slices.Contains(categories, findingCategories[f.category][0]) ||
			!strings.Contains(strings.ToLower(f.title+" "+f.detail+" "+f.subject), needle) {
			continue
		}
		counts[f.severity]++
		if len(chosen) == 0 || slices.Contains(chosen, severities[f.severity].value) {
			shown = append(shown, f)
		}
	}
	var options, groups []inertia.Props
	for i, severity := range severities {
		options = append(options, option(severity.value, severity.label).With("badgeType", severity.badge).With("count", counts[i]))
	}
	for _, category := range findingCategories {
		groups = append(groups, option(category[0], category[1]))
	}
	page, rows := paginate(c, len(shown)), []inertia.Props{}
	for _, f := range shown[page.from:page.to] {
		severity := severities[f.severity]
		rows = append(rows, inertia.P("key", f.key, "severity", severity.value, "severityLabel", severity.label, "badgeType", severity.badge, "title", f.title,
			"detail", orNil(f.detail), "subject", f.subject, "subjectUrl", orNil(f.subjectURL), "category", findingCategories[f.category][1],
			"actionLabel", cmp.Or(f.action, "Open"), "actionUrl", orNil(f.actionURL)))
	}
	return inertia.P("state", inertia.P("search", search, "severities", chosen, "categories", categories, "page", page.page, "perPage", page.perPage),
		"severityOptions", options, "categoryOptions", groups, "hasFilters", len(chosen) > 0 || len(categories) > 0 || phpvalue.Filled(search),
		"hasFindings", len(findings) > 0, "pagination", page.props(), "rows", rows), nil
}

func securityPage(c *webauth.Context) (*webauth.Response, error) {
	if !c.Team.Admin() {
		return nil, denied
	}
	checks := newChecks(c)
	tabs, err := checks.tabs()
	if err != nil {
		return nil, err
	}
	state, err := securityState(c, checks)
	if err != nil {
		return nil, err
	}
	return c.Render("Fleet/Security", inertia.P("title", "Security | Coolify", "dashboardTabs", tabs, "listing", state, "urls", inertia.P("data", c.Path("security.data"))))
}

func securityData(c *webauth.Context) (*webauth.Response, error) {
	if !c.Team.Admin() {
		return nil, denied
	}
	state, err := securityState(c, newChecks(c))
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, state)
}
