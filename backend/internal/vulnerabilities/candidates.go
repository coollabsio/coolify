package vulnerabilities

import (
	"database/sql"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/phptime"
	"app/internal/phpvalue"
)

// VersionScan is a scan whose image is compared with other versions.
type VersionScan struct {
	VersionCheck
	ID, Server      int64 // Server is 0 when it is gone.
	UUID            string
	Owner           *Owner
	Ref, BaseRef    string
	ImageID, Digest string
	Platform        string

	current Candidate
	rules   relevance
}

// LoadVersionScan is nil when the scan has no result or its owner is gone.
func LoadVersionScan(u *apiwrite.Unit, id int64) (*VersionScan, error) {
	l := newLoader(u)
	r, s, err := l.scan(id)
	if s == nil || err != nil {
		return nil, err
	}
	v := &VersionScan{ID: id, UUID: s.uuid, Ref: s.imageRef, BaseRef: phpvalue.OrEmpty(s.baseImage)}
	if v.rules, err = l.relevance(r, s.owner); err != nil {
		return nil, err
	}
	v.VersionCheck = VersionCheck{s.needsVersions(v.rules), s.needsBase(v.rules), s.isFresh(v.rules, l.now)}
	v.current = Candidate{findings: s.findings, eol: get(s.summary, "eol_distro")}
	if v.Owner, err = l.public(r, s.owner); err != nil {
		return nil, err
	}
	var server sql.NullInt64
	err = u.Tx.QueryRowContext(u.Ctx, `SELECT s.id,COALESCE(i.image_id,''),COALESCE(i.repo_digest,''),COALESCE(b.platform,'') FROM image_scans i
 LEFT JOIN servers s ON s.id=i.server_id AND s.deleted_at IS NULL LEFT JOIN image_sboms b ON b.id=i.image_sbom_id WHERE i.id=$1`, id).
		Scan(&server, &v.ImageID, &v.Digest, &v.Platform)
	v.Server = server.Int64
	return v, err
}

// Candidate is the scan result of another image.
type Candidate struct {
	findings  []finding
	eol       any // The distribution without support, or nil.
	Truncated bool
}

func NewCandidate(stored []*apiwrite.Map, eol *apiwrite.Map, truncated bool) *Candidate {
	c := &Candidate{findings: make([]finding, len(stored)), Truncated: truncated}
	for i, row := range stored {
		c.findings[i] = readFinding(row)
	}
	if eol != nil {
		c.eol = eol
	}
	return c
}

func (c *Candidate) unsupported() int {
	if phpvalue.IsArray(c.eol) {
		return 1
	}
	return 0
}

func (r relevance) filter(findings []finding) []finding {
	return slices.DeleteFunc(slices.Clone(findings), func(f finding) bool { return !r.relevant(f) })
}

func (r relevance) withAllMediums() relevance {
	r.countMedium = true
	return r
}

func keys(findings []finding) map[string]bool {
	set := map[string]bool{}
	for _, f := range findings {
		for _, id := range f.ids() {
			set[id] = true
		}
	}
	return set
}

// without gives the findings that the other list does not have under one of their IDs.
func without(findings, other []finding) []finding {
	set := keys(other)
	return slices.DeleteFunc(slices.Clone(findings), func(f finding) bool { return f.in(set) })
}

// isBetter: the candidate adds no problem that attackers use, and it fixes such a problem, ends the use of an unsupported
// distribution, or has fewer relevant findings.
func (r relevance) isBetter(current, candidate *Candidate) bool {
	attacked := func(f finding) bool { return f.signal() != "" }
	known := slices.DeleteFunc(slices.Clone(current.findings), func(f finding) bool { return r.ignored(f) != nil })
	left := r.filter(candidate.findings)
	if slices.ContainsFunc(without(left, known), attacked) {
		return false
	}
	relevant := r.filter(current.findings)
	return slices.ContainsFunc(without(relevant, candidate.findings), attacked) ||
		current.unsupported() > candidate.unsupported() ||
		len(left)+candidate.unsupported() < len(relevant)+current.unsupported()
}

func tally(findings []finding) *apiwrite.Map {
	number := map[string]int64{}
	for _, f := range findings {
		number[phpvalue.ASCIILower(f.severity)]++
	}
	return apiwrite.M("critical", number["critical"], "high", number["high"], "medium", number["medium"])
}

// added counts the problems of the candidate that the current image does not have.
func (r relevance) added(current, candidate *Candidate) int64 {
	ids := map[string]bool{}
	for _, f := range without(r.filter(candidate.findings), r.filter(current.findings)) {
		if slices.Contains([]string{"critical", "high", "medium"}, phpvalue.ASCIILower(f.severity)) {
			ids[strings.ToLower(f.id)] = true
		}
	}
	return int64(len(ids))
}

func fixedIDs(findings []finding) []any {
	list := []any{}
	for _, f := range findings {
		for _, id := range f.names() {
			if id != "" && !slices.Contains(list, any(id)) {
				list = append(list, id)
			}
		}
	}
	return list
}

func (v *VersionScan) entry(ref, digest, kind string, from, candidate *Candidate, relevant, withMediums []finding, now time.Time) *apiwrite.Map {
	return apiwrite.M("ref", ref, "digest", digest, "kind", kind,
		"better", !from.Truncated && !candidate.Truncated && v.rules.isBetter(from, candidate),
		"fixed_ids", fixedIDs(without(withMediums, candidate.findings)), "fixes", tally(without(relevant, candidate.findings)),
		"added", v.rules.added(from, candidate), "left", tally(v.rules.filter(candidate.findings)), "eol", candidate.eol, "scanned_at", phptime.ISO(now))
}

// Compare gives the stored comparison of the image with a candidate. fixed_ids also has the medium findings that do not count.
func (v *VersionScan) Compare(ref, digest, kind string, candidate *Candidate, now time.Time) *apiwrite.Map {
	return v.entry(ref, digest, kind, &v.current, candidate, v.rules.filter(v.current.findings), v.rules.withAllMediums().filter(v.current.findings), now)
}

// Origin has the findings of the image that come from its base image.
type Origin struct{ findings []finding }

// FromBase is nil when a cut result cannot tell what comes from the base image.
func (v *VersionScan) FromBase(base *Candidate) *Origin {
	if base.Truncated {
		return nil
	}
	set := keys(base.findings)
	return &Origin{slices.DeleteFunc(v.rules.withAllMediums().filter(v.current.findings), func(f finding) bool { return !f.in(set) })}
}

// Fields gives attributable and attributable_ids.
func (o *Origin) Fields() (count any, list []any) {
	if o == nil {
		return nil, []any{}
	}
	return int64(len(o.findings)), phpvalue.AnyList(ids(o.findings))
}

// CompareBase compares the base image with a newer one, for the findings that come from it.
func (v *VersionScan) CompareBase(ref, digest string, base, candidate *Candidate, origin *Origin, now time.Time) *apiwrite.Map {
	var findings []finding
	if origin != nil {
		findings = origin.findings
	}
	return v.entry(ref, digest, "line", base, candidate, findings, findings, now)
}
