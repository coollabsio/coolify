// Package vulnerabilities reads the image scan results of the resources of a team.
package vulnerabilities

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/apipage"
	"app/internal/apiwrite"
	"app/internal/cryptreader"
	"app/internal/phpvalue"
)

type Handler struct{ DB *sql.DB }

var (
	statusOrder   = []string{"update_now", "update_available", "no_fix", "check_needed", "ok", "not_checked"}
	FindingStates = []string{"fixed", "no_fix", "ignored"}
	severities    = []string{"critical", "high", "medium", "low", "unknown"}
)

const maxPerPage = 200

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func serverError(w http.ResponseWriter) {
	reply(w, 500, map[string]string{"message": "Server Error"})
}

func invalid(errs any) map[string]any {
	return map[string]any{"message": "Validation failed.", "errors": errs}
}

func query(r *http.Request) (apiwrite.Input, error) {
	return (&apiwrite.Call{R: &http.Request{URL: r.URL}}).All()
}

// listParameter reads a comma-separated filter. Its second result is the 422 body.
func listParameter(in apiwrite.Input, name string, allowed []string) ([]string, any) {
	failure := func(text string) any { return invalid(map[string][]string{name: {text}}) }
	raw := in.Get(name)
	if raw == nil {
		return nil, nil
	}
	text, ok := raw.(string)
	if !ok {
		return nil, failure("The " + name + " must be a comma-separated string.")
	}
	var values []string
	for value := range strings.SplitSeq(apiwrite.Lower(text), ",") {
		if value = phpvalue.Trim(value); !apiwrite.Bool(value) {
			continue
		}
		if !slices.Contains(allowed, value) {
			return nil, failure("Allowed values: " + strings.Join(allowed, ", ") + ".")
		}
		values = append(values, value)
	}
	return values, nil
}

func matches(filter []string, value string) bool {
	return len(filter) == 0 || slices.Contains(filter, value)
}

func Paginate[T any](items []T, offset, limit int64) []T {
	start := min(offset, int64(len(items)))
	return items[start:min(start+limit, int64(len(items)))]
}

// List gives the security status of every resource of the team.
func (h Handler) List(w http.ResponseWriter, r *http.Request, p access.Principal) {
	limit, offset, failure := apipage.Pagination(r.URL.RawQuery)
	if failure != nil {
		reply(w, 422, failure)
		return
	}
	in, err := query(r)
	if err != nil {
		serverError(w)
		return
	}
	statuses, body := listParameter(in, "status", statusOrder)
	if body != nil {
		reply(w, 422, body)
		return
	}
	l, err := h.begin(r, p)
	if err != nil {
		serverError(w)
		return
	}
	defer l.tx.Rollback()
	rows, err := l.list(p, statuses)
	if err != nil {
		serverError(w)
		return
	}
	if limit > 0 {
		w.Header().Set("X-Total-Count", strconv.Itoa(len(rows)))
		rows = Paginate(rows, offset, limit)
	}
	reply(w, 200, rows)
}

func (h Handler) begin(r *http.Request, p access.Principal) (*loader, error) {
	enc, err := cryptreader.New()
	if err != nil {
		return nil, err
	}
	tx, err := h.DB.BeginTx(r.Context(), &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	return &loader{ctx: r.Context(), tx: tx, crypt: enc, team: p.TeamID, now: time.Now()}, err
}

func (l *loader) list(p access.Principal, statuses []string) ([]map[string]any, error) {
	all, err := l.resources("", "")
	if err != nil {
		return nil, err
	}
	all = slices.DeleteFunc(all, func(r *resource) bool { return !p.CanReadResource(r.project, r.environment, r.uuid) })
	if err := l.owners(all, false); err != nil {
		return nil, err
	}
	type row struct {
		rank int
		name string
		body map[string]any
	}
	var rows []row
	for _, r := range all {
		status, updates, total, err := l.stored(r)
		if err != nil {
			return nil, err
		}
		if !matches(statuses, status.status) {
			continue
		}
		var server any
		if r.host != "" {
			server = r.host
		}
		rows = append(rows, row{slices.Index(statusOrder, status.status), r.name, map[string]any{
			"uuid": r.uuid, "name": r.name, "type": r.kind, "project_uuid": r.project, "environment_uuid": r.environment, "server_uuid": server,
			"images": map[string]int{"update": updates, "total": total}, "security": status.response(),
		}})
	}
	slices.SortStableFunc(rows, func(a, b row) int { return cmp.Or(a.rank-b.rank, phpvalue.Compare(a.name, b.name)) })
	bodies := make([]map[string]any, len(rows))
	for i, row := range rows {
		bodies[i] = row.body
	}
	return bodies, nil
}

// stored combines the status that PHP saved with each scan, and counts the images.
func (l *loader) stored(r *resource) (status security, updates, total int, err error) {
	if off := r.off(); off != "" {
		return notChecked(off), 0, 0, nil
	}
	var images []image
	for _, o := range r.owners {
		if r.kind == "service" && !o.isTarget() {
			continue
		}
		var i image
		for _, s := range o.scans {
			i.parts = append(i.parts, s.storedSecurity())
			if stored := getPath(s.summary, "security", "status"); stored == "update_now" || stored == "update_available" {
				updates++
			}
		}
		total += max(1, len(o.scans))
		if i.unchecked, err = l.uncheckedImages(o); err != nil {
			return
		}
		images = append(images, i)
	}
	status = combine(images, r.kind == "service", l.now)
	if status.reason == "images_unchecked" {
		total = max(total, status.total)
	}
	return
}

func (h Handler) Application(w http.ResponseWriter, r *http.Request, p access.Principal) {
	h.show(w, r, p, "application")
}

func (h Handler) Service(w http.ResponseWriter, r *http.Request, p access.Principal) {
	h.show(w, r, p, "service")
}

func (h Handler) Database(w http.ResponseWriter, r *http.Request, p access.Principal) {
	h.show(w, r, p, "database")
}

type Filters struct {
	States, Severities []string
	Image, Search      string
	Offset, Limit      int64
}

func readFilters(in apiwrite.Input) (f Filters, failure any) {
	errs := in.Validate(apiwrite.APIMessages(nil),
		apiwrite.F("state", "nullable|string"),
		apiwrite.F("severity", "nullable|string"),
		apiwrite.F("image", "nullable|string|max:1000"),
		apiwrite.F("search", "nullable|string|max:200"),
		apiwrite.F("page", "nullable", "integer", "min:1", "max:"+strconv.Itoa(1<<63/maxPerPage+1)),
		apiwrite.F("per_page", "nullable", "integer", "min:1", "max:"+strconv.Itoa(maxPerPage)),
	)
	if errs.Any() {
		return f, invalid(errs)
	}
	if f.States, failure = listParameter(in, "state", FindingStates); failure != nil {
		return f, failure
	}
	if f.Severities, failure = listParameter(in, "severity", severities); failure != nil {
		return f, failure
	}
	f.Image, f.Search, f.Limit = phpvalue.Trim(in.Text("image")), strings.ToLower(phpvalue.Trim(in.Text("search"))), 50
	if in.Get("per_page") != nil {
		f.Limit = apiwrite.Int(in.Get("per_page"))
	}
	if in.Get("page") != nil {
		f.Offset = (apiwrite.Int(in.Get("page")) - 1) * f.Limit
	}
	return f, nil
}

func (h Handler) show(w http.ResponseWriter, r *http.Request, p access.Principal, kind string) {
	in, err := query(r)
	if err != nil {
		serverError(w)
		return
	}
	filter, failure := readFilters(in)
	if failure != nil {
		reply(w, 422, failure)
		return
	}
	l, err := h.begin(r, p)
	if err != nil {
		serverError(w)
		return
	}
	defer l.tx.Rollback()
	found, err := l.resources(kind, r.PathValue("uuid"))
	if err != nil {
		serverError(w)
		return
	}
	if len(found) == 0 || !p.CanReadResource(found[0].project, found[0].environment, found[0].uuid) {
		reply(w, 404, map[string]string{"message": strings.ToUpper(kind[:1]) + kind[1:] + " not found."})
		return
	}
	body, count, err := l.show(found[0], filter)
	if err != nil {
		serverError(w)
		return
	}
	w.Header().Set("X-Total-Count", strconv.Itoa(count))
	reply(w, 200, body)
}

func (l *loader) show(r *resource, filter Filters) (map[string]any, int, error) {
	if err := l.owners([]*resource{r}, true); err != nil {
		return nil, 0, err
	}
	var images []image
	scans, findings := []map[string]any{}, []row{}
	for _, o := range r.owners {
		rules, err := l.relevance(r, o)
		if err != nil {
			return nil, 0, err
		}
		var i image
		for _, s := range o.scans {
			status, err := l.scanSecurity(s, rules)
			if err != nil {
				return nil, 0, err
			}
			i.parts = append(i.parts, &status.part)
			scans = append(scans, map[string]any{
				"scan_uuid": s.uuid, "owner_uuid": o.uuid, "image_ref": s.imageRef, "scan_status": "completed", "error_code": s.errorCode,
				"scanned_at": isoTime(s.scannedAt), "truncated": s.truncated(), "security_status": status.status,
			})
			rows, err := l.rows(s, rules)
			if err != nil {
				return nil, 0, err
			}
			findings = append(findings, rows...)
		}
		if i.unchecked, err = l.uncheckedImages(o); err != nil {
			return nil, 0, err
		}
		if r.kind != "service" || o.isTarget() {
			images = append(images, i)
		}
	}
	slices.SortStableFunc(findings, func(a, b row) int {
		if a.KEV != b.KEV {
			if a.KEV {
				return -1
			}
			return 1
		}
		return cmp.Or(slices.Index(severities, a.Severity)-slices.Index(severities, b.Severity), cmp.Compare(b.risk(), a.risk()))
	})
	findings = slices.DeleteFunc(findings, func(f row) bool { return !filter.keeps(f) })
	var status, off any
	if len(scans) > 0 {
		status = combine(images, r.kind == "service", l.now).response()
	}
	if reason := r.off(); reason != "" {
		off = reason
	}
	return map[string]any{
		"uuid": r.uuid, "type": r.kind, "off_reason": off, "security": status, "images": scans, "findings": Paginate(findings, filter.Offset, filter.Limit),
	}, len(findings), nil
}

type row struct {
	ID          string         `json:"id"`
	DisplayID   string         `json:"display_id"`
	Aliases     []string       `json:"aliases"`
	Title       string         `json:"title"`
	Severity    string         `json:"severity"`
	Package     string         `json:"package"`
	Version     string         `json:"version"`
	PackageType string         `json:"package_type"`
	FixedIn     *string        `json:"fixed_in"`
	State       string         `json:"state"`
	Ignore      map[string]any `json:"ignore"`
	KEV         bool           `json:"kev"`
	EPSS        *float64       `json:"epss"`
	Risk        *float64       `json:"risk"`
	CVSS        *float64       `json:"cvss_score"`
	AdvisoryURL *string        `json:"advisory_url"`
	ImageRef    string         `json:"image_ref"`
	OwnerUUID   string         `json:"owner_uuid"`
}

func (r row) risk() float64 {
	if r.Risk == nil {
		return 0
	}
	return *r.Risk
}

func (l *loader) rows(s *scan, rules relevance) ([]row, error) {
	actions, err := l.scanActions(s, rules)
	if err != nil {
		return nil, err
	}
	rows := make([]row, len(s.findings))
	for i, f := range s.findings {
		severity := apiwrite.Lower(f.severity)
		if !slices.Contains(severities, severity) {
			severity = "unknown"
		}
		rows[i] = row{
			ID: f.id, DisplayID: f.displayID, Aliases: append([]string{}, f.aliases...), Title: f.title, Severity: severity,
			Package: f.pkg, Version: f.version, PackageType: f.kind, FixedIn: f.fixedIn, State: actions.state(f),
			KEV: f.kev, EPSS: f.epss, Risk: f.risk, CVSS: f.cvss, AdvisoryURL: advisoryURL(f.displayID), ImageRef: s.imageRef, OwnerUUID: s.owner.uuid,
		}
		if ignore := rules.ignored(f); ignore != nil {
			rows[i].State = "ignored"
			rows[i].Ignore = map[string]any{"reason": ignore.reason, "expires_at": isoTime(ignore.expires), "team_wide": ignore.teamWide}
		}
	}
	return rows, nil
}

func (f Filters) keeps(r row) bool {
	text := strings.Join(slices.Concat([]string{r.ID}, r.Aliases, []string{r.Package, r.Version}), " ")
	return matches(f.States, r.State) && matches(f.Severities, r.Severity) && (f.Image == "" || r.ImageRef == f.Image) &&
		strings.Contains(strings.ToLower(text), f.Search)
}
