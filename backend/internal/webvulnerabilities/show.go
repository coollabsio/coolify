package webvulnerabilities

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"app/internal/apivulnerabilities"
	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose/php"
	"app/internal/imagescan"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webplace"
)

// listState is the list as the query describes it.
type listState struct {
	fixState, view string
	ignored        bool
	filter         apivulnerabilities.RowFilter
	perPage, page  int64
}

// texts are the different strings of a list of the input. allowed limits them.
func texts(value any, allowed []string) []string {
	list := []string{}
	add := func(value any) {
		if text := apiwrite.String(value); !slices.Contains(list, text) && (allowed == nil || slices.Contains(allowed, text)) {
			list = append(list, text)
		}
	}
	switch v := value.(type) {
	case []any:
		for _, item := range v {
			add(item)
		}
	case *apiwrite.Map:
		for _, key := range v.Keys() {
			add(v.Get(key))
		}
	}
	return list
}

func number(value any, fallback int64) int64 {
	if value == nil {
		return fallback
	}
	return apiwrite.Int(value)
}

func either(value any, allowed ...string) string {
	if text, _ := value.(string); slices.Contains(allowed, text) {
		return text
	}
	return allowed[0]
}

func (p *page) listState() (s listState, err error) {
	in := p.c.Form()
	if err := validated(in, apiwrite.F("fixState", "nullable", "string"), apiwrite.F("showIgnored", "nullable", "boolean"),
		apiwrite.F("severities", "nullable", "array"), apiwrite.F("severities.*", "string"), apiwrite.F("images", "nullable", "array"),
		apiwrite.F("images.*", "string", "max:2048"), apiwrite.F("view", "nullable", "string"), apiwrite.F("search", "nullable", "string", "max:255"),
		apiwrite.F("perPage", "nullable", "integer"), apiwrite.F("page", "nullable", "integer")); err != nil {
		return s, err
	}
	return listState{fixState: either(in.Get("fixState"), "fixed", "no_fix"), view: either(in.Get("view"), "package", "cve"), ignored: apiwrite.Bool(in.Get("showIgnored")),
		filter:  apivulnerabilities.RowFilter{Severities: texts(in.Get("severities"), apivulnerabilities.Severities), Images: texts(in.Get("images"), nil), Search: in.Text("search")},
		perPage: max(1, min(100, number(in.Get("perPage"), 10))), page: max(1, number(in.Get("page"), 1))}, nil
}

func (s listState) props() inertia.Props {
	return inertia.P("fixState", s.fixState, "showIgnored", s.ignored, "severities", s.filter.Severities, "images", s.filter.Images, "view", s.view,
		"search", s.filter.Search, "perPage", s.perPage, "page", s.page)
}

// paged gives one page of a list and its pagination.
func paged[T any](list []T, page, perPage int64) (items []T, current int64, pagination inertia.Props) {
	total := int64(len(list))
	last := max(1, (total+perPage-1)/perPage)
	current = max(1, min(page, last))
	first := min((current-1)*perPage, total)
	items = list[first:min(first+perPage, total)]
	from, to := int64(0), int64(0)
	if len(items) > 0 {
		from, to = first+1, first+int64(len(items))
	}
	return items, current, inertia.P("from", from, "to", to, "total", total, "currentPage", current, "lastPage", last)
}

// eventUUIDs are the resources whose scan events the page follows.
func (p *page) eventUUIDs() []string {
	uuids := []string{}
	for _, o := range p.Owners {
		uuids = append(uuids, o.UUID)
	}
	if uuid := p.Resource.UUID(); !slices.Contains(uuids, uuid) {
		uuids = append(uuids, uuid)
	}
	return uuids
}

func orNil(text string) any {
	if text == "" {
		return nil
	}
	return text
}

var checkpointOf = map[string]int{"queued": 0, "database": 1, "pull": 2, "inspect": 2, "sbom": 2, "vulnerabilities": 3}

// progress is the first scan that runs or waits. checkpoints is empty without one.
func (p *page) progress() (running bool, checkpoints []inertia.Props, err error) {
	checkpoints = []inertia.Props{}
	for _, o := range p.Owners {
		stage, running, err := imagescan.Stage(p.c, p.cache(), o)
		if err != nil {
			return false, nil, err
		}
		if !running {
			continue
		}
		for i, title := range []string{"Start scan", "Update database", "Read image", "Find vulnerabilities"} {
			status := "pending"
			if current := checkpointOf[stage]; i < current {
				status = "success"
			} else if i == current {
				status = "running"
			}
			checkpoints = append(checkpoints, inertia.P("title", title, "status", status))
		}
		return true, checkpoints, nil
	}
	return false, checkpoints, nil
}

// errorMessages are the errors of the last scans. The detail can hold the output of a command.
func (p *page) errorMessages(withDetail bool) ([]inertia.Props, error) {
	messages, seen := []inertia.Props{}, []string{}
	for _, o := range p.Owners {
		code, context, err := imagescan.LastError(p.c, p.cache(), o)
		if err != nil {
			return nil, err
		}
		if !apivulnerabilities.KnownError(code) {
			continue
		}
		message, detail := apivulnerabilities.ErrorMessage(code, context), any(nil)
		if text, isText := context.Get("detail").(string); isText && withDetail {
			detail = text
		}
		if key := message + "\n" + apiwrite.String(detail); !slices.Contains(seen, key) {
			seen, messages = append(seen, key), append(messages, inertia.P("message", message, "detail", detail))
		}
	}
	return messages, nil
}

// running is SecurityCard::runningDeployment() and the short commit that a rebuild builds again. known is false when Coolify
// does not know the commit.
func (p *page) running() (deployment *apiwrite.Record, commit string, known bool, err error) {
	deployment, err = webplace.First(p.u, "application_deployment_queue", "id DESC", "application_id=$1 AND pull_request_id=0 AND status='finished'", apiwrite.String(p.Resource.ID()))
	if err != nil || deployment == nil {
		return nil, "", false, err
	}
	commit = phpvalue.Trim(deployment.Text("commit"))
	fromGit := !apiwrite.Bool(p.Resource.Get("dockerfile")) && !apiwrite.Bool(p.Resource.Get("is_archive_source")) && p.Resource.Text("build_pack") != "dockerimage"
	known = !fromGit || commit != "" && !strings.EqualFold(commit, "HEAD")
	if commit == "" {
		return deployment, "HEAD", known, nil
	}
	short := []rune(commit)
	return deployment, string(short[:min(7, len(short))]), known, nil
}

func (p *page) viewer(canUpdate bool) (apivulnerabilities.Viewer, error) {
	v := apivulnerabilities.Viewer{CanUpdate: canUpdate, CheckQueued: func(scan int64) (bool, error) { return imagescan.CheckQueued(p.c, p.cache(), scan) },
		Registries: func(s *apivulnerabilities.PageServer) any {
			if !p.updates(s) {
				return nil
			}
			return p.c.RouteURL("server.registries", "server_uuid", s.UUID)
		}}
	if p.Type != "application" {
		return v, nil
	}
	can, err := p.Can("deploy")
	if err != nil || !can {
		return v, err
	}
	_, commit, known, err := p.running()
	if known {
		v.Commit = commit
	}
	return v, err
}

func finding(row *apivulnerabilities.FindingRow) inertia.Props {
	aliases := []inertia.Props{}
	for _, alias := range row.Aliases {
		if alias != row.ID && apivulnerabilities.IsAdvisoryID(alias) {
			aliases = append(aliases, inertia.P("id", alias, "url", apivulnerabilities.AdvisoryURL(alias)))
		}
	}
	var ignore any
	if i := row.Ignore; i != nil {
		var expires any
		if i.Expires != nil {
			expires = i.Expires.UTC().Format("Jan 2, 2006")
		}
		ignore = inertia.P("reason", i.Reason, "expires", expires)
	}
	return inertia.P("key", row.Key, "id", row.ID, "url", apivulnerabilities.AdvisoryURL(row.ID), "aliases", aliases, "likelihood", orNil(row.Likelihood()),
		"summary", row.Summary, "package", row.Package, "version", row.Version, "fixedIn", row.FixedIn, "severity", apiwrite.Lower(row.Severity), "kev", row.KEV,
		"image", row.Image, "owner", row.Owner, "base", row.Base, "neverAllowed", row.NeverAllowed, "ignore", ignore)
}

func rows(list []*apivulnerabilities.FindingRow) []inertia.Props {
	props := []inertia.Props{}
	for _, row := range list {
		props = append(props, finding(row))
	}
	return props
}

func show(p *page) (*webauth.Response, error) {
	canUpdate, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	name, serverURL := "this server", any(nil)
	if p.Server != nil {
		if name = p.Server.Name; p.updates(p.Server) {
			serverURL = p.c.Path("server.security.vulnerabilities", "server_uuid", p.Server.UUID)
		}
	}
	state, err := p.listState()
	if err != nil {
		return nil, err
	}
	props := inertia.P("offState", orNil(p.Off), "serverName", name, "serverUrl", serverURL, "canUpdate", canUpdate, "eventUuids", p.eventUUIDs(), "state", state.props())
	if p.Off != "" {
		return p.c.JSON(http.StatusOK, props)
	}

	shown, err := p.Shown(state.fixState, state.ignored, state.filter)
	if err != nil {
		return nil, err
	}
	active, ignored, byState, err := p.Counts(state.filter)
	if err != nil {
		return nil, err
	}
	running, checkpoints, err := p.progress()
	if err != nil {
		return nil, err
	}
	messages, err := p.errorMessages(canUpdate)
	if err != nil {
		return nil, err
	}
	viewer, err := p.viewer(canUpdate)
	if err != nil {
		return nil, err
	}
	card, at, err := p.Card(viewer)
	if err != nil {
		return nil, err
	}
	var cardProps, checkedAt, groupedCount any
	if card != nil {
		cardProps = card
	}
	if at != nil {
		checkedAt = inertia.P("human", phptime.Ago(*at, p.c.App.Now()), "title", at.UTC().Format("Mon, Jan 2, 2006 3:04 PM"))
	}
	grouped := !state.ignored && state.view == "package"
	var items []inertia.Props
	var pagination inertia.Props
	if grouped {
		groupedCount = len(shown)
		var groups []*apivulnerabilities.PackageGroup
		groups, state.page, pagination = paged(apivulnerabilities.GroupByPackage(shown, application.CompareNatural), state.page, state.perPage)
		items = []inertia.Props{}
		for _, g := range groups {
			items = append(items, inertia.P("key", g.Key, "package", g.Package, "version", g.Version, "fixed", g.Fixed, "image", g.Image, "owner", g.Owner, "severity", g.Severity,
				"kev", g.KEV, "neverAllowed", g.NeverAllowed, "count", len(g.Rows), "rows", rows(g.Rows)))
		}
	} else {
		var list []*apivulnerabilities.FindingRow
		list, state.page, pagination = paged(shown, state.page, state.perPage)
		items = rows(list)
	}
	images := p.Images()
	showsImage := len(images) > 1
	if !showsImage {
		images = []string{}
	}
	urls := inertia.Props{}
	for _, name := range []string{"show", "export", "scan", "ignore", "updateImage", "updateImages", "rebuild", "removeOverride"} {
		urls = urls.With(name, p.c.Path("image-scan.vulnerabilities."+name, "resource_type", p.c.Params["resource_type"], "resource_uuid", p.c.Params["resource_uuid"]))
	}
	labels := apivulnerabilities.FixStates
	return p.c.JSON(http.StatusOK, slices.Concat(props.With("state", state.props()), inertia.P(
		"hasScans", p.HasScans(), "progress", running, "checkpoints", checkpoints, "errorMessages", messages, "card", cardProps,
		"isApplication", p.Type == "application", "checkedAt", checkedAt, "truncated", p.Truncated(), "findingCount", active,
		"stateCounts", inertia.P("fixed", byState["fixed"], "no_fix", byState["no_fix"]), "fixStates", inertia.P("fixed", labels["fixed"], "no_fix", labels["no_fix"]),
		"ignoredCount", ignored, "shownCount", len(shown), "grouped", grouped, "items", items, "pagination", pagination, "groupedFindingCount", groupedCount,
		"imageOptions", images, "showsImage", showsImage, "isService", p.Type == "service", "canIgnoreForTeam", canUpdate && p.teamWide(),
		"hasFilters", state.filter.Any(), "severityOptions", apivulnerabilities.Severities, "urls", urls)))
}

// teamWide tells whether the user can write in the whole team of the resource.
func (p *page) teamWide() bool { return p.Access.Allows("write", "", "", "") }

// export copies or downloads the shown findings.
func export(p *page) (*webauth.Response, error) {
	format := p.c.Input.String("format")
	if !slices.Contains([]string{"markdown", "ids", "csv", "json"}, format) || p.Off != "" {
		return nil, webauth.NotFound
	}
	state, err := p.listState()
	if err != nil {
		return nil, err
	}
	shown, err := p.Shown(state.fixState, state.ignored, state.filter)
	if err != nil {
		return nil, err
	}
	list, name, now := apivulnerabilities.Exported(shown), p.Resource.Text("name"), p.c.App.Now().UTC()
	kind, content := "text/csv; charset=UTF-8", ""
	switch format {
	case "ids":
		return p.c.JSON(http.StatusOK, inertia.P("text", apivulnerabilities.ExportIDs(list)))
	case "markdown":
		scope := apivulnerabilities.FixStates[state.fixState]
		if state.ignored {
			scope = "ignored"
		}
		return p.c.JSON(http.StatusOK, inertia.P("text", apivulnerabilities.ExportMarkdown("Vulnerabilities of "+name, ", "+scope, list, len(p.Images()) > 1, state.ignored)))
	case "csv":
		content = apivulnerabilities.ExportCSV(list)
	default:
		kind = "application/json"
		if content, err = apivulnerabilities.ExportJSON(p.c.Params["resource_type"], name, p.Resource.UUID(), now, list); err != nil {
			return nil, err
		}
	}
	file := php.Slug(name)
	if !apiwrite.Bool(file) {
		file = "resource"
	}
	file += "-vulnerabilities-" + now.Format(time.DateOnly) + "." + format
	return webauth.Download(kind, "attachment; filename="+file, -1, func(w io.Writer) error {
		_, err := io.WriteString(w, content)
		return err
	}), nil
}

type softwarePackage struct {
	scan, name, version, kind, purl, image string
	index                                  int
	licenses                               []string
}

// packages is ResourcePackages::for().
func packages(p *page) (*webauth.Response, error) {
	in := p.c.Form()
	if err := validated(in, apiwrite.F("search", "nullable", "string", "max:255"), apiwrite.F("types", "nullable", "array"), apiwrite.F("types.*", "string", "max:255"),
		apiwrite.F("images", "nullable", "array"), apiwrite.F("images.*", "string", "max:2048"), apiwrite.F("perPage", "nullable", "integer"),
		apiwrite.F("page", "nullable", "integer")); err != nil {
		return nil, err
	}
	scans, err := p.Packages()
	if err != nil {
		return nil, err
	}
	var all []softwarePackage
	truncated := false
	kinds, images := []string{}, []string{}
	downloads := []inertia.Props{}
	for _, s := range scans {
		truncated = truncated || s.Truncated
		if !slices.Contains(images, s.Image) {
			images = append(images, s.Image)
		}
		download := func(format string) string {
			return p.c.Path("project."+p.Type+".vulnerabilities.sbom", p.Parameters("scan_uuid", s.Scan, "format", format)...)
		}
		downloads = append(downloads, inertia.P("image", s.Image, "cyclonedx", download("cyclonedx"), "spdx", download("spdx")))
		for i, row := range s.List {
			field := func(string) any { return nil }
			switch row := row.(type) {
			case *apiwrite.Map:
				field = row.Get
			case []any:
			default:
				continue
			}
			one := softwarePackage{scan: s.Scan, index: i, name: apiwrite.String(field("name")), version: apiwrite.String(field("version")), kind: apiwrite.String(field("type")),
				purl: apiwrite.String(field("purl")), image: s.Image, licenses: []string{}}
			switch licenses := field("licenses").(type) {
			case nil:
			case []any:
				for _, license := range licenses {
					one.licenses = append(one.licenses, apiwrite.String(license))
				}
			default:
				one.licenses = append(one.licenses, apiwrite.String(licenses))
			}
			all = append(all, one)
			if apiwrite.Bool(one.kind) && !slices.Contains(kinds, one.kind) {
				kinds = append(kinds, one.kind)
			}
		}
	}
	slices.SortStableFunc(kinds, func(a, b string) int { return phpvalue.Compare(a, b) })
	wanted, only := texts(in.Get("types"), nil), []string{}
	if in.Get("images") != nil {
		only = texts(in.Get("images"), images)
	}
	search := strings.ToLower(phpvalue.Trim(in.Text("search")))
	filtered := []softwarePackage{}
	for _, one := range all {
		if (len(wanted) == 0 || slices.Contains(wanted, one.kind)) && (len(only) == 0 || slices.Contains(only, one.image)) &&
			strings.Contains(strings.ToLower(one.name+" "+one.version+" "+one.purl), search) {
			filtered = append(filtered, one)
		}
	}
	slices.SortStableFunc(filtered, func(a, b softwarePackage) int {
		if order := phpvalue.Compare(a.name, b.name); order != 0 {
			return order
		}
		return phpvalue.Compare(a.version, b.version)
	})
	list, _, pagination := paged(filtered, number(in.Get("page"), 1), max(1, min(100, number(in.Get("perPage"), 10))))
	items := []inertia.Props{}
	for _, one := range list {
		items = append(items, inertia.P("key", one.scan+"-"+apiwrite.String(int64(one.index)), "name", one.name, "version", one.version, "type", one.kind,
			"licenses", one.licenses, "purl", one.purl, "image", one.image))
	}
	options := images
	if len(images) < 2 {
		options = []string{}
	}
	return p.c.JSON(http.StatusOK, inertia.P("hasScans", len(scans) > 0, "eventUuids", p.eventUUIDs(), "total", len(all), "items", items, "pagination", pagination,
		"images", only, "typeOptions", kinds, "imageOptions", options, "showsImage", len(images) > 1, "truncated", truncated, "downloads", downloads))
}
