package vulnerabilities

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

const (
	defaultStaleDays   = 2
	databaseMaxAgeDays = 5
	iso8601            = "2006-01-02T15:04:05-07:00"
)

// The order decides which reason is shown.
var checkReasons = []string{"images_unchecked", "truncated", "stale", "db_outdated", "image_changed", "versions_unchecked"}

// counts are the relevant findings of the images of a resource.
type counts struct {
	signalFixed, signalUnfixed, kevFixed, kevUnfixed     int64
	criticalFixed, highFixed, mediumFixed, relevantFixed int64
	builderUnfixed                                       int64
}

func (c *counts) add(other counts) {
	c.signalFixed += other.signalFixed
	c.signalUnfixed += other.signalUnfixed
	c.kevFixed += other.kevFixed
	c.kevUnfixed += other.kevUnfixed
	c.criticalFixed += other.criticalFixed
	c.highFixed += other.highFixed
	c.mediumFixed += other.mediumFixed
	c.relevantFixed += other.relevantFixed
	c.builderUnfixed += other.builderUnfixed
}

// entry is an action with the findings that it fixes.
type entry struct {
	action
	owner, ownerType               string
	signal, critical, high, medium int64
	exploited, relevant, leavesEOL int64 // Not in a stored status.
	why                            []reason
}

type endOfLife struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Fixed   bool   `json:"fixed"`
}

// part has the facts of one image, or the combined facts of a resource.
type part struct {
	entries   []entry
	unfixed   []reason // The findings with an exploit signal that nothing fixes. A stored status has the first ones.
	counts    counts
	reasons   []string
	eol       *endOfLife
	checkedAt *time.Time
	staleDays int
}

// security is ResourceSecurity, with the fields that the API uses.
type security struct {
	part
	status, reason, actionStatus                string // actionStatus is the status without the check reasons.
	checked, total                              int
	problems, exploited, critical, high, medium int64
	anyExploited, builderImage                  bool
	now                                         time.Time
}

func notChecked(reason string) security { return security{status: "not_checked", reason: reason} }

func (l *loader) scanSecurity(s *scan, rules relevance) (security, error) {
	result, err := l.scanActions(s, rules)
	if err != nil {
		return security{}, err
	}
	p := part{checkedAt: s.scannedAt, staleDays: max(defaultStaleDays, s.rescanDays+1)}
	for _, action := range result.actions {
		p.entries = append(p.entries, entry{action: action, owner: s.owner.displayName(), ownerType: s.owner.model})
	}
	seen := map[string]bool{}
	for _, f := range s.findings {
		key := strings.ToLower(f.id)
		if seen[key] || !rules.relevant(f) {
			continue
		}
		seen[key] = true
		signal := f.signal()
		index, fixed := result.byFinding[f.id]
		if !fixed {
			if signal != "" {
				p.unfixed = append(p.unfixed, f.reason())
				p.counts.signalUnfixed++
			}
			if signal == "exploited" {
				p.counts.kevUnfixed++
			}
			if signal != "" && s.imageKind() == "builder" && f.isOSPackage() && f.fixState == "fixed" && phpvalue.OrEmpty(f.fixedIn) != "" {
				p.counts.builderUnfixed++
			}
			continue
		}
		e := &p.entries[index]
		e.relevant++
		e.why = append(e.why, f.reason())
		p.counts.relevantFixed++
		if signal != "" {
			e.signal++
			p.counts.signalFixed++
		}
		if signal == "exploited" {
			e.exploited++
			p.counts.kevFixed++
		}
		switch phpvalue.ASCIILower(f.severity) {
		case "critical":
			e.critical++
			p.counts.criticalFixed++
		case "high":
			e.high++
			p.counts.highFixed++
		case "medium":
			e.medium++
			p.counts.mediumFixed++
		}
	}
	// Leaving an end-of-life system counts as one critical fix.
	if result.eol >= 0 {
		p.entries[result.eol].critical++
		p.entries[result.eol].relevant++
		p.entries[result.eol].leavesEOL = 1
		p.counts.criticalFixed++
		p.counts.relevantFixed++
	}
	if distro := get(s.summary, "eol_distro"); phpvalue.IsArray(distro) {
		p.eol = &endOfLife{apiwrite.String(get(distro, "name")), apiwrite.String(get(distro, "version")), result.eol >= 0}
	}
	if s.truncated() {
		p.reasons = append(p.reasons, "truncated")
	}
	if s.databaseBuiltAt != nil && s.scannedAt != nil && s.databaseBuiltAt.Before(s.scannedAt.AddDate(0, 0, -databaseMaxAgeDays)) {
		p.reasons = append(p.reasons, "db_outdated")
	}
	changed, err := l.runsOtherImage(s)
	if err != nil {
		return security{}, err
	}
	if changed {
		p.reasons = append(p.reasons, "image_changed")
	}
	if (len(seen) > 0 || p.eol != nil) && !s.versionsChecked(true) {
		p.reasons = append(p.reasons, "versions_unchecked")
	}
	return resolve([]part{p}, 0, 0, false, l.now), nil
}

func (s *scan) truncated() bool { return apiwrite.Bool(get(s.summary, "truncated")) }

// versionsChecked is SecurityStatus::versionsChecked(). With blockedCounts, a check that only the user can unblock counts too.
func (s *scan) versionsChecked(blockedCounts bool) bool {
	settled := func(status, failure any) bool {
		return status == "ok" || status == "no_better" || status == "cannot_compare" || blockedCounts &&
			(status == "auth_required" || status == "failed" && (failure == "daily_limit" || failure == "registry_tls"))
	}
	if s.hasVersions() && !settled(s.candidateStatus(), get(s.candidates, "error")) {
		return false
	}
	if s.hasBase() {
		base := get(s.candidates, "base")
		_, counted := get(base, "attributable").(int64)
		return counted && get(base, "image") == *s.baseImage && settled(get(base, "status"), get(base, "error"))
	}
	return true
}

// hasVersions reports an image that Coolify does not build, so another version can fix it.
func (s *scan) hasVersions() bool {
	app := s.owner.app
	return app == nil || app.buildPack == "dockerimage" || app.buildPack == "dockercompose" && !s.buildsImage
}

func (s *scan) hasBase() bool {
	app := s.owner.app
	return app != nil && app.buildPack == "dockerfile" && phpvalue.Filled(phpvalue.OrEmpty(s.baseImage))
}

// storedSecurity reads the part that PHP saved with the scan.
func (s *scan) storedSecurity() *part {
	data := get(s.summary, "security")
	if !phpvalue.IsArray(data) {
		return nil
	}
	facts := get(data, "facts")
	count := func(key string) int64 { return apiwrite.Int(getPath(facts, "counts", key)) }
	p := &part{staleDays: defaultStaleDays, counts: counts{
		signalFixed: count("signal_fixed"), signalUnfixed: count("signal_unfixed"), kevFixed: count("kev_fixed"), kevUnfixed: count("kev_unfixed"),
		criticalFixed: count("critical_fixed"), highFixed: count("high_fixed"), mediumFixed: count("medium_fixed"),
		relevantFixed: count("relevant_fixed"), builderUnfixed: count("builder_unfixed"),
	}}
	if days := get(facts, "stale_after_days"); days != nil {
		p.staleDays = int(apiwrite.Int(days))
	}
	for i, data := range phpvalue.ArrayItems(get(data, "actions")) {
		kind := apiwrite.String(get(data, "type"))
		if !slices.Contains(actionTypes, kind) {
			continue
		}
		stats := getPath(facts, "action_stats", fmt.Sprint(i))
		number := func(key string) int64 { return apiwrite.Int(get(stats, key)) }
		p.entries = append(p.entries, entry{
			action: action{Type: kind, Sentence: apiwrite.String(get(data, "sentence")), Target: nullable(get(data, "target")),
				Copy: nullable(get(data, "copy")), Image: nullable(get(data, "image")), Ref: nullable(get(data, "ref"))},
			owner: apiwrite.String(get(stats, "owner")), ownerType: apiwrite.String(get(stats, "owner_type")),
			signal: number("signal"), critical: number("critical"), high: number("high"), medium: number("medium"), why: storedReasons(get(stats, "why")),
		})
	}
	p.unfixed = storedReasons(get(facts, "unfixed_why"))
	for _, reason := range phpvalue.ArrayItems(get(facts, "reasons")) {
		if reason, ok := reason.(string); ok {
			p.reasons = append(p.reasons, reason)
		}
	}
	if eol := get(data, "eol"); phpvalue.IsArray(eol) {
		p.eol = &endOfLife{apiwrite.String(get(eol, "name")), apiwrite.String(get(eol, "version")), apiwrite.Bool(get(eol, "fixed"))}
	}
	if text, ok := get(data, "checked_at").(string); ok {
		if at, err := time.Parse(time.RFC3339, text); err == nil {
			p.checkedAt = &at
		}
	}
	return p
}

// image has the scans of one owner. A nil part has no stored security.
type image struct {
	parts     []*part
	unchecked int
}

func combine(images []image, isService bool, now time.Time) security {
	total := 0
	var parts []part
	for _, image := range images {
		total += max(1, len(image.parts)) + image.unchecked
		for _, p := range image.parts {
			if p != nil {
				parts = append(parts, *p)
			}
		}
	}
	if len(parts) == 0 {
		return notChecked("not_scanned")
	}
	return resolve(parts, len(parts), total, isService, now)
}

func resolve(parts []part, checked, total int, isService bool, now time.Time) security {
	s := security{checked: checked, total: total, now: now}
	s.staleDays = defaultStaleDays
	var staleAt *time.Time
	unknownTime := false
	for _, p := range parts {
		s.entries = append(s.entries, p.entries...)
		s.counts.add(p.counts)
		s.reasons = append(s.reasons, p.reasons...)
		s.unfixed = append(s.unfixed, p.unfixed...)
		if p.eol != nil && (s.eol == nil || s.eol.Fixed && !p.eol.Fixed) {
			s.eol = p.eol
		}
		if p.checkedAt == nil {
			unknownTime = true
			continue
		}
		if s.checkedAt == nil || p.checkedAt.Before(*s.checkedAt) {
			s.checkedAt = p.checkedAt
		}
		if at := p.checkedAt.AddDate(0, 0, p.staleDays); staleAt == nil || at.Before(*staleAt) {
			staleAt, s.staleDays = &at, p.staleDays
		}
	}
	if unknownTime {
		s.checkedAt = nil
	}
	if isService {
		s.entries = mergeUpdates(s.entries)
	}
	slices.SortStableFunc(s.entries, func(a, b entry) int {
		return cmp.Or(cmp.Compare(b.signal, a.signal), cmp.Compare(b.critical+b.high, a.critical+a.high), cmp.Compare(b.medium, a.medium),
			slices.Index(actionTypes, a.Type)-slices.Index(actionTypes, b.Type))
	})
	c := s.counts
	switch {
	case c.signalFixed > 0:
		s.status, s.problems, s.anyExploited = "update_now", c.signalFixed, c.kevFixed > 0
	case c.relevantFixed > 0:
		s.status, s.problems = "update_available", c.criticalFixed+c.highFixed+c.mediumFixed
	case c.signalUnfixed > 0:
		s.status, s.problems, s.anyExploited = "no_fix", c.signalUnfixed, c.kevUnfixed > 0
	default:
		s.status = "ok"
	}
	s.actionStatus = s.status
	found := slices.Clone(s.reasons)
	if s.checkedAt == nil || staleAt.Before(now) {
		found = append(found, "stale")
	}
	if checked < total {
		found = append(found, "images_unchecked")
	}
	for _, reason := range checkReasons {
		if slices.Contains(found, reason) {
			s.status, s.reason = "check_needed", reason
			break
		}
	}
	s.exploited = c.signalFixed + c.signalUnfixed
	s.critical, s.high, s.medium = c.criticalFixed, c.highFixed, c.mediumFixed
	s.builderImage = c.signalUnfixed > 0 && c.builderUnfixed == c.signalUnfixed
	return s
}

// mergeUpdates joins the same update of more than one image of a service.
func mergeUpdates(entries []entry) []entry {
	groups := map[string][]entry{}
	var keys []string
	for i, e := range entries {
		key := e.updateKey()
		if key == "" {
			key = fmt.Sprint("single:", i)
		}
		if groups[key] == nil {
			keys = append(keys, key)
		}
		groups[key] = append(groups[key], e)
	}
	var merged []entry
	for _, key := range keys {
		group := groups[key]
		var names []string
		for _, e := range group {
			if !slices.Contains(names, e.owner) {
				names = append(names, e.owner)
			}
		}
		if len(names) < 2 {
			merged = append(merged, group...)
			continue
		}
		first := group[0]
		last := len(names) - 1
		joined := entry{action: action{
			Type: "update_image", Sentence: "Update " + strings.Join(names[:last], ", ") + " and " + names[last] + " to " + phpvalue.OrEmpty(first.Target) + ".",
			Target: first.Target, Image: first.Image, Ref: first.Ref,
		}}
		for _, e := range group {
			joined.signal += e.signal
			joined.critical += e.critical
			joined.high += e.high
			joined.medium += e.medium
			joined.why = append(joined.why, e.why...)
		}
		merged = append(merged, joined)
	}
	return merged
}

func (e entry) updateKey() string {
	if e.Type != "update_image" || e.Sentence == coolifyText || !phpvalue.Filled(phpvalue.OrEmpty(e.Target)) || !phpvalue.Filled(phpvalue.OrEmpty(e.Image)) ||
		!phpvalue.Filled(e.owner) || !phpvalue.Filled(e.ownerType) {
		return ""
	}
	current, err := parseImage(*e.Image)
	if err != nil || current.digest != "" {
		return ""
	}
	return current.effectiveTag() + "|" + *e.Target
}

var statusLabels = map[string]string{
	"update_now": "Update now", "update_available": "Security update", "no_fix": "No fix yet",
	"check_needed": "Check needed", "ok": "No action needed", "not_checked": "Not checked",
}

// actionText is the text of TeamVulnerabilities::action().
func (s security) actionText() any {
	switch s.status {
	case "no_fix":
		if s.builderImage {
			return "Needs a builder update in a Coolify release."
		}
		return "No fix released yet. Coolify checks daily."
	case "update_now", "update_available":
		if len(s.entries) > 0 && phpvalue.Filled(s.entries[0].Sentence) {
			return s.entries[0].Sentence
		}
	case "check_needed":
		return "Check again: " + s.reasonText() + "."
	case "not_checked":
		return s.reasonText()
	}
	return nil
}

// why are the problems that the primary action fixes, or the ones without a fix.
func (s security) why() []any {
	switch {
	case s.actionStatus == "no_fix":
		return topReasons(s.unfixed)
	case (s.actionStatus == "update_now" || s.actionStatus == "update_available") && len(s.entries) > 0:
		return topReasons(s.entries[0].why)
	}
	return []any{}
}

func (s security) reasonText() string {
	switch s.reason {
	case "images_unchecked":
		return fmt.Sprintf("%d of %d images were checked", s.checked, s.total)
	case "truncated":
		return "the scan result was too large to read completely"
	case "stale":
		if s.checkedAt == nil {
			return "the last check was a while ago"
		}
		return "the last check was " + ago(*s.checkedAt, s.now)
	case "db_outdated":
		return "the vulnerability database is out of date"
	case "image_changed":
		return "the running image is not the checked image"
	case "versions_unchecked":
		return "Coolify has not checked for newer versions yet"
	case "server":
		return "Image scanning is off for this server."
	case "application":
		return "Image scanning is off for this app."
	}
	return "This image has not been scanned yet."
}

// ago is Carbon's diffForHumans(). A stale check is always older than a day.
func ago(at, now time.Time) string {
	at, now = at.UTC(), now.UTC()
	months := (now.Year()-at.Year())*12 + int(now.Month()-at.Month())
	if at.AddDate(0, months, 0).After(now) {
		months--
	}
	rest := now.Sub(at.AddDate(0, months, 0))
	days := int(rest / (24 * time.Hour))
	for _, unit := range []struct {
		name  string
		count int
	}{{"year", months / 12}, {"month", months}, {"week", days / 7}, {"day", days}} {
		if unit.count == 1 {
			return "1 " + unit.name + " ago"
		}
		if unit.count > 1 {
			return fmt.Sprintf("%d %ss ago", unit.count, unit.name)
		}
	}
	return "a while ago"
}

func isoTime(at *time.Time) any {
	if at == nil {
		return nil
	}
	return at.Format(iso8601)
}

func (s security) response() map[string]any {
	actions := make([]action, len(s.entries))
	for i, e := range s.entries {
		actions[i] = e.action
	}
	var reason any
	if s.reason != "" {
		reason = s.reason
	}
	return map[string]any{
		"status": s.status, "label": statusLabels[s.status], "action": s.actionText(), "check_reason": reason,
		"problem_count": s.problems, "exploited_count": s.exploited, "any_exploited": s.anyExploited,
		"critical_count": s.critical, "high_count": s.high, "medium_count": s.medium,
		"eol": s.eol, "checked_at": isoTime(s.checkedAt), "actions": actions,
	}
}
