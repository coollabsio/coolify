package apivulnerabilities

import (
	"cmp"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
)

// The rules of App\Services\ImageScan\ScanNotifications. Its comment explains when a team hears about a problem.
const (
	maxNotifiedCandidates = 200
	pendingHours          = 24
	holdMinutes           = 60
	baselineRescanHours   = 2
	freshHours            = 20
)

// notice is a relevant finding that attackers use or are likely to use.
type notice struct {
	finding    finding
	action     *action
	held       bool // It waits for the version check.
	incomplete bool // Coolify cannot say that no fixed version exists.
	scan       int64
	scannedAt  *time.Time
}

// seen is what the current scans of one owner tell.
type seen struct {
	scans   []*scan
	signal  []notice
	fixable []finding
	// candidates are the better images with the findings that they fix. candidateKeys has their order.
	candidates    map[string]map[string]bool
	candidateKeys []string
	present       map[string]bool
	checked       bool // Every version check worked.
	pending       bool
}

func ids(findings []finding) []string {
	list := []string{}
	for _, f := range findings {
		if !slices.Contains(list, f.id) {
			list = append(list, f.id)
		}
	}
	return list
}

func lowerSet(names []string) map[string]bool {
	set := map[string]bool{}
	for _, name := range names {
		set[strings.ToLower(name)] = true
	}
	return set
}

func (f finding) in(set map[string]bool) bool {
	return slices.ContainsFunc(f.names(), func(id string) bool { return set[strings.ToLower(id)] })
}

// hasRelevant reports a relevant finding, or a system without support.
func (s *scan) hasRelevant(rules relevance) bool {
	return isArray(get(s.summary, "eol_distro")) || slices.ContainsFunc(s.findings, rules.relevant)
}

func (s *scan) needsVersions(rules relevance) bool { return s.hasVersions() && s.hasRelevant(rules) }
func (s *scan) needsBase(rules relevance) bool     { return s.hasBase() && s.hasRelevant(rules) }
func (s *scan) needsCheck(rules relevance) bool {
	return (s.hasVersions() || s.hasBase()) && s.hasRelevant(rules)
}

// checkedAt is the time of the last version check, or nil.
func (s *scan) checkedAt() *time.Time {
	text, ok := get(s.candidates, "checked_at").(string)
	if !ok {
		return nil
	}
	at, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return nil
	}
	return &at
}

// isFresh is RefreshCandidates::isFresh(): the last check is recent and needs no retry.
func (s *scan) isFresh(rules relevance, now time.Time) bool {
	settled := func(status any) bool {
		return status == "ok" || status == "no_better" || status == "cannot_compare" || status == "skipped"
	}
	at := s.checkedAt()
	return at != nil && settled(s.candidateStatus()) && (!s.needsBase(rules) || settled(get(get(s.candidates, "base"), "status"))) &&
		now.Add(-freshHours*time.Hour).Before(*at)
}

// checkState reports a version check that is still to come, and one that cannot say that no fixed version exists.
func (s *scan) checkState(rules relevance, now time.Time) (outstanding, incomplete bool) {
	if !s.needsCheck(rules) {
		return false, false
	}
	at := s.checkedAt()
	after := at != nil && (s.scannedAt == nil || !at.Before(s.scannedAt.Truncate(time.Second)))
	return !after && !s.isFresh(rules, now), !after || !s.versionsChecked(false)
}

func (s *scan) versionCheckPending(rules relevance, now time.Time) bool {
	created := s.createdAt
	if created == nil {
		created = s.scannedAt
	}
	_, checked := get(s.candidates, "checked_at").(string)
	return created != nil && created.After(now.Add(-pendingHours*time.Hour)) && !checked && s.needsCheck(rules)
}

// betterCandidates adds the better images that Coolify can switch to, and a better base image.
func (l *loader) betterCandidates(c *seen, s *scan, rules relevance) error {
	if s.owner.id == 0 {
		return nil
	}
	add := func(key string, ids any) {
		if _, known := c.candidates[key]; !known {
			c.candidateKeys = append(c.candidateKeys, key)
			c.candidates[key] = idSet(ids)
		}
	}
	refused, err := l.updateRefused(s)
	if err != nil {
		return err
	}
	if !refused {
		line, sameTag := s.allUpdates()
		for _, entry := range slices.Concat(line, sameTag) {
			add(apiwrite.String(get(entry, "ref"))+"@"+apiwrite.String(get(entry, "digest")), get(entry, "fixed_ids"))
		}
	}
	if entry, to := s.betterBase(); entry != nil {
		attributable, fixed := idSet(get(get(s.candidates, "base"), "attributable_ids")), idSet(get(entry, "fixed_ids"))
		if slices.ContainsFunc(s.findings, func(f finding) bool { return rules.relevant(f) && f.in(attributable) && f.in(fixed) }) {
			add("base:"+to, get(entry, "fixed_ids"))
		}
	}
	return nil
}

// see reads the scans. The findings of the released scan do not wait for its version check.
func (l *loader) see(r *resource, o *owner, scans []*scan, released int64) (*seen, error) {
	c := &seen{scans: scans, candidates: map[string]map[string]bool{}, present: map[string]bool{}, checked: true}
	rules, err := l.relevance(r, o)
	if err != nil {
		return nil, err
	}
	for _, s := range scans {
		result, err := l.scanActions(s, rules)
		if err != nil {
			return nil, err
		}
		c.pending = c.pending || s.versionCheckPending(rules, l.now)
		outstanding, incomplete := s.checkState(rules, l.now)
		recent := s.scannedAt != nil && s.scannedAt.After(l.now.Add(-holdMinutes*time.Minute))
		for _, f := range s.findings {
			for _, id := range f.names() {
				c.present[strings.ToLower(id)] = true
			}
			if !rules.relevant(f) {
				continue
			}
			var fix *action
			if index, fixed := result.byFinding[f.id]; fixed {
				fix = &result.actions[index]
				c.fixable = append(c.fixable, f)
			}
			if f.signal() == "" {
				continue
			}
			waits := fix == nil || fix.Type == "update_image" || fix.Type == "pull_latest" || fix.Type == "change_base"
			c.signal = append(c.signal, notice{f, fix, waits && outstanding && s.id != released && recent, incomplete, s.id, s.scannedAt})
		}
		if err := l.betterCandidates(c, s, rules); err != nil {
			return nil, err
		}
		status := s.candidateStatus()
		if status == "failed" || get(get(s.candidates, "base"), "status") == "failed" || status == nil && s.needsCheck(rules) {
			c.checked = false
		}
	}
	return c, nil
}

func signalFindings(notices []notice) []finding {
	list := make([]finding, len(notices))
	for i, n := range notices {
		list[i] = n.finding
	}
	return list
}

// capCandidates keeps the newest unique keys.
func capCandidates(keys []string) []string {
	unique := []string{}
	for i, key := range keys {
		if !slices.Contains(keys[i+1:], key) {
			unique = append(unique, key)
		}
	}
	return unique[max(0, len(unique)-maxNotifiedCandidates):]
}

func merge(names, add []string) []string {
	list := []string{}
	for _, name := range slices.Concat(names, add) {
		if !slices.Contains(list, name) {
			list = append(list, name)
		}
	}
	return list
}

func texts(value any) []string {
	list := []string{}
	for _, item := range items(value) {
		list = append(list, apiwrite.String(item))
	}
	return list
}

func anys(names []string) []any {
	list := make([]any, len(names))
	for i, name := range names {
		list[i] = name
	}
	return list
}

func encoded(names []string) (string, error) {
	text, err := apiwrite.Encode(anys(names))
	return string(text), err
}

// ScanEvent tells why AfterScan runs.
type ScanEvent struct {
	Deployment     *int64 // The deployment that ran the scan.
	CandidateCheck bool   // A version check ended, or its wait did.
	GaveUp         bool   // The version check will not store a result.
}

// AfterScan starts the baseline of an owner, extends it, or tells the team about new problems that attackers use.
func AfterScan(u *apiwrite.Unit, id int64, event ScanEvent) error {
	l := newLoader(u)
	r, s, err := l.scan(id)
	if s == nil || err != nil {
		return err
	}
	o := s.owner
	deployment := event.Deployment
	if deployment == nil && s.deployment.Valid {
		deployment = &s.deployment.Int64
	}
	if deployment != nil {
		var preview bool
		err := u.Tx.QueryRowContext(u.Ctx, "SELECT COALESCE(pull_request_id,0)<>0 FROM application_deployment_queues WHERE id=$1", *deployment).Scan(&preview)
		if err != nil && !errors.Is(err, sql.ErrNoRows) || preview {
			return err
		}
	}
	released := int64(-1)
	if event.GaveUp {
		released = id
	}
	// The scans are read under the lock of the row, so a scan that lands meanwhile is not recorded without a notice.
	state, err := u.Load("image_scan_notification_state", "resource_type=$1 AND resource_id=$2", morph+o.model, o.id)
	if err != nil {
		return err
	}
	if err := l.current(o); err != nil || len(o.scans) == 0 {
		return err
	}
	now, err := l.see(r, o, o.scans, released)
	if err != nil {
		return err
	}
	if state == nil {
		return createState(u, r, o, now, deployment)
	}
	set := func(field string, names []string) error { return state.Set(field, anys(names)) }
	if apiwrite.Bool(state.Get("is_baseline")) && (event.CandidateCheck || extendsBaseline(state, deployment, event.Deployment != nil, l.now)) {
		if event.CandidateCheck {
			if now, err = l.see(r, o, []*scan{s}, released); err != nil {
				return err
			}
		}
		if err := errors.Join(
			set("notified_ids", merge(texts(state.Get("notified_ids")), ids(signalFindings(now.signal)))),
			set("digest_ids", merge(texts(state.Get("digest_ids")), ids(now.fixable))),
			set("notified_candidates", capCandidates(append(texts(state.Get("notified_candidates")), now.candidateKeys...))),
		); err != nil {
			return err
		}
		return u.Save(state)
	}

	notified := lowerSet(texts(state.Get("notified_ids")))
	var alert []notice
	var withAction []finding
	type wait struct {
		scan int64
		at   *time.Time
	}
	var held []wait
	for _, n := range now.signal {
		switch {
		case n.finding.in(notified):
			continue
		case n.held:
			if !slices.ContainsFunc(held, func(w wait) bool { return w.scan == n.scan }) {
				held = append(held, wait{n.scan, n.scannedAt})
			}
			continue
		}
		alert = append(alert, n)
		for _, id := range n.finding.names() {
			notified[strings.ToLower(id)] = true
		}
		if n.action != nil {
			withAction = append(withAction, n.finding)
		}
	}
	if err := errors.Join(
		state.Set("is_baseline", false),
		set("notified_ids", merge(texts(state.Get("notified_ids")), ids(signalFindings(alert)))),
		set("digest_ids", merge(texts(state.Get("digest_ids")), ids(withAction))),
	); err != nil {
		return err
	}
	if err := u.Save(state); err != nil {
		return err
	}
	if len(alert) > 0 {
		problems := make([]any, len(alert))
		for i, n := range alert {
			problems[i] = n.problem()
		}
		u.Dispatch(handoff.Job{Class: `App\Notifications\ImageScan\ExploitedProblemFound`, Args: handoff.Args{
			"notifiable": handoff.Model("Team", r.team), "owner": handoff.Model(o.model, o.id), "problems": problems}})
	}
	for _, w := range held {
		u.Dispatch(handoff.Job{Class: `App\Jobs\ImageScanAlertCheckJob`, Args: handoff.Args{"scanId": w.scan, "scannedAt": isoTime(w.at)}, Delay: (holdMinutes + 1) * time.Minute})
	}
	return nil
}

// problem is the finding and its action as ExploitedProblemFound reads them.
func (n notice) problem() *apiwrite.Map {
	f := n.finding
	number := func(value *float64) any {
		if value == nil {
			return nil
		}
		return *value
	}
	var fix any
	if n.action != nil {
		fix = apiwrite.M("type", n.action.Type, "sentence", n.action.Sentence)
	}
	return apiwrite.M("finding", apiwrite.M("id", f.id, "aliases", anys(f.aliases), "severity", f.severity, "package", f.pkg, "version", f.version, "type", f.kind,
		"fixedIn", textOrNil(f.fixedIn), "fixState", f.fixState, "kev", f.kev, "epss", number(f.epss), "risk", number(f.risk), "cvssScore", number(f.cvss),
		"title", f.title, "displayId", f.displayID, "namespace", f.namespace), "action", fix, "incomplete", n.incomplete)
}

func createState(u *apiwrite.Unit, r *resource, o *owner, now *seen, deployment *int64) error {
	notified, err := encoded(ids(signalFindings(now.signal)))
	digest, err2 := encoded(ids(now.fixable))
	candidates, err3 := encoded(capCandidates(now.candidateKeys))
	if err := cmp.Or(err, err2, err3); err != nil {
		return err
	}
	_, err = u.Tx.ExecContext(u.Ctx, `INSERT INTO image_scan_notification_states(resource_type,resource_id,team_id,notified_ids,digest_ids,notified_candidates,
 is_baseline,baseline_deployment_queue_id,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,true,$7,$8,$8) ON CONFLICT DO NOTHING`,
		morph+o.model, o.id, r.team, notified, digest, candidates, deployment, u.Now().UTC().Format(time.DateTime))
	return err
}

// extendsBaseline reports a scan of the deployment that started the baseline.
func extendsBaseline(state *apiwrite.Record, deployment *int64, explicit bool, now time.Time) bool {
	if deployment == nil || state.Get("baseline_deployment_queue_id") != *deployment {
		return false
	}
	created, err := time.Parse(time.DateTime, apiwrite.String(state.Raw("created_at")))
	return explicit || err == nil && created.After(now.Add(-baselineRescanHours*time.Hour))
}

// VersionCheck tells what RefreshCandidates checks for a scan.
type VersionCheck struct {
	Image, Base bool // Another version of the image, or a newer base image, can fix a problem.
	Fresh       bool // The last check is recent.
}

func (v VersionCheck) Needed() bool { return v.Image || v.Base }

func CheckVersions(u *apiwrite.Unit, id int64) (VersionCheck, error) {
	l := newLoader(u)
	r, s, err := l.scan(id)
	if s == nil || err != nil {
		return VersionCheck{}, err
	}
	rules, err := l.relevance(r, s.owner)
	return VersionCheck{s.needsVersions(rules), s.needsBase(rules), s.isFresh(rules, l.now)}, err
}
