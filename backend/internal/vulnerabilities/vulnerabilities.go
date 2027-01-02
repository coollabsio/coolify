// Package vulnerabilities reads the image scan results of the resources of a team.
package vulnerabilities

import (
	"cmp"
	"database/sql"
	"net/http"
	"slices"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/cryptreader"
	"app/internal/phpvalue"
	"app/internal/sqltext"
)

var (
	statusOrder   = []string{"update_now", "update_available", "no_fix", "check_needed", "ok", "not_checked"}
	FindingStates = []string{"fixed", "no_fix", "ignored"}
	severities    = []string{"critical", "high", "medium", "low", "unknown"}
)

func matches(filter []string, value string) bool {
	return len(filter) == 0 || slices.Contains(filter, value)
}

// Paginate gives the items of one page.
func Paginate[T any](items []T, offset, limit int64) []T {
	start := min(offset, int64(len(items)))
	return items[start:min(start+limit, int64(len(items)))]
}

// List gives the security status of every resource of the team that the principal can read.
func List(r *http.Request, db *sqltext.DB, p access.Principal, statuses []string) ([]map[string]any, error) {
	l, err := begin(r, db, p.TeamID)
	if err != nil {
		return nil, err
	}
	defer l.tx.Rollback()
	return l.list(p, statuses)
}

// Show gives the scans and findings of a resource, and the number of findings before pagination.
// The body is nil for a resource that does not exist or that the principal cannot read.
func Show(r *http.Request, db *sqltext.DB, p access.Principal, kind, uuid string, filter Filters) (map[string]any, int, error) {
	l, err := begin(r, db, p.TeamID)
	if err != nil {
		return nil, 0, err
	}
	defer l.tx.Rollback()
	found, err := l.resources(kind, uuid)
	if err != nil || len(found) == 0 || !p.CanReadResource(found[0].project, found[0].environment, found[0].uuid) {
		return nil, 0, err
	}
	return l.show(found[0], filter)
}

func begin(r *http.Request, db *sqltext.DB, team int64) (*loader, error) {
	enc, err := cryptreader.New()
	if err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(r.Context(), &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	return &loader{ctx: r.Context(), tx: tx, crypt: enc, team: team, now: time.Now()}, err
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

// Filters select the findings of Show.
type Filters struct {
	States, Severities []string
	Image, Search      string
	Offset, Limit      int64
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
		severity := phpvalue.ASCIILower(f.severity)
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
