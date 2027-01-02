package vulnerabilities

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/phpvalue"
	"app/internal/sqltext"
)

func newLoader(u *apiwrite.Unit) *loader {
	return &loader{ctx: u.Ctx, tx: u.Tx, crypt: u.Crypt, now: u.Now()}
}

// Owner is an application, a database or a part of a service that has its own scans.
type Owner struct {
	Model      string // The class below App\Models.
	ID, Team   int64
	UUID, Name string
	// Image is the configured image of a database or a part of a service.
	Image string
	// Target reports an image that a scan without a deployment covers.
	Target bool
	// Server is the main server, whose rules apply.
	Server sql.NullInt64
	// Off reports an application with its own scan turned off.
	Off  bool
	Page Page
}

// Page is the resource with a page: the service of a part, else the owner itself.
type Page struct{ Kind, Project, Environment, UUID, Name string }

// Path is the path of its vulnerabilities page.
func (p Page) Path() string {
	return "/project/" + p.Project + "/environment/" + p.Environment + "/" + p.Kind + "/" + p.UUID + "/vulnerabilities"
}

// Morph is getMorphClass().
func (o *Owner) Morph() string { return morph + o.Model }

// Key ends the cache keys of the owner.
func (o *Owner) Key() string { return fmt.Sprint(o.Morph(), ":", o.ID) }

func (l *loader) public(r *resource, o *owner) (*Owner, error) {
	image, err := l.configuredImage(o)
	return &Owner{Model: o.model, ID: o.id, Team: r.team, UUID: o.uuid, Name: o.name, Image: image, Target: o.isTarget(), Server: r.server,
		Off: o.app != nil && !o.app.scanned, Page: Page{r.kind, r.project, r.environment, r.uuid, r.name}}, err
}

// page finds the resource with a page: the service of a part, else the resource itself. It is nil when one of them is gone.
func (l *loader) page(model string, id int64) (*resource, error) {
	parent, parentID := strings.TrimPrefix(model, morph), id
	if table := map[string]sqltext.SQL{"ServiceApplication": "service_applications", "ServiceDatabase": "service_databases"}[parent]; table != "" {
		err := l.tx.QueryRowContext(l.ctx, "SELECT service_id FROM "+table+" WHERE id=$1 AND deleted_at IS NULL", id).Scan(&parentID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		} else if err != nil {
			return nil, err
		}
		parent = "Service"
	}
	for _, m := range resourceModels {
		if m.model != parent {
			continue
		}
		found, err := l.find(m, "r.id=$1", parentID)
		if err != nil || len(found) == 0 {
			return nil, err
		}
		return found[0], nil
	}
	return nil, nil
}

// owner finds a scan owner. It is nil when the owner or its service is gone.
func (l *loader) owner(model string, id int64) (*resource, *owner, error) {
	r, err := l.page(model, id)
	if r == nil || err != nil {
		return nil, nil, err
	}
	l.team = r.team
	if err := l.parts([]*resource{r}); err != nil {
		return nil, nil, err
	}
	for _, o := range r.owners {
		if o.id == id && o.model == strings.TrimPrefix(model, morph) {
			return r, o, nil
		}
	}
	return nil, nil, nil
}

// PageName is the name of the resource with the page of an owner, or nil when it is gone.
func PageName(u *apiwrite.Unit, model string, id int64) (any, error) {
	r, err := newLoader(u).page(model, id)
	if r == nil || err != nil {
		return nil, err
	}
	return r.name, nil
}

// LoadOwner is nil when the owner is gone or has no team.
func LoadOwner(u *apiwrite.Unit, model string, id int64) (*Owner, error) {
	l := newLoader(u)
	r, o, err := l.owner(model, id)
	if o == nil || err != nil {
		return nil, err
	}
	return l.public(r, o)
}

// LoadOwners is ResourceScans::owners(): the parts of a service, applications first, or the resource itself.
func LoadOwners(u *apiwrite.Unit, model string, id int64) ([]*Owner, error) {
	l := newLoader(u)
	var owners []*Owner
	for _, m := range resourceModels {
		if m.model != model {
			continue
		}
		found, err := l.find(m, "r.id=$1", id)
		if err != nil {
			return nil, err
		}
		if err := l.parts(found); err != nil {
			return nil, err
		}
		for _, r := range found {
			for _, o := range r.owners {
				owner, err := l.public(r, o)
				if err != nil {
					return nil, err
				}
				owners = append(owners, owner)
			}
		}
	}
	return owners, nil
}

// ComposeImageCount is count(ResourceScans::composeServiceNames()): the different images of a Compose application.
func ComposeImageCount(u *apiwrite.Unit, application int64) (int, error) {
	l := newLoader(u)
	_, o, err := l.owner("Application", application)
	if o == nil || err != nil || !o.isCompose() {
		return 0, err
	}
	refs, err := l.composeImages(o)
	names := map[string]bool{}
	for _, ref := range refs {
		names[bareName(ref)] = true
	}
	return len(names), err
}

// scan reads one completed scan with its owner. It is nil when one of them is gone.
func (l *loader) scan(id int64) (*resource, *scan, error) {
	var model string
	var ownerID int64
	err := l.tx.QueryRowContext(l.ctx, `SELECT resource_type,resource_id FROM image_scans WHERE id=$1 AND status='completed'`, id).Scan(&model, &ownerID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	} else if err != nil {
		return nil, nil, err
	}
	r, o, err := l.owner(model, ownerID)
	if o == nil || err != nil {
		return nil, nil, err
	}
	s, _, err := readScan(l.tx.QueryRowContext(l.ctx, scanColumns+scanDetails+" FROM image_scans i"+scanJoins+" WHERE i.id=$1", id))
	if err != nil {
		return nil, nil, err
	}
	s.owner = o
	return r, s, nil
}

// StoreStatus writes the security status of a completed scan into its summary, after its findings or its deployment
// changed. count also counts the ignored findings again.
func StoreStatus(u *apiwrite.Unit, scan int64, count bool) error {
	l := newLoader(u)
	r, s, err := l.scan(scan)
	if s == nil || err != nil {
		return err
	}
	rules, err := l.relevance(r, s.owner)
	if err != nil {
		return err
	}
	return l.refresh(u, s, rules, count)
}

// RefreshTeam is refreshSummaries() for the current scans of every resource of a team, or of the ones with scans on a server.
func RefreshTeam(u *apiwrite.Unit, team int64, server *int64) error {
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT DISTINCT i.resource_type,i.resource_id FROM image_scans i JOIN servers s ON s.id=i.server_id
 WHERE s.team_id=$1 AND s.deleted_at IS NULL AND ($2::bigint IS NULL OR s.id=$2) ORDER BY 1,2`, team, server)
	if err != nil {
		return err
	}
	type key struct {
		model string
		id    int64
	}
	var keys []key
	for rows.Next() {
		var k key
		if err := rows.Scan(&k.model, &k.id); err != nil {
			rows.Close()
			return err
		}
		keys = append(keys, k)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, k := range keys {
		if err := refreshCurrent(u, k.model, k.id, &team); err != nil {
			return err
		}
	}
	return nil
}

// refreshCurrent refreshes the current scans of one owner, only when it is in the team.
func refreshCurrent(u *apiwrite.Unit, model string, id int64, team *int64) error {
	l := newLoader(u)
	r, o, err := l.owner(model, id)
	if o == nil || err != nil || team != nil && r.team != *team {
		return err
	}
	if err := l.current(o); err != nil {
		return err
	}
	return l.refreshOwner(u, r, o)
}

// EndedIgnores finds the ignores of a team that ended in the last two days: by their end date, or by the age after which
// an ignore no longer covers a problem that attackers use. refresh counts the findings of their resources again. It is
// nil when one of them is for the whole team.
func EndedIgnores(u *apiwrite.Unit, team int64) (found bool, refresh func(*apiwrite.Unit) error, err error) {
	now := u.Now().UTC()
	at := func(days int) string { return now.AddDate(0, 0, -days).Format(time.DateTime) }
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT DISTINCT COALESCE(resource_type,''),resource_id FROM image_scan_ignores WHERE team_id=$1 AND (expires_at<=$2 AND expires_at>$3
 OR created_at<=$4 AND created_at>$5 AND (expires_at IS NULL OR expires_at>$3)) ORDER BY 1,2`, team, at(0), at(2), at(signalIgnoreDays), at(signalIgnoreDays+2))
	if err != nil {
		return false, nil, err
	}
	defer rows.Close()
	type key struct {
		model string
		id    sql.NullInt64
	}
	var keys []key
	forTeam := false
	for rows.Next() {
		var k key
		if err := rows.Scan(&k.model, &k.id); err != nil {
			return false, nil, err
		}
		forTeam = forTeam || !k.id.Valid
		keys = append(keys, k)
	}
	if forTeam || len(keys) == 0 {
		return len(keys) > 0, nil, rows.Err()
	}
	return true, func(u *apiwrite.Unit) error {
		for _, k := range keys {
			if err := refreshCurrent(u, k.model, k.id.Int64, nil); err != nil {
				return err
			}
		}
		return nil
	}, rows.Err()
}

// current loads the current scans of one owner, also when its scan is off.
func (l *loader) current(o *owner) error {
	o.scans = nil
	return l.scans(o.model, []int64{o.id}, map[string]*owner{fmt.Sprint(o.model, ":", o.id): o}, true)
}

// BuildsImage is ScanImage::buildsImage(): the team builds the image, so only a new build changes it.
func BuildsImage(u *apiwrite.Unit, o *Owner, ref string) (bool, error) {
	if o.Model != "Application" {
		return false, nil
	}
	var pack, uuid, text string
	var byTeam sql.NullBool
	err := u.Tx.QueryRowContext(u.Ctx, `SELECT a.build_pack,a.uuid,COALESCE(NULLIF(NULLIF(a.docker_compose,''),'0'),a.docker_compose_raw,''),s.image_builds_by_team
 FROM applications a LEFT JOIN application_settings s ON s.application_id=a.id WHERE a.id=$1`, o.ID).Scan(&pack, &uuid, &text, &byTeam)
	switch {
	case err != nil:
		return false, err
	case pack == "dockercompose":
		return composeBuildsImage(uuid, text, ref), nil
	case pack != "dockerimage":
		return true, nil
	case byTeam.Valid:
		return byTeam.Bool, nil
	}
	image, err := parseImage(ref)
	return err != nil || !image.isOfficial(), nil
}

func (r imageRef) isOfficial() bool {
	name, official := strings.CutPrefix(r.name, "docker.io/library/")
	return official && name != "" && !strings.Contains(name, "/")
}

// composeBuildsImage reports an image with the name that Coolify gives a service with build, or one of a service with build.
func composeBuildsImage(uuid, text, ref string) bool {
	name := bareName(ref)
	if phpvalue.Filled(uuid) && strings.HasPrefix(name, strings.ToLower(uuid)+"_") {
		return true
	}
	document, err := compose.ParseDocument(text)
	if err != nil {
		return false
	}
	root, _ := any(document).(*php.Array)
	services, _ := root.Get("services").(*php.Array)
	for _, key := range services.Keys() {
		service, _ := services.Get(key).(*php.Array)
		if image, ok := service.Get("image").(string); ok && service.Get("build") != nil && image != "" && bareName(image) == name {
			return true
		}
	}
	return false
}
