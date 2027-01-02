package serverops

import (
	"database/sql"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/handlers/web/servers"
	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/imagescan"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/serverupdates"
	"app/internal/vulnerabilities"
	"app/internal/webaction"
	"app/internal/webauth"
)

type finding = vulnerabilities.HostFinding

// hostScan is the last scan of the packages of a server. found is false for a server without a scan.
type hostScan struct {
	found                 bool
	code                  sql.NullString
	context, eol, summary any
	findings              []finding
	truncated             bool
	at                    sql.NullTime
}

func loadHostScan(c *webauth.Context, s *servers.Server) (*hostScan, error) {
	var h hostScan
	var context, eol, summary, findings []byte
	var truncated sql.NullBool
	err := c.App.DB.QueryRowContext(c, `SELECT error_code,error_context,eol,summary,findings,findings_truncated,scanned_at FROM server_host_scans
 WHERE server_id=$1 ORDER BY id LIMIT 1`, s.ID).Scan(&h.code, &context, &eol, &summary, &findings, &truncated, &h.at)
	if errors.Is(err, sql.ErrNoRows) {
		return &h, nil
	}
	if err != nil {
		return nil, err
	}
	h.found, h.truncated = true, truncated.Bool
	for raw, into := range map[*[]byte]*any{&context: &h.context, &eol: &h.eol, &summary: &h.summary} {
		if *raw == nil {
			continue
		}
		if *into, err = apiwrite.Decode(*raw); err != nil {
			return nil, err
		}
	}
	h.findings, err = vulnerabilities.HostFindings(findings)
	return &h, err
}

// has tells whether a finding is in the package.
func (h *hostScan) has(name string) bool {
	return slices.ContainsFunc(h.findings, func(f finding) bool { return f.Package == name })
}

// message is ImageScanErrorCode::message(), or nil after a scan without an error.
func (h *hostScan) message(server string) any {
	if !h.code.Valid {
		return nil
	}
	context := apiwrite.M("server", server)
	if stored, ok := h.context.(*apiwrite.Map); ok {
		context.Set("n", stored.Get("n"))
		context.Set("step", stored.Get("step"))
	}
	return vulnerabilities.ErrorMessage(h.code.String, context)
}

// hostList is HostFindings: the findings of a server with the search, the sorting and the kernels of the list.
type hostList struct {
	sortBy, search string
	otherKernels   bool

	scan    *hostScan
	result  *apiwrite.Map // The last check for updates.
	running string        // The kernel that ran during the scan, or "".
	kernels serverupdates.Kernels
	// active are the findings of the running kernel and the other packages, others the ones of other installed kernels.
	active, others []finding
	// shown are the findings of all pages of the list.
	shown []finding
}

var severityRank = map[string]int{"low": 1, "medium": 2, "high": 3, "critical": 4}

func fixed(f finding) string {
	if f.FixedIn == nil {
		return ""
	}
	return *f.FixedIn
}

var sortHost = map[string]func(a, b finding) int{
	"vulnerability": func(a, b finding) int { return phpvalue.CompareNatural(a.DisplayID, b.DisplayID) },
	"package":       func(a, b finding) int { return phpvalue.CompareNatural(a.Package, b.Package) },
	"fixed":         func(a, b finding) int { return phpvalue.CompareVersions(fixed(a), fixed(b)) },
	"severity":      func(a, b finding) int { return severityRank[a.Severity] - severityRank[b.Severity] },
}

func hostListOf(c *webauth.Context, s *servers.Server) (*hostList, error) {
	l := &hostList{sortBy: trimmedQuery(c, "sortBy"), search: trimmedQuery(c, "search"), otherKernels: c.Form().Boolean("showOtherKernels", false)}
	column, direction, _ := strings.Cut(l.sortBy, "_")
	compare := sortHost[column]
	if compare == nil || direction != "asc" && direction != "desc" {
		l.sortBy, compare = "", nil
	}
	var err error
	if l.scan, err = loadHostScan(c, s); err != nil {
		return nil, err
	}
	l.result = jsonColumn(s, "patch_check_result")
	if summary, ok := l.scan.summary.(*apiwrite.Map); ok {
		l.running = apiwrite.String(summary.Get("running_kernel"))
	}
	l.kernels = serverupdates.KernelsOf(l.result, l.running)
	l.running = l.kernels.Running
	for _, f := range l.scan.findings {
		if serverupdates.IsOtherKernelPackage(f.Package, f.Version, l.running) {
			l.others = append(l.others, f)
		} else {
			l.active = append(l.active, f)
		}
	}
	listed := l.listed()
	if compare != nil {
		slices.SortStableFunc(listed, func(a, b finding) int {
			switch {
			case column == "fixed" && (a.FixedIn == nil) != (b.FixedIn == nil):
				// A finding without a fix is last in both directions.
				if a.FixedIn == nil {
					return 1
				}
				return -1
			case direction == "asc":
				return compare(a, b)
			}
			return compare(b, a)
		})
	}
	search := strings.ToLower(phpvalue.Trim(l.search))
	for _, f := range listed {
		text := strings.Join(append(append([]string{f.DisplayID, f.ID}, f.Aliases...), f.Package, f.Title), " ")
		if search == "" || strings.Contains(strings.ToLower(text), search) {
			l.shown = append(l.shown, f)
		}
	}
	return l, nil
}

// listed are the findings before the search.
func (l *hostList) listed() []finding {
	list := slices.Clone(l.active)
	if l.otherKernels {
		list = append(list, l.others...)
	}
	return list
}

// whole is $request->integer().
func whole(value any, fallback int64) int64 {
	if value == nil {
		return fallback
	}
	return apiwrite.Int(value)
}

// hostState is ServerImageScanningController::hostState(). started tells that the request started a scan.
func hostState(c *webauth.Context, s *servers.Server, started bool) (inertia.Props, error) {
	l, err := hostListOf(c, s)
	if err != nil {
		return nil, err
	}
	env, err := webaction.Environment(c)
	if err != nil {
		return nil, err
	}
	_, rebooting, err := env.Cache.Get(c, "server-rebooting:"+s.UUID)
	if err != nil {
		return nil, err
	}
	_, running, err := env.Cache.Get(c, imagescan.HostScanKey(s.ID))
	if err != nil {
		return nil, err
	}
	in := c.Form()
	perPage := whole(in.Get("perPage"), 10)
	if perPage == 0 {
		perPage = 10
	}
	perPage = max(1, min(100, perPage))
	total := int64(len(l.shown))
	lastPage := max(1, (total+perPage-1)/perPage)
	page := max(1, min(whole(in.Get("page"), 1), lastPage))
	first := min((page-1)*perPage, total)
	items := l.shown[first:min(first+perPage, total)]
	from, to := int64(0), int64(0)
	if len(items) > 0 {
		from, to = first+1, first+int64(len(items))
	}

	scan := l.scan
	var summary, detail, scannedAt, eol any
	otherKernels := int64(len(l.others))
	if values, ok := scan.summary.(*apiwrite.Map); ok {
		summary = values
		otherKernels = max(otherKernels, apiwrite.Int(values.Get("other_kernels")))
	} else if _, isList := scan.summary.([]any); isList {
		summary = scan.summary
	}
	if context, ok := scan.context.(*apiwrite.Map); ok && s.Admin(c) {
		detail = context.Get("detail")
	}
	if scan.at.Valid {
		scannedAt = inertia.P("human", phptime.Ago(scan.at.Time, c.App.Now()), "title", scan.at.Time.UTC().Format(time.DateTime))
	}
	if values, ok := scan.eol.(*apiwrite.Map); ok && values.Len() > 0 {
		eol = inertia.P("name", apiwrite.String(values.Get("name")), "version", apiwrite.String(values.Get("version")))
	}
	fixedAfterReboot := 0
	for _, f := range l.active {
		if l.kernels.Status(f.Package, f.Version, f.FixedIn) == "fixed_after_reboot" {
			fixedAfterReboot++
		}
	}
	rows := []inertia.Props{}
	for _, f := range items {
		rows = append(rows, l.row(f))
	}
	return inertia.P(
		"state", inertia.P("search", l.search, "sortBy", l.sortBy, "showOtherKernels", l.otherKernels, "page", page, "perPage", perPage),
		"canUpdate", s.Admin(c), "hostScanRunning", started || running, "hostScanAvailable", canScan(s), "hasHostScan", scan.found, "summary", summary,
		"scanError", scan.message(s.Name), "scanErrorDetail", detail, "scannedAt", scannedAt, "findingsTruncated", scan.truncated,
		"hasResult", l.result.Len() > 0, "rebooting", rebooting, "rebootRequired", l.result.Get("reboot_required") == true, "fixedAfterRebootCount", fixedAfterReboot,
		"runningKernel", phpvalue.OrNil(l.running), "bootKernel", l.kernels.Boot.Get("release"), "otherKernelCount", otherKernels, "hasOldKernels", l.kernels.HasOlder(),
		"removeUnusedSupported", serverupdates.CleanupCommands(l.result.Get("package_manager")) != nil, "eol", eol,
		"hostFindingsCount", len(l.listed()), "shownCount", total,
		"pagination", inertia.P("from", from, "to", to, "total", total, "currentPage", page, "lastPage", lastPage), "items", rows), nil
}

// row is ServerImageScanningController::hostRow().
func (l *hostList) row(f finding) inertia.Props {
	updates := serverupdates.FixingUpdates(f.Package, l.result)
	own := len(updates) == 1 && updates[0].Get("package") == any(f.Package)
	other := serverupdates.IsOtherKernelPackage(f.Package, f.Version, l.running)
	status := l.kernels.Status(f.Package, f.Version, f.FixedIn)
	if other {
		updates = nil
	}
	fixing, labels := []inertia.Props{}, []string{}
	for _, update := range updates {
		fixing = append(fixing, inertia.P("package", apiwrite.String(update.Get("package")), "newVersion", apiwrite.String(update.Get("new_version"))))
		if label := serverupdates.RiskLabels[apiwrite.String(update.Get("risk"))]; label != "" && !slices.Contains(labels, label) {
			labels = append(labels, label)
		}
	}
	summary := f.Summary
	if !apiwrite.Bool(summary) {
		summary = f.Title
	}
	var score any
	if f.CVSS != nil {
		score = strconv.FormatFloat(phpvalue.Round(*f.CVSS, 1), 'f', 1, 64)
	}
	aliases := []string{}
	for _, alias := range f.Aliases {
		if alias != f.DisplayID {
			aliases = append(aliases, alias)
		}
	}
	return inertia.P("key", f.ID+"-"+f.Package+"-"+f.ArtifactID, "displayId", f.DisplayID, "signal", phpvalue.OrNil(f.Signal), "title", f.Title, "summary", summary,
		"package", f.Package, "version", f.Version, "fixedIn", f.FixedIn, "kernelStatus", phpvalue.OrNil(status), "isOtherKernel", other,
		"isOldKernel", other && status != "runs_after_reboot", "fixingUpdates", fixing, "isOwnUpdate", own, "updateRiskLabels", labels, "severity", f.Severity,
		"cvssScore", score, "kev", f.KEV, "likelihood", phpvalue.OrNil(f.Likelihood()), "aliases", aliases, "advisoryUrl", vulnerabilities.AdvisoryURL(f.DisplayID))
}

func ImageScanningHost(c *webauth.Context) (*webauth.Response, error) {
	s, err := scanServer(c)
	if err != nil {
		return nil, err
	}
	state, err := hostState(c, s, false)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, state)
}

// ImageScanningHostExport copies or downloads the shown findings.
func ImageScanningHostExport(c *webauth.Context) (*webauth.Response, error) {
	format := trimmedQuery(c, "format")
	if !slices.Contains([]string{"markdown", "ids", "csv", "json"}, format) {
		return nil, webauth.NotFound
	}
	s, err := scanServer(c)
	if err != nil {
		return nil, err
	}
	l, err := hostListOf(c, s)
	if err != nil {
		return nil, err
	}
	rows := exported(l.shown)
	kind, content := "text/csv; charset=UTF-8", ""
	switch format {
	case "ids":
		return c.JSON(http.StatusOK, inertia.P("text", vulnerabilities.ExportIDs(rows)))
	case "markdown":
		return c.JSON(http.StatusOK, inertia.P("text", vulnerabilities.ExportMarkdown("Vulnerabilities of the server "+s.Name, "", rows, false, false)))
	case "csv":
		content = vulnerabilities.ExportCSV(rows)
	default:
		kind = "application/json"
		if content, err = vulnerabilities.ExportJSON("server", s.Name, s.UUID, c.App.Now(), rows); err != nil {
			return nil, err
		}
	}
	name := php.Slug(s.Name)
	if !apiwrite.Bool(name) {
		name = "server"
	}
	name += "-host-vulnerabilities-" + c.App.Now().UTC().Format(time.DateOnly) + "." + format
	return webauth.Download(kind, "attachment; filename="+name, -1, func(w io.Writer) error {
		_, err := io.WriteString(w, content)
		return err
	}), nil
}

func exported(list []finding) (rows []vulnerabilities.ExportRow) {
	for _, f := range list {
		row := vulnerabilities.ExportRow{HostFinding: f, ShownID: f.DisplayID, State: "no_fix"}
		if row.ShownID == "" {
			row.ShownID = f.ID
		}
		if phpvalue.Filled(fixed(f)) {
			row.State = "fixed"
		}
		rows = append(rows, row)
	}
	return rows
}

// trimmedQuery is $request->query() of a GET request after TrimStrings.
func trimmedQuery(c *webauth.Context, name string) string {
	text, _ := c.Input[name].(string)
	return text
}
