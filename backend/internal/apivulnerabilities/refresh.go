package apivulnerabilities

import (
	"cmp"
	"slices"
	"strings"

	"app/internal/apiwrite"
)

// reason is one finding in the short list that tells why an action matters.
type reason struct {
	title, id, severity, signal, pkg, version string
	score                                     *float64
}

func (f finding) reason() reason {
	f.severity = apiwrite.Lower(f.severity)
	return reason{title: storedTitle(f.title, f), id: f.displayID, severity: f.severity, signal: f.signal(), pkg: f.pkg, version: f.version, score: f.cvss}
}

func (r reason) stored() *apiwrite.Map {
	var link, score, signal any
	if url := advisoryURL(r.id); url != nil {
		link = *url
	}
	if r.score != nil {
		score = *r.score
	}
	if r.signal != "" {
		signal = r.signal
	}
	return apiwrite.M("title", r.title, "display_id", r.id, "link", link, "score", score, "severity", r.severity, "signal", signal, "package", r.pkg, "version", r.version)
}

// storedReasons is ResourceSecurity::whyEntry().
func storedReasons(list any) []reason {
	var reasons []reason
	for _, row := range items(list) {
		text := func(key string) string { return apiwrite.String(get(row, key)) }
		r := reason{id: text("display_id"), severity: text("severity"), signal: text("signal"), pkg: text("package"), version: text("version")}
		if get(row, "severity") == nil {
			r.severity = "unknown"
		}
		if score := get(row, "score"); isNumeric(score) {
			r.score = new(apiwrite.Float(score))
		}
		r.title = storedTitle(text("title"), finding{pkg: r.pkg, version: r.version, severity: r.severity})
		reasons = append(reasons, r)
	}
	return reasons
}

// topReasons is SecurityStatus::topWhy().
func topReasons(all []reason) []any { return limitedReasons(all, 3) }

// AlertReasons are the most serious problems of an alert, from the findings in its arguments.
func AlertReasons(findings []any, limit int) (reasons []any, exploited bool) {
	all := make([]reason, len(findings))
	for i, row := range findings {
		all[i] = readFinding(row).reason()
		exploited = exploited || all[i].signal == "exploited"
	}
	return limitedReasons(all, limit), exploited
}

func limitedReasons(all []reason, limit int) []any {
	rank := func(order []string, value string) int {
		if i := slices.Index(order, value); i >= 0 {
			return i
		}
		return len(order)
	}
	score := func(r reason) float64 {
		if r.score == nil {
			return -1
		}
		return *r.score
	}
	sorted := slices.Clone(all)
	slices.SortStableFunc(sorted, func(a, b reason) int {
		signals, severities := []string{"exploited", "likely"}, []string{"critical", "high", "medium", "low"}
		return cmp.Or(rank(signals, a.signal)-rank(signals, b.signal), cmp.Compare(score(b), score(a)),
			rank(severities, a.severity)-rank(severities, b.severity), strings.Compare(a.id, b.id))
	})
	list := []any{}
	for _, r := range sorted[:min(len(sorted), limit)] {
		list = append(list, r.stored())
	}
	return list
}

// RefreshApplication is ResourceScans::refreshSummaries() for the current scans of an application: it stores again what
// the scans mean, from the findings and the current deployment. It does nothing when the scan is off.
func RefreshApplication(u *apiwrite.Unit, team int64, uuid string) error {
	l := newLoader(u)
	l.team = team
	found, err := l.resources("application", uuid)
	if err != nil {
		return err
	}
	if err := l.owners(found, true); err != nil {
		return err
	}
	for _, r := range found {
		for _, o := range r.owners {
			if err := l.refreshOwner(u, r, o); err != nil {
				return err
			}
		}
	}
	return nil
}

func (l *loader) refreshOwner(u *apiwrite.Unit, r *resource, o *owner) error {
	rules, err := l.relevance(r, o)
	if err != nil {
		return err
	}
	for _, s := range o.scans {
		if err := l.refresh(u, s, rules, true); err != nil {
			return err
		}
	}
	return nil
}

// refresh stores the status of a scan in its summary. count also counts the ignored findings again.
func (l *loader) refresh(u *apiwrite.Unit, s *scan, rules relevance, count bool) error {
	rows, err := u.List("image_scan", "id", "id=$1", s.id)
	if err != nil || len(rows) == 0 {
		return err
	}
	summary := apiwrite.M()
	if count {
		var ignored int64
		for _, f := range s.findings {
			if rules.ignored(f) != nil {
				ignored++
			}
		}
		distro := get(s.summary, "eol_distro")
		if !isArray(distro) {
			distro = nil
		}
		summary = apiwrite.M("ignored", ignored, "eol_distro", distro, "truncated", s.truncated())
	} else if stored, ok := s.summary.(*apiwrite.Map); ok {
		for _, key := range stored.Keys() {
			if key != "security" {
				summary.Set(key, stored.Get(key))
			}
		}
	}
	// The actions of a preview would compare with the scans of the application.
	if !s.preview {
		status, err := l.scanSecurity(s, rules)
		if err != nil {
			return err
		}
		buttons, err := l.buttons(s)
		if err != nil {
			return err
		}
		summary.Set("security", status.stored(s.owner, buttons))
	}
	if err := rows[0].Set("summary", summary); err != nil {
		return err
	}
	return u.Save(rows[0])
}

// buttons gives the action types that Coolify can run for the image of a scan.
func (l *loader) buttons(s *scan) ([]string, error) {
	if s.owner.isCoolify() {
		return nil, nil
	}
	var elsewhere bool
	if err := l.tx.QueryRowContext(l.ctx, `SELECT EXISTS(SELECT 1 FROM image_scans i JOIN servers s ON s.id=i.server_id AND s.deleted_at IS NULL
 WHERE i.id=$1 AND s.server_metadata::jsonb #>> '{transfer,status}'='transferred')`, s.id).Scan(&elsewhere); err != nil || elsewhere {
		return nil, err
	}
	kind := s.imageKind()
	if kind != "third_party" && kind != "docker_image" {
		return []string{"rebuild"}, nil
	}
	line, sameTag := s.updates()
	if line == nil && sameTag == nil {
		return []string{"rebuild"}, nil
	}
	if refused, err := l.updateRefused(s); err != nil || refused {
		return []string{"rebuild"}, err
	}
	return []string{"rebuild", "update_image", "pull_latest"}, nil
}

// updateRefused is whether UpdateResourceImage::blockedReason() gives a reason.
func (l *loader) updateRefused(s *scan) (bool, error) {
	if s.owner.isCompose() {
		if blocked, err := l.updateBlocked(s); err != nil || blocked {
			return true, err
		}
	}
	if strings.Contains(s.owner.image, "$") && parseImageVariable(s.owner.image) == nil {
		return true, nil
	}
	return l.runsOtherImage(s)
}

// stored is ResourceSecurity::toArray() of one scan.
func (s security) stored(o *owner, buttons []string) *apiwrite.Map {
	var name any
	if text := o.displayName(); !apiwrite.Blank(text) {
		name = text
	}
	actions, stats := []any{}, []any{}
	for _, e := range s.entries {
		ids := []any{}
		for _, id := range e.fixedIDs {
			ids = append(ids, id)
		}
		actions = append(actions, apiwrite.M("type", e.Type, "sentence", e.Sentence, "target", textOrNil(e.Target), "copy", textOrNil(e.Copy), "fixed_ids", ids,
			"button", slices.Contains(buttons, e.Type), "image", textOrNil(e.Image), "ref", textOrNil(e.Ref), "parts", []any{}))
		stats = append(stats, apiwrite.M("owner", name, "owner_type", morph+o.model, "owner_id", o.id, "signal", e.signal, "kev", e.exploited,
			"critical", e.critical, "high", e.high, "medium", e.medium, "relevant", e.relevant, "eol", e.leavesEOL, "why", topReasons(e.why)))
	}
	var primary entry
	if len(s.entries) > 0 {
		primary = s.entries[0]
	}
	c := s.counts
	why := s.why()
	var more, fixed int64
	switch s.actionStatus {
	case "update_now", "update_available":
		more = max(0, primary.relevant-primary.leavesEOL-int64(len(why)))
		if fixed = primary.signal; s.actionStatus == "update_available" {
			fixed = primary.critical + primary.high + primary.medium
		}
	}
	var check, eol any
	var context any = []any{}
	if s.reason != "" {
		check = s.reason
	}
	if s.reason == "stale" {
		context = apiwrite.M("time", isoTime(s.checkedAt))
	}
	if s.eol != nil {
		eol = apiwrite.M("name", s.eol.Name, "version", s.eol.Version, "fixed", s.eol.Fixed)
	}
	reasons := []any{}
	for _, reason := range s.reasons {
		reasons = append(reasons, reason)
	}
	return apiwrite.M("status", s.status, "check_reason", check, "check_context", context, "actions", actions, "why", why, "more_fixed", more,
		"exploited_without_fix", c.signalUnfixed > 0 && s.status == s.actionStatus && s.status != "no_fix", "problem_count", s.problems,
		"exploited_count", s.exploited, "any_exploited", s.anyExploited, "critical_count", s.critical, "high_count", s.high, "medium_count", s.medium,
		"fixed_by_primary", fixed, "primary_critical", primary.critical, "primary_high", primary.high, "primary_medium", primary.medium,
		"eol", eol, "checked_at", isoTime(s.checkedAt),
		"facts", apiwrite.M("action_status", s.actionStatus, "reasons", reasons, "counts", apiwrite.M(
			"signal_fixed", c.signalFixed, "signal_unfixed", c.signalUnfixed, "kev_fixed", c.kevFixed, "kev_unfixed", c.kevUnfixed,
			"critical_fixed", c.criticalFixed, "high_fixed", c.highFixed, "medium_fixed", c.mediumFixed, "relevant_fixed", c.relevantFixed, "builder_unfixed", c.builderUnfixed),
			"action_stats", stats, "unfixed_why", topReasons(s.unfixed), "stale_after_days", int64(s.staleDays)),
		"builder_image", s.builderImage)
}

func textOrNil(text *string) any {
	if text == nil {
		return nil
	}
	return *text
}
