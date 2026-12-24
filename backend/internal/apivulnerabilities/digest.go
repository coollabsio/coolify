package apivulnerabilities

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

// maxHeldDigests is how many digests a new problem without an exploit signal waits while its resource needs a check.
const maxHeldDigests = 3

// DigestResource is a resource with scans, before the digest reads its findings.
type DigestResource struct {
	*resource
	status security
}

// DigestEntry is what a digest says about a resource.
type DigestEntry struct {
	rank int
	name string
	Row  *apiwrite.Map
}

// DigestMark is what a digest covered for one owner. [DigestMark.Apply] stores it after the digest was sent.
type DigestMark struct {
	model                                  string
	owner, team                            int64
	baseline, prune, pruneCandidates       bool
	readIDs, readDigestIDs, readCandidates []string
	addIDs, addDigestIDs, addCandidates    []string
	present                                map[string]bool
	offered                                []string
	needsCheck                             bool
	held                                   int64
}

// digestPlan is what is new for one owner. Nothing is new while its baseline runs.
type digestPlan struct {
	mark                       DigestMark
	fixable, signalFixable     []finding
	candidates, signalVersions []string // signalVersions are the candidates that fix a problem with an exploit signal.
	pending, reported          bool
	held                       int64
}

// DigestResources gives the resources of a team that have scans.
func DigestResources(u *apiwrite.Unit, team int64) ([]DigestResource, error) {
	l := newLoader(u)
	l.team = team
	all, err := l.resources("", "")
	if err != nil {
		return nil, err
	}
	if err := l.owners(all, false); err != nil {
		return nil, err
	}
	var list []DigestResource
	for _, r := range all {
		if !slices.ContainsFunc(r.owners, func(o *owner) bool { return len(o.scans) > 0 }) {
			continue
		}
		status, _, _, err := l.stored(r)
		if err != nil {
			return nil, err
		}
		list = append(list, DigestResource{r, status})
	}
	return list, nil
}

func (l *loader) digestPlan(r *resource, o *owner) (*digestPlan, error) {
	if err := l.current(o); err != nil || len(o.scans) == 0 {
		return nil, err
	}
	now, err := l.see(r, o, o.scans, -1)
	if err != nil {
		return nil, err
	}
	p := &digestPlan{pending: now.pending, mark: DigestMark{model: o.model, owner: o.id, team: r.team, baseline: true, present: now.present, offered: now.candidateKeys}}
	m := &p.mark
	var notified, digest, named []byte
	err = l.tx.QueryRowContext(l.ctx, `SELECT is_baseline,notified_ids,digest_ids,notified_candidates,COALESCE(check_reported,false),COALESCE(held_digests,0)
 FROM image_scan_notification_states WHERE resource_type=$1 AND resource_id=$2`, morph+o.model, o.id).Scan(&m.baseline, &notified, &digest, &named, &p.reported, &p.held)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	for raw, list := range map[*[]byte]*[]string{&notified: &m.readIDs, &digest: &m.readDigestIDs, &named: &m.readCandidates} {
		value, err := decode(*raw)
		if err != nil {
			return nil, err
		}
		*list = texts(value)
	}
	if m.baseline {
		m.addIDs, m.addDigestIDs, m.addCandidates = ids(signalFindings(now.signal)), ids(now.fixable), now.candidateKeys
	} else {
		signal, reported := keys(signalFindings(now.signal)), lowerSet(m.readDigestIDs)
		for _, f := range now.fixable {
			if f.in(reported) {
				continue
			}
			p.fixable = append(p.fixable, f)
			if f.in(signal) {
				p.signalFixable = append(p.signalFixable, f)
			}
		}
		for _, key := range now.candidateKeys {
			if slices.Contains(m.readCandidates, key) {
				continue
			}
			p.candidates = append(p.candidates, key)
			for id := range now.candidates[key] {
				if signal[id] {
					p.signalVersions = append(p.signalVersions, key)
					break
				}
			}
		}
		// The alert for a problem that the digest names is not sent when its wait ends.
		m.addIDs, m.addDigestIDs, m.addCandidates = ids(p.signalFixable), ids(p.fixable), p.candidates
	}
	// The problems of an image without a result are not gone.
	unchecked, err := l.uncheckedImages(o)
	if err != nil {
		return nil, err
	}
	deploying := false
	if o.model == "Application" {
		err = l.tx.QueryRowContext(l.ctx, `SELECT EXISTS(SELECT 1 FROM application_deployment_queues WHERE application_id=$1 AND pull_request_id=0
 AND status IN ('queued','in_progress'))`, fmt.Sprint(o.id)).Scan(&deploying)
	}
	m.prune = !deploying && unchecked == 0
	m.pruneCandidates = m.prune && now.checked
	return p, err
}

func (p *digestPlan) holds() bool {
	return len(p.fixable) > len(p.signalFixable) || len(p.candidates) > len(p.signalVersions)
}

// Entry is nil when the digest has nothing to say about the resource.
func (d DigestResource) Entry(u *apiwrite.Unit, base string) (*DigestEntry, []DigestMark, error) {
	l := newLoader(u)
	l.team = d.team
	var plans []*digestPlan
	for _, o := range d.owners {
		if len(o.scans) == 0 {
			continue
		}
		p, err := l.digestPlan(d.resource, o)
		if err != nil {
			return nil, nil, err
		}
		if p != nil {
			plans = append(plans, p)
		}
	}
	some := func(match func(*digestPlan) bool) bool { return slices.ContainsFunc(plans, match) }
	active := func(match func(*digestPlan) bool) bool {
		return some(func(p *digestPlan) bool { return !p.mark.baseline && match(p) })
	}
	needsCheck := d.status.status == "check_needed"
	if len(plans) == 0 || needsCheck && d.status.reason == "versions_unchecked" && some(func(p *digestPlan) bool { return p.pending }) {
		return nil, nil, nil
	}
	bypass := needsCheck && active(func(p *digestPlan) bool { return len(p.signalFixable) > 0 || len(p.signalVersions) > 0 })
	release := needsCheck && active(func(p *digestPlan) bool { return p.held >= maxHeldDigests }) && active((*digestPlan).holds)
	report := false
	switch {
	case needsCheck:
		report = active(func(*digestPlan) bool { return true }) && (bypass || release || !active(func(p *digestPlan) bool { return p.reported }))
	case d.status.status == "update_now" || d.status.status == "update_available":
		report = active(func(p *digestPlan) bool { return len(p.fixable) > 0 || len(p.candidates) > 0 })
	}
	marks := make([]DigestMark, len(plans))
	for i, p := range plans {
		m := p.mark
		m.needsCheck = needsCheck
		if needsCheck && !m.baseline && !release {
			m.addDigestIDs, m.addCandidates = ids(p.signalFixable), p.signalVersions
			if p.holds() {
				m.held = p.held + 1
			}
		}
		marks[i] = m
	}
	if !report {
		return nil, marks, nil
	}
	action, why := d.status.actionText(), d.status.why()
	if needsCheck && !bypass && !release {
		why = []any{}
	} else if needsCheck && len(d.status.entries) > 0 && phpvalue.Filled(d.status.entries[0].Sentence) {
		action = d.status.entries[0].Sentence
	}
	page := Page{d.kind, d.project, d.environment, d.uuid, d.name}
	return &DigestEntry{slices.Index(statusOrder, d.status.status), d.name, apiwrite.M("name", d.name, "uuid", d.uuid, "url", strings.TrimRight(base, "/")+page.Path(),
		"status", d.status.status, "badge", statusLabels[d.status.status], "action", action, "why", why)}, marks, nil
}

// SortDigest puts the resources that need an update first.
func SortDigest(entries []*DigestEntry) []any {
	slices.SortStableFunc(entries, func(a, b *DigestEntry) int { return cmp.Or(a.rank-b.rank, phpvalue.Compare(a.name, b.name)) })
	rows := make([]any, len(entries))
	for i, e := range entries {
		rows[i] = e.Row
	}
	return rows
}

// Apply stores what the digest covered and ends a baseline. It removes what the digest read and no current scan has anymore.
func (m DigestMark) Apply(u *apiwrite.Unit) error {
	state, err := u.Load("image_scan_notification_state", "resource_type=$1 AND resource_id=$2", morph+m.model, m.owner)
	if err != nil {
		return err
	}
	if state == nil {
		notified, err := encoded(m.addIDs)
		digest, err2 := encoded(m.addDigestIDs)
		candidates, err3 := encoded(capCandidates(m.addCandidates))
		if err := cmp.Or(err, err2, err3); err != nil {
			return err
		}
		_, err = u.Tx.ExecContext(u.Ctx, `INSERT INTO image_scan_notification_states(resource_type,resource_id,team_id,notified_ids,digest_ids,notified_candidates,
 check_reported,held_digests,is_baseline,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,false,$9,$9) ON CONFLICT DO NOTHING`,
			morph+m.model, m.owner, m.team, notified, digest, candidates, m.needsCheck, m.held, u.Now().UTC().Format(time.DateTime))
		return err
	}
	// A baseline that ended meanwhile did not cover these findings.
	if m.baseline && !apiwrite.Bool(state.Get("is_baseline")) {
		m.addIDs, m.addDigestIDs, m.addCandidates = nil, nil, nil
	}
	kept := func(field string, add, read []string) []any {
		known := lowerSet(read)
		return anys(slices.DeleteFunc(merge(texts(state.Get(field)), add), func(id string) bool {
			id = strings.ToLower(id)
			return m.prune && known[id] && !m.present[id]
		}))
	}
	candidates := slices.DeleteFunc(append(texts(state.Get("notified_candidates")), m.addCandidates...), func(key string) bool {
		return m.pruneCandidates && slices.Contains(m.readCandidates, key) && !slices.Contains(m.offered, key)
	})
	if err := errors.Join(
		state.Set("is_baseline", false),
		state.Set("notified_ids", kept("notified_ids", m.addIDs, m.readIDs)),
		state.Set("digest_ids", kept("digest_ids", m.addDigestIDs, m.readDigestIDs)),
		state.Set("notified_candidates", anys(capCandidates(candidates))),
		state.Set("check_reported", m.needsCheck),
		state.Set("held_digests", m.held),
	); err != nil {
		return err
	}
	return u.Save(state)
}
