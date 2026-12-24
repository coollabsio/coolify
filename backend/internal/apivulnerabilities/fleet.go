package apivulnerabilities

import (
	"cmp"
	"database/sql"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

// MaxDecodedScans is how many scans one search reads.
const MaxDecodedScans = 200

// StatusOrder is the order of the statuses in a list.
var StatusOrder = statusOrder

// StatusLabel is TeamVulnerabilities::statusLabel().
func StatusLabel(status string) string { return statusLabels[status] }

// FixStateLabels names the states of a match.
var FixStateLabels = map[string]string{"fixed": "Fix available upstream", "no_fix": "No fix yet", "ignored": "Ignored"}

// Fleet is TeamVulnerabilities: the resources of a team with their stored security status.
type Fleet struct {
	Items []*FleetItem
	// Capped means that the last search found more scans than it reads.
	Capped bool
	loader *loader
}

type FleetItem struct {
	Kind, Model, UUID, Name string
	// Server is the UUID of the main server, or "".
	Server string
	Status string
	Match  *FleetMatch

	resource       *resource
	security       security
	updates, total int
}

// FleetMatch is the most urgent finding of a resource that a search found.
type FleetMatch struct {
	ID, Package, Version, Severity, State string
	FixedIn                               *string
	More                                  int
}

// FleetAction is the Action column. Link means that it opens the Vulnerabilities page.
type FleetAction struct {
	Text        string
	Link, Muted bool
}

// LoadFleet reads the resources of the team that visible allows. Close the result.
func LoadFleet(r *http.Request, db *sql.DB, team int64, visible func(project, environment, uuid string) bool) (*Fleet, error) {
	l, err := Handler{DB: db}.begin(r, access.Principal{TeamID: team})
	if err != nil {
		return nil, err
	}
	f := &Fleet{loader: l}
	if err := f.load(visible); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func (f *Fleet) Close() { f.loader.tx.Rollback() }

func (f *Fleet) load(visible func(project, environment, uuid string) bool) error {
	all, err := f.loader.resources("", "")
	if err != nil {
		return err
	}
	all = slices.DeleteFunc(all, func(r *resource) bool { return !visible(r.project, r.environment, r.uuid) })
	if err := f.loader.owners(all, false); err != nil {
		return err
	}
	for _, r := range all {
		status, updates, total, err := f.loader.stored(r)
		if err != nil {
			return err
		}
		f.Items = append(f.Items, &FleetItem{Kind: r.kind, Model: r.model, UUID: r.uuid, Name: r.name, Server: r.host, Status: status.status,
			resource: r, security: status, updates: updates, total: total})
	}
	return nil
}

// Scanned reports whether the resource has a current scan.
func (i *FleetItem) Scanned() bool {
	return slices.ContainsFunc(i.resource.owners, func(o *owner) bool { return len(o.scans) > 0 })
}

// CheckedAt is the time of the status, or of the latest scan.
func (i *FleetItem) CheckedAt() *time.Time {
	if i.security.checkedAt != nil {
		return i.security.checkedAt
	}
	var latest *time.Time
	for _, o := range i.resource.owners {
		for _, s := range o.scans {
			if s.scannedAt != nil && (latest == nil || s.scannedAt.After(*latest)) {
				latest = s.scannedAt
			}
		}
	}
	return latest
}

// ImagesLine is "2 of 3 images" for a resource with several images that needs an update, or "".
func (i *FleetItem) ImagesLine() string {
	if i.Status != "update_now" && i.Status != "update_available" || i.total < 2 || i.updates < 1 {
		return ""
	}
	return strconv.Itoa(i.updates) + " of " + strconv.Itoa(i.total) + " images"
}

// Action is TeamVulnerabilities::action(), or nil.
func (i *FleetItem) Action() *FleetAction {
	text, _ := i.security.actionText().(string)
	if text == "" {
		return nil
	}
	updates := i.Status == "update_now" || i.Status == "update_available"
	return &FleetAction{Text: text, Link: updates || i.Status == "check_needed", Muted: !updates}
}

var likeText = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_", "/", "%")

// Search gives the items with a finding that has the term in its ID, an alias or its package. It sets
// their best match and keeps the order.
func (f *Fleet) Search(items []*FleetItem, term string) ([]*FleetItem, error) {
	f.Capped = false
	term = searchTerm(term)
	scans, ids := map[int64]*scan{}, []int64{}
	for _, item := range items {
		for _, o := range item.resource.owners {
			for _, s := range o.scans {
				scans[s.id], ids = s, append(ids, s.id)
			}
		}
	}
	if term == "" || len(ids) == 0 {
		return nil, nil
	}
	loaded, err := f.loadFindings(scans, ids, term)
	if err != nil {
		return nil, err
	}
	var found []*FleetItem
	for _, item := range items {
		if item.Match, err = f.match(item, loaded, term); err != nil {
			return nil, err
		}
		if item.Match != nil {
			found = append(found, item)
		}
	}
	return found, nil
}

func searchTerm(term string) string {
	term = apiwrite.Lower(phpvalue.Trim(strings.NewReplacer(`"`, "", `\`, "").Replace(term)))
	if runes := []rune(term); len(runes) > 100 {
		term = string(runes[:100])
	}
	return term
}

// Rank orders by the state, then the severity.
func (m *FleetMatch) Rank(other *FleetMatch) int {
	return cmp.Or(slices.Index(findingStates, m.State)-slices.Index(findingStates, other.State),
		slices.Index(severities, m.Severity)-slices.Index(severities, other.Severity))
}

// loadFindings fills the findings of the newest scans that have the term in their JSON.
func (f *Fleet) loadFindings(scans map[int64]*scan, ids []int64, term string) (map[int64]bool, error) {
	loaded := map[int64]bool{}
	rows, err := f.loader.tx.QueryContext(f.loader.ctx, `SELECT id,findings,candidates FROM image_scans WHERE id=ANY($1)
 AND LOWER(CAST(findings AS TEXT)) LIKE $2 ESCAPE '!' ORDER BY id DESC LIMIT $3`, ids, "%"+likeText.Replace(term)+"%", MaxDecodedScans+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(loaded) == MaxDecodedScans {
			f.Capped = true
			break
		}
		var id int64
		var findings, candidates []byte
		if err := rows.Scan(&id, &findings, &candidates); err != nil {
			return nil, err
		}
		s := scans[id]
		if s.findings, err = readFindings(findings); err != nil {
			return nil, err
		}
		if s.candidates, err = decode(candidates); err != nil {
			return nil, err
		}
		loaded[id] = true
	}
	return loaded, rows.Err()
}

func (f *Fleet) match(item *FleetItem, loaded map[int64]bool, term string) (*FleetMatch, error) {
	var matches []*FleetMatch
	for _, o := range item.resource.owners {
		if !slices.ContainsFunc(o.scans, func(s *scan) bool { return loaded[s.id] }) {
			continue
		}
		rules, err := f.loader.relevance(item.resource, o)
		if err != nil {
			return nil, err
		}
		for _, s := range o.scans {
			if !loaded[s.id] {
				continue
			}
			rows, err := f.loader.rows(s, rules)
			if err != nil {
				return nil, err
			}
			for _, r := range rows {
				if slices.ContainsFunc(append([]string{r.ID, r.Package}, r.Aliases...), func(value string) bool { return strings.Contains(apiwrite.Lower(value), term) }) {
					matches = append(matches, &FleetMatch{ID: r.ID, Package: r.Package, Version: r.Version, Severity: r.Severity, State: r.State, FixedIn: r.FixedIn})
				}
			}
		}
	}
	if len(matches) == 0 {
		return nil, nil
	}
	slices.SortStableFunc(matches, func(a, b *FleetMatch) int { return cmp.Or(a.Rank(b), phpvalue.Compare(a.ID, b.ID)) })
	matches[0].More = len(matches) - 1
	return matches[0], nil
}
