package main

import (
	"bytes"
	"cmp"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/application"
	composephp "app/internal/compose/php"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/vulnerabilities"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("vulnerabilities", vulnerabilitiesPage)
		app.Handle("vulnerabilities.data", vulnerabilitiesData)
		app.Handle("vulnerabilities.export", vulnerabilitiesExport)
	})
}

// fleetListing is FleetListing: the vulnerabilities tab for one search and one set of filters.
type fleetListing struct {
	c                            *webauth.Context
	fleet                        *vulnerabilities.Fleet
	places                       map[string]*teamResource
	servers                      map[string]string // name by UUID
	notScanning                  int
	search                       string
	serverOptions, projectOption []inertia.Props
	inServers, inProjects        []string
	statuses                     []string
	showNotChecked, searching    bool
	inScope, rows                []*vulnerabilities.FleetItem
}

func (l *fleetListing) place(i *vulnerabilities.FleetItem) *teamResource {
	return l.places[i.Model+"#"+i.UUID]
}

func newFleetListing(c *webauth.Context) (*fleetListing, error) {
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	resources, err := teamResources(c, c.Team.ID, access)
	if err != nil {
		return nil, err
	}
	l := &fleetListing{c: c, places: map[string]*teamResource{}, servers: map[string]string{}, search: c.Input.String("search"), showNotChecked: c.Input.Bool("showNotChecked")}
	for _, r := range resources {
		l.places[resourceModels[r.table]+"#"+r.uuid] = r
	}
	if err := webshell.Rows(c, `SELECT s.uuid,s.name,COALESCE(t.is_image_scan_enabled,false) OR COALESCE((s.server_metadata::jsonb)->'transfer'->>'status','')='transferred'
 FROM servers s LEFT JOIN server_settings t ON t.server_id=s.id WHERE s.team_id=$1 AND s.deleted_at IS NULL`, func(rows *sql.Rows) error {
		var uuid, name string
		var scans bool
		if err := rows.Scan(&uuid, &name, &scans); err != nil {
			return err
		}
		l.servers[uuid] = name
		if !scans {
			l.notScanning++
		}
		return nil
	}, c.Team.ID); err != nil {
		return nil, err
	}
	// The fleet keeps its transaction while single queries run.
	if l.fleet, err = vulnerabilities.LoadFleet(c.R, c.App.Write.Effects.Writer, c.Team.ID, func(project, environment, uuid string) bool {
		return access.Allows("read", project, environment, uuid)
	}); err != nil {
		return nil, err
	}
	defer l.fleet.Close()
	l.fleet.Items = slices.DeleteFunc(l.fleet.Items, func(i *vulnerabilities.FleetItem) bool { return l.place(i) == nil })
	var others []string
	for _, i := range l.fleet.Items {
		if _, known := l.servers[i.Server]; !known && i.Server != "" {
			others = append(others, i.Server)
		}
	}
	if len(others) > 0 {
		// A resource of the team can be on a server of another team.
		if err := webshell.Rows(c, `SELECT uuid,name FROM servers WHERE uuid=ANY($1) AND deleted_at IS NULL`, func(rows *sql.Rows) error {
			var uuid, name string
			err := rows.Scan(&uuid, &name)
			l.servers[uuid] = name
			return err
		}, others); err != nil {
			return nil, err
		}
	}
	return l, l.build()
}

func (l *fleetListing) build() error {
	servers, projects := map[string]string{}, map[string]string{}
	var serverOrder, projectOrder []string
	for _, i := range l.fleet.Items {
		if _, known := servers[i.Server]; !known && i.Server != "" {
			servers[i.Server], serverOrder = l.servers[i.Server], append(serverOrder, i.Server)
		}
		if p := l.place(i); projects[p.project] == "" {
			projects[p.project], projectOrder = p.projectName, append(projectOrder, p.project)
		}
	}
	l.serverOptions, l.projectOption = namedOptions(servers, serverOrder), namedOptions(projects, projectOrder)
	l.inServers = keep(queryList(l.c, "servers"), func(uuid string) bool { return slices.Contains(serverOrder, uuid) })
	l.inProjects = keep(queryList(l.c, "projects"), func(uuid string) bool { return slices.Contains(projectOrder, uuid) })
	l.statuses = keep(queryList(l.c, "statuses"), func(status string) bool { return slices.Contains(vulnerabilities.StatusOrder, status) })
	l.searching = phpvalue.Trim(l.search) != ""
	for _, i := range l.fleet.Items {
		if len(l.inServers) > 0 && !slices.Contains(l.inServers, i.Server) || len(l.inProjects) > 0 && !slices.Contains(l.inProjects, l.place(i).project) {
			continue
		}
		l.inScope = append(l.inScope, i)
		shown := slices.Contains(l.statuses, i.Status)
		if len(l.statuses) == 0 {
			shown = l.showNotChecked || i.Status != "not_checked"
		}
		if shown && (!l.searching || i.Scanned()) {
			l.rows = append(l.rows, i)
		}
	}
	rank := func(a, b *vulnerabilities.FleetItem) int {
		return slices.Index(vulnerabilities.StatusOrder, a.Status) - slices.Index(vulnerabilities.StatusOrder, b.Status)
	}
	if l.searching {
		found, err := l.fleet.Search(l.rows, l.search)
		if err != nil {
			return err
		}
		l.rows, rank = found, func(a, b *vulnerabilities.FleetItem) int { return a.Match.Rank(b.Match) }
	}
	slices.SortStableFunc(l.rows, func(a, b *vulnerabilities.FleetItem) int {
		return cmp.Or(rank(a, b), application.CompareNatural(a.Name, b.Name))
	})
	return nil
}

func (l *fleetListing) state() (inertia.Props, error) {
	counts, notScanned, unscannedServers := map[string]int{}, 0, map[string]bool{}
	for _, i := range l.inScope {
		counts[i.Status]++
		if i.Status == "not_checked" {
			notScanned++
			if i.Server != "" {
				unscannedServers[i.Server] = true
			}
		}
	}
	var line, toggle any
	if notScanned > 0 {
		text := counted(int64(notScanned), "resource", "resources")
		if n := len(unscannedServers); n > 0 {
			text += " on " + counted(int64(n), "server", "servers")
		}
		verb := " were"
		if notScanned == 1 {
			verb = " was"
		}
		line = text + verb + " not scanned, so Coolify cannot tell."
		if len(l.statuses) == 0 && !l.searching {
			if toggle = "Show them"; l.showNotChecked {
				toggle = "Hide them"
			}
		}
	}
	options := []inertia.Props{}
	for _, status := range vulnerabilities.StatusOrder {
		options = append(options, option(status, vulnerabilities.StatusLabel(status)).With("count", counts[status]))
	}
	notScanning := 0
	if l.c.Team.Admin() {
		notScanning = l.notScanning
	}
	page := paginate(l.c, len(l.rows))
	rows, err := l.tableRows(l.rows[page.from:page.to])
	if err != nil {
		return nil, err
	}
	return inertia.P(
		"state", inertia.P("search", l.search, "servers", l.inServers, "projects", l.inProjects, "statuses", l.statuses, "showNotChecked", l.showNotChecked, "page", page.page, "perPage", page.perPage),
		"shownCount", len(l.rows), "searching", l.searching, "notScannedLine", line, "notCheckedToggle", toggle,
		"hidesNotChecked", len(l.statuses) == 0 && !l.showNotChecked && notScanned > 0, "searchCapped", l.searching && l.fleet.Capped,
		"maxDecodedScans", vulnerabilities.MaxDecodedScans, "serversNotScanning", notScanning, "serverOptions", l.serverOptions, "projectOptions", l.projectOption,
		"statusOptions", options, "hasFilters", len(l.inServers)+len(l.inProjects)+len(l.statuses) > 0, "hasResources", len(l.fleet.Items) > 0,
		"pagination", page.props(), "rows", rows), nil
}

var securityBadges = map[string]string{"update_now": "error", "update_available": "warning", "no_fix": "neutral", "check_needed": "neutral"}

func (l *fleetListing) tableRows(items []*vulnerabilities.FleetItem) ([]inertia.Props, error) {
	resources := make([]*teamResource, len(items))
	for i, item := range items {
		resources[i] = l.place(item)
	}
	images, err := logos(l.c, resources)
	if err != nil {
		return nil, err
	}
	rows := []inertia.Props{}
	for i, item := range items {
		r := resources[i]
		var line, action, match, checked any
		if l.searching {
			m := item.Match
			var fixed any
			if m.State == "fixed" && m.FixedIn != nil && phpvalue.Filled(*m.FixedIn) {
				fixed = *m.FixedIn
			}
			match = inertia.P("severity", m.Severity, "id", m.ID, "package", m.Package, "version", m.Version, "more", m.More,
				"stateLabel", vulnerabilities.FixStateLabels[m.State], "fixedIn", fixed)
		} else {
			line = orNil(item.ImagesLine())
			if a := item.Action(); a != nil {
				action = inertia.P("text", a.Text, "link", a.Link, "muted", a.Muted)
			}
		}
		if at := item.CheckedAt(); at != nil {
			checked = inertia.P("human", phptime.Ago(*at, l.c.App.Now()), "title", dayDateTime(sql.NullTime{Time: *at, Valid: true}))
		}
		rows = append(rows, inertia.P("key", `App\Models\`+item.Model+":"+strconv.FormatInt(r.id, 10), "name", r.name, "logo", images[r.key()], "icon", r.icon(),
			"link", l.c.Path(r.page("vulnerabilities"), r.params()...), "place", r.context(), "statusLabel", vulnerabilities.StatusLabel(item.Status),
			"badgeType", orNil(securityBadges[item.Status]), "imagesLine", line, "action", action, "match", match, "server", l.server(item), "checkedAt", checked))
	}
	return rows, nil
}

func (l *fleetListing) server(i *vulnerabilities.FleetItem) any {
	if name, known := l.servers[i.Server]; known {
		return name
	}
	return nil
}

func vulnerabilitiesPage(c *webauth.Context) (*webauth.Response, error) {
	l, err := newFleetListing(c)
	if err != nil {
		return nil, err
	}
	state, err := l.state()
	if err != nil {
		return nil, err
	}
	tabs, err := newChecks(c).tabs()
	if err != nil {
		return nil, err
	}
	return c.Render("Fleet/Vulnerabilities", inertia.P("title", "Vulnerabilities | Coolify", "dashboardTabs", tabs, "fleet", state, "teamId", c.Team.ID,
		"urls", inertia.P("data", c.Path("vulnerabilities.data"), "export", c.Path("vulnerabilities.export"), "servers", c.Path("server.index"))))
}

func vulnerabilitiesData(c *webauth.Context) (*webauth.Response, error) {
	l, err := newFleetListing(c)
	if err != nil {
		return nil, err
	}
	state, err := l.state()
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, state)
}

// vulnerabilitiesExport copies the shown rows as a Markdown table, or downloads them.
func vulnerabilitiesExport(c *webauth.Context) (*webauth.Response, error) {
	format := c.Input.String("format")
	if format != "markdown" && format != "csv" && format != "json" {
		return nil, webauth.NotFound
	}
	l, err := newFleetListing(c)
	if err != nil {
		return nil, err
	}
	now := c.App.Now().UTC()
	kind, content := "text/csv; charset=UTF-8", ""
	switch format {
	case "markdown":
		return c.JSON(http.StatusOK, inertia.P("text", l.markdown()))
	case "csv":
		content = l.csv()
	default:
		kind = "application/json"
		if content, err = l.json(now); err != nil {
			return nil, err
		}
	}
	name := composephp.Slug(c.Team.Name)
	if !apiwrite.Bool(name) {
		name = "team"
	}
	return &webauth.Response{Status: http.StatusOK, Body: []byte(content), Header: http.Header{"Content-Type": {kind}, "Cache-Control": {"no-cache, private"},
		"Content-Disposition": {"attachment; filename=" + name + "-security-" + now.Format(time.DateOnly) + "." + format}}}, nil
}

// entry has the fields of a row in an export.
func (l *fleetListing) entry(i *vulnerabilities.FleetItem) *apiwrite.Map {
	r := l.place(i)
	entry := apiwrite.M("resource", r.name, "type", r.kind(), "project", r.projectName, "environment", r.environmentName, "server", l.server(i),
		"status", vulnerabilities.StatusLabel(i.Status))
	if l.searching {
		m := i.Match
		var fixed any
		if m.FixedIn != nil && phpvalue.Filled(*m.FixedIn) {
			fixed = *m.FixedIn
		}
		entry.Set("match_id", m.ID)
		entry.Set("severity", strings.ToUpper(m.Severity[:1])+m.Severity[1:])
		entry.Set("package", m.Package)
		entry.Set("version", m.Version)
		entry.Set("state", vulnerabilities.FixStateLabels[m.State])
		entry.Set("fixed_in", fixed)
		entry.Set("other_matches", int64(m.More))
	} else {
		var action any
		if a := i.Action(); a != nil {
			action = a.Text
		}
		entry.Set("action", action)
		entry.Set("images", orNil(i.ImagesLine()))
	}
	var checked any
	if at := i.CheckedAt(); at != nil {
		checked = isoTime(sql.NullTime{Time: *at, Valid: true})
	}
	entry.Set("checked_at", checked)
	entry.Set("url", l.c.RouteURL(r.page("vulnerabilities"), r.params()...))
	return entry
}

var (
	markdownText  = strings.NewReplacer(`\`, `\\`, "|", `\|`, "\r", " ", "\n", " ")
	markdownLabel = strings.NewReplacer("[", `\[`, "]", `\]`)
	markdownURL   = strings.NewReplacer(" ", "%20", ")", "%29")
)

// markdownCell cannot break a Markdown table.
func markdownCell(text string) string { return markdownText.Replace(phpvalue.Trim(text)) }

func (l *fleetListing) markdown() string {
	count, title := phpvalue.NumberFormat(float64(len(l.rows)), 0)+" resources", "Security of "+l.c.Team.Name
	if len(l.rows) == 1 {
		count = "1 resource"
	}
	header := "| Resource | Project / Environment | Server | Status | Action |"
	if l.searching {
		title, header = "Resources with "+phpvalue.Trim(l.search), "| Resource | Project / Environment | Server | Match | State |"
	}
	lines := []string{"**" + markdownCell(title+" ("+count+")") + "**", "", header, "| --- | --- | --- | --- | --- |"}
	for _, i := range l.rows {
		e := l.entry(i)
		text := func(key string) string { return apiwrite.String(e.Get(key)) }
		cells := []string{"[" + markdownLabel.Replace(markdownCell(text("resource"))) + "](" + markdownURL.Replace(text("url")) + ")",
			markdownCell(strings.Trim(text("project")+" / "+text("environment"), " /")), markdownCell(text("server"))}
		if l.searching {
			match, state := text("match_id")+" ("+text("severity")+") "+text("package")+" "+text("version"), text("state")
			if i.Match.More > 0 {
				match += ", +" + strconv.Itoa(i.Match.More) + " more"
			}
			if e.Get("fixed_in") != nil {
				state += " → " + text("fixed_in")
			}
			cells = append(cells, markdownCell(match), markdownCell(state))
		} else {
			cells = append(cells, markdownCell(text("status")), markdownCell(text("action")))
		}
		lines = append(lines, "| "+strings.Join(cells, " | ")+" |")
	}
	return strings.Join(lines, "\n") + "\n"
}

// csvCell writes a cell that a spreadsheet does not run as a formula.
func csvCell(value any) string {
	text := apiwrite.String(value)
	if text != "" && strings.ContainsRune("=+-@\t\r", rune(text[0])) {
		text = "'" + text
	}
	if strings.ContainsAny(text, ",\"\n\r\t ") {
		return `"` + strings.ReplaceAll(text, `"`, `""`) + `"`
	}
	return text
}

func (l *fleetListing) csv() string {
	header := []string{"resource", "type", "project", "environment", "server", "status", "action", "images", "checked_at", "url"}
	if l.searching {
		header = []string{"resource", "type", "project", "environment", "server", "status", "match_id", "severity", "package", "version", "state", "fixed_in", "other_matches", "checked_at", "url"}
	}
	var out strings.Builder
	out.WriteString(strings.Join(header, ",") + "\n")
	for _, i := range l.rows {
		entry, cells := l.entry(i), make([]string, len(header))
		for n, field := range header {
			cells[n] = csvCell(entry.Get(field))
		}
		out.WriteString(strings.Join(cells, ",") + "\n")
	}
	return out.String()
}

var escapes = regexp.MustCompile(`(?:\\u[0-9a-f]{4})+|\\.`)

// unescaped is JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE for the output of apiwrite.Encode.
func unescaped(raw []byte) []byte {
	return escapes.ReplaceAllFunc(raw, func(escape []byte) []byte {
		if escape[1] == '/' {
			return []byte("/")
		}
		var text string
		if escape[1] != 'u' || json.Unmarshal([]byte(`"`+string(escape)+`"`), &text) != nil {
			return escape
		}
		var out strings.Builder
		for _, r := range text {
			if r < utf8.RuneSelf || r == 0x2028 || r == 0x2029 {
				fmt.Fprintf(&out, `\u%04x`, r)
			} else {
				out.WriteRune(r)
			}
		}
		return []byte(out.String())
	})
}

func (l *fleetListing) json(now time.Time) (string, error) {
	var search any
	if l.searching {
		search = phpvalue.Trim(l.search)
	}
	entries := []any{}
	for _, i := range l.rows {
		entries = append(entries, l.entry(i))
	}
	raw, err := apiwrite.Encode(apiwrite.M("team", l.c.Team.Name, "search", search, "exported_at", now.Format("2006-01-02T15:04:05-07:00"),
		"count", int64(len(l.rows)), "resources", entries))
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	err = json.Indent(&out, unescaped(raw), "", "    ")
	return out.String() + "\n", err
}
