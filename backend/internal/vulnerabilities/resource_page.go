package vulnerabilities

import (
	"cmp"
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"errors"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/sqltext"
)

// pageStates are the fix states of the findings list.
var pageStates = []string{"fixed", "no_fix"}

func severityRank(severity string) int { return len(Severities) - slices.Index(Severities, severity) }

// ResourcePage has the findings of the images that a resource runs (App\Services\ImageScan\ResourceFindings).
type ResourcePage struct {
	// Off is why Coolify does not scan the resource: "server", "application" or "".
	Off string
	// Server is the server whose rules apply. It is nil when it is gone.
	Server *PageServer
	// Owners are the applications and databases of a service, else the resource itself.
	Owners []*Owner

	l     *loader
	r     *resource
	rules map[*owner]relevance
	scans []*scan
	more  map[int64]scanDetail
	rows  []*FindingRow
}

// PageServer is a server that the page names or links to.
type PageServer struct {
	Team       int64
	UUID, Name string
	// Moved reports a server that another Coolify instance manages.
	Moved bool
}

// scanDetail are the fields of a scan that only the page shows.
type scanDetail struct {
	digest string
	server *PageServer
}

// FindingRow is one finding of a current scan.
type FindingRow struct {
	Key string
	HostFinding
	State, Image, Owner string
	Base                *string // The base image that has the finding too.
	Ignore              *RowIgnore
	// NeverAllowed and PackageNeverAllowed tell whether an ignore of the finding, or of its package, can last forever.
	NeverAllowed, PackageNeverAllowed bool

	finding finding
}

func (f finding) public() HostFinding {
	return HostFinding{ID: f.id, DisplayID: f.displayID, Package: f.pkg, Version: f.version, Type: f.kind, Severity: f.severity, Title: f.title, Summary: f.summary,
		Aliases: f.aliases, FixedIn: f.fixedIn, KEV: f.kev, Signal: f.signal(), EPSS: f.epss, CVSS: f.cvss}
}

func (f finding) mustExpire() bool { return f.signal() != "" && !f.isCPEMatch() }

// LoadResourcePage is nil when the resource is gone. kind is application, database or service. It loads the current scans also
// when the scan is off, because an ignore counts them again.
func LoadResourcePage(u *apiwrite.Unit, team int64, kind, uuid string) (*ResourcePage, error) {
	l := newLoader(u)
	l.team = team
	found, err := l.resources(kind, uuid)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	p := &ResourcePage{l: l, r: found[0], Off: found[0].off(), rules: map[*owner]relevance{}, more: map[int64]scanDetail{}}
	if err := l.parts([]*resource{p.r}); err != nil {
		return nil, err
	}
	for _, o := range p.r.owners {
		if err := l.current(o); err != nil {
			return nil, err
		}
		p.scans = append(p.scans, o.scans...)
		public, err := l.public(p.r, o)
		if err != nil {
			return nil, err
		}
		p.Owners = append(p.Owners, public)
	}
	if p.Server, err = p.server("s.id=$1", p.r.server); err != nil {
		return nil, err
	}
	for _, s := range p.scans {
		if err := p.loadDetail(s); err != nil {
			return nil, err
		}
	}
	return p, nil
}

const moved = `COALESCE(s.server_metadata::jsonb #>> '{transfer,status}','')='transferred'`

func (p *ResourcePage) server(where sqltext.SQL, arg any) (*PageServer, error) {
	rows, err := p.l.tx.QueryContext(p.l.ctx, "SELECT s.team_id,s.uuid,s.name,"+moved+" FROM servers s WHERE s.deleted_at IS NULL AND "+where, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}
	var s PageServer
	return &s, rows.Scan(&s.Team, &s.UUID, &s.Name, &s.Moved)
}

func (p *ResourcePage) loadDetail(s *scan) error {
	var d scanDetail
	var err error
	if err = p.l.tx.QueryRowContext(p.l.ctx, "SELECT COALESCE(NULLIF(NULLIF(repo_digest,''),'0'),image_id,'') FROM image_scans WHERE id=$1", s.id).Scan(&d.digest); err != nil {
		return err
	}
	d.server, err = p.server("s.id=(SELECT server_id FROM image_scans WHERE id=$1)", s.id)
	p.more[s.id] = d
	return err
}

func (p *ResourcePage) rulesFor(o *owner) (relevance, error) {
	if rules, known := p.rules[o]; known {
		return rules, nil
	}
	rules, err := p.l.relevance(p.r, o)
	p.rules[o] = rules
	return rules, err
}

// HasScans tells whether an image has a current result.
func (p *ResourcePage) HasScans() bool { return len(p.scans) > 0 }

// Truncated tells whether the report of an image was too large.
func (p *ResourcePage) Truncated() bool { return slices.ContainsFunc(p.scans, (*scan).truncated) }

// Images are the images with a current result.
func (p *ResourcePage) Images() []string {
	images := []string{}
	for _, s := range p.scans {
		if !slices.Contains(images, s.imageRef) {
			images = append(images, s.imageRef)
		}
	}
	return images
}

// Rows is ResourceFindings::findingRows().
func (p *ResourcePage) Rows() ([]*FindingRow, error) {
	if p.rows != nil {
		return p.rows, nil
	}
	p.rows = []*FindingRow{}
	signalIDs, signalPackages := map[[2]string]bool{}, map[[2]string]bool{}
	for _, s := range p.scans {
		rules, err := p.rulesFor(s.owner)
		if err != nil {
			return nil, err
		}
		actions, err := p.l.scanActions(s, rules)
		if err != nil {
			return nil, err
		}
		inBase := s.sharedWithBase()
		for i, f := range s.findings {
			row := &FindingRow{Key: s.uuid + "-" + apiwrite.String(int64(i)), HostFinding: f.public(), State: actions.state(f), Image: s.imageRef, Owner: s.owner.uuid, finding: f}
			if hits(f.ids(), inBase) {
				row.Base = s.baseImage
			}
			if ignore := rules.ignored(f); ignore != nil {
				row.Ignore = &RowIgnore{ignore.reason, ignore.expires}
			}
			if f.mustExpire() {
				for _, name := range f.names() {
					signalIDs[[2]string{row.Owner, strings.ToLower(name)}] = true
				}
				signalPackages[[2]string{row.Owner, f.pkg}] = true
			}
			p.rows = append(p.rows, row)
		}
	}
	for _, row := range p.rows {
		row.NeverAllowed = !signalIDs[[2]string{row.Owner, strings.ToLower(row.ID)}]
		row.PackageNeverAllowed = !signalPackages[[2]string{row.Owner, row.Package}]
	}
	return p.rows, nil
}

// sharedWithBase are the IDs that the base image of the last base check has too.
func (s *scan) sharedWithBase() map[string]bool {
	from, base := phpvalue.OrEmpty(s.baseImage), get(s.candidates, "base")
	if !phpvalue.Filled(from) || get(base, "image") != any(from) {
		return nil
	}
	return idSet(get(base, "attributable_ids"))
}

// RowFilter are the filters of the findings list.
type RowFilter struct {
	Severities, Images []string
	Search             string
}

func (f RowFilter) Any() bool {
	return len(f.Severities) > 0 || len(f.Images) > 0 || phpvalue.Trim(f.Search) != ""
}

func (f RowFilter) keeps(row *FindingRow) bool {
	if len(f.Severities) > 0 && !slices.Contains(f.Severities, row.Level()) || len(f.Images) > 0 && !slices.Contains(f.Images, row.Image) {
		return false
	}
	text := strings.Join(slices.Concat([]string{row.ID}, row.Aliases, []string{row.Package, row.Version}), " ")
	return strings.Contains(strings.ToLower(text), strings.ToLower(phpvalue.Trim(f.Search)))
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

// Shown is ResourceFindings::shownRows(): the ignored findings, or the ones with the fix state, worst first.
func (p *ResourcePage) Shown(state string, ignored bool, filter RowFilter) ([]*FindingRow, error) {
	rows, err := p.Rows()
	if err != nil {
		return nil, err
	}
	shown := []*FindingRow{}
	for _, row := range rows {
		if (row.Ignore != nil) == ignored && (ignored || row.State == state) && filter.keeps(row) {
			shown = append(shown, row)
		}
	}
	risk := func(row *FindingRow) float64 {
		if row.finding.risk == nil {
			return 0
		}
		return *row.finding.risk
	}
	slices.SortStableFunc(shown, func(a, b *FindingRow) int {
		return cmp.Or(compareBool(b.KEV, a.KEV), severityRank(b.Level())-severityRank(a.Level()), cmp.Compare(risk(b), risk(a)))
	})
	return shown, nil
}

// Counts gives the findings that are not ignored: all of them, and the ones that pass the filter by fix state.
func (p *ResourcePage) Counts(filter RowFilter) (active, ignored int, byState map[string]int, err error) {
	rows, err := p.Rows()
	byState = map[string]int{}
	for _, state := range pageStates {
		byState[state] = 0
	}
	for _, row := range rows {
		if row.Ignore != nil {
			ignored++
			continue
		}
		active++
		if filter.keeps(row) {
			byState[row.State]++
		}
	}
	return active, ignored, byState, err
}

// PackageGroup has the findings of one version of a package in an image.
type PackageGroup struct {
	Key, Package, Version, Image, Owner, Severity string
	Fixed                                         *string // The highest version with a fix.
	KEV, NeverAllowed                             bool
	Rows                                          []*FindingRow
}

// GroupByPackage is ResourceFindings::packageGroups(), worst first. natural is strnatcmp().
func GroupByPackage(rows []*FindingRow, natural func(a, b string) int) []*PackageGroup {
	groups, byKey := []*PackageGroup{}, map[string]*PackageGroup{}
	for _, row := range rows {
		sum := md5.Sum([]byte(strings.Join([]string{row.Owner, row.Image, row.Package, row.Version}, "\x00")))
		key := hex.EncodeToString(sum[:])
		g := byKey[key]
		if g == nil {
			g = &PackageGroup{Key: key, Package: row.Package, Version: row.Version, Image: row.Image, Owner: row.Owner, Severity: "unknown", NeverAllowed: row.PackageNeverAllowed}
			groups, byKey[key] = append(groups, g), g
		}
		g.Rows, g.KEV = append(g.Rows, row), g.KEV || row.KEV
		if severityRank(row.Level()) > severityRank(g.Severity) {
			g.Severity = row.Level()
		}
		if fix := row.FixedIn; fix != nil && *fix != "" && (g.Fixed == nil || cmp.Or(phpvalue.CompareVersions(*fix, *g.Fixed), natural(*fix, *g.Fixed)) > 0) {
			g.Fixed = fix
		}
	}
	slices.SortStableFunc(groups, func(a, b *PackageGroup) int {
		return cmp.Or(compareBool(b.KEV, a.KEV), severityRank(b.Severity)-severityRank(a.Severity), len(b.Rows)-len(a.Rows), phpvalue.Compare(a.Package, b.Package))
	})
	return groups
}

// Matching are the findings of an owner that an ignore would cover. target is an ID, or the name of a package.
// mustExpire tells whether attackers use one of them.
func (p *ResourcePage) Matching(o *Owner, isPackage bool, target string) (count int, mustExpire bool) {
	if !isPackage {
		target = strings.ToLower(target)
	}
	for _, s := range p.scans {
		if s.owner.id != o.ID || s.owner.model != o.Model {
			continue
		}
		for _, f := range s.findings {
			matches := f.pkg == target
			if !isPackage {
				matches = slices.ContainsFunc(f.names(), func(name string) bool { return strings.ToLower(name) == target })
			}
			if matches {
				count, mustExpire = count+1, mustExpire || f.mustExpire()
			}
		}
	}
	return count, mustExpire
}

// currentImage is ResourceScans::currentImageRef(): the image that an application runs now, or "" when Coolify cannot tell.
func (p *ResourcePage) currentImage() (string, error) {
	app := p.r.app
	if app.buildPack == "dockercompose" {
		return "", nil
	}
	name := app.imageName
	if !apiwrite.Bool(name) {
		name = p.r.uuid
	}
	var dockerfile, commit string
	if err := p.l.tx.QueryRowContext(p.l.ctx, `SELECT COALESCE(a.dockerfile,''),COALESCE((SELECT q.commit FROM application_deployment_queues q
 WHERE q.application_id=a.id::text AND q.pull_request_id=0 AND q.status='finished' ORDER BY q.id DESC LIMIT 1),'') FROM applications a WHERE a.id=$1`, p.r.id).Scan(&dockerfile, &commit); err != nil {
		return "", err
	}
	ref := ""
	switch commit = usableCommit(commit); {
	case app.buildPack == "dockerimage":
		ref = app.registryImage()
	case phpvalue.Filled(dockerfile):
		ref = name + ":latest"
	case commit != "":
		tag := []rune(commit)
		ref = name + ":" + string(tag[:min(len(tag), 128)])
	}
	if _, err := parseImage(ref); err != nil {
		return "", nil
	}
	return ref, nil
}

// ApplicationImages is ResourceFindings::applicationImageRefs(): the images that a scan of the application checks.
func (p *ResourcePage) ApplicationImages() ([]string, error) {
	current, err := p.currentImage()
	if err != nil || current != "" {
		return []string{current}, err
	}
	return slices.DeleteFunc(p.Images(), func(ref string) bool { return !apiwrite.Bool(ref) }), nil
}

// ImagePackages are the packages of one current scan.
type ImagePackages struct {
	Scan, Image string
	Truncated   bool
	List        []any
}

// Packages gives the packages of the current scans that have a package list.
func (p *ResourcePage) Packages() ([]ImagePackages, error) {
	list := []ImagePackages{}
	for _, s := range p.scans {
		i := ImagePackages{Scan: s.uuid, Image: s.imageRef}
		var raw []byte
		var truncated sql.NullBool
		var found bool
		err := p.l.tx.QueryRowContext(p.l.ctx, `SELECT b.id IS NOT NULL,b.packages,b.packages_truncated FROM image_scans i LEFT JOIN image_sboms b ON b.id=i.image_sbom_id
 WHERE i.id=$1 AND i.image_sbom_id IS NOT NULL`, s.id).Scan(&found, &raw, &truncated)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if i.Truncated = truncated.Bool; found {
			packages, err := decode(raw)
			if err != nil {
				return nil, err
			}
			i.List = phpvalue.ArrayItems(packages)
		}
		list = append(list, i)
	}
	return list, nil
}

// KnownError tells whether a code is one of ImageScanErrorCode.
func KnownError(code string) bool {
	return slices.Contains([]string{"disk_space", "db_too_old", "db_missing", "timeout", "out_of_memory", "lock_busy", "registry_auth", "build_server_off", "scanning_off",
		"custom_command", "image_missing", "pull_failed", "truncated", "no_package_database", "unknown"}, code)
}

// Exported are the rows of a findings list for an export.
func Exported(rows []*FindingRow) []ExportRow {
	var list []ExportRow
	for _, row := range rows {
		list = append(list, ExportRow{row.HostFinding, row.ID, row.Image, row.State, row.Ignore})
	}
	return list
}
