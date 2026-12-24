package imagescan

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apivulnerabilities"
	"app/internal/apiwrite"
	"app/internal/remote"
)

const (
	keptScans      = 5
	unusedSBOMDays = 30
	maxSBOMDeletes = 500
	maxCommitTag   = 128
)

// Running is an image that a container of a resource runs now.
type Running struct {
	Target
	Image string
}

// CleanUp deletes old results and SBOMs under the lock, so that a new scan keeps its rows and its SBOM. A busy lock skips it.
// scanner is the one of the job, because its run removes its own container.
func (i *Images) CleanUp(ctx context.Context, scanner *Scanner, running []Running) error {
	release, ok, err := i.Lock(ctx)
	if err != nil || !ok {
		return err
	}
	defer release()
	if err := i.deleteOldScans(ctx, running); err != nil {
		return err
	}
	return i.deleteUnusedSBOMs(ctx, scanner)
}

type storedScan struct {
	id, pullRequest int64
	image, ref      string
	deployment      sql.NullInt64
}

func (i *Images) deleteOldScans(ctx context.Context, running []Running) error {
	owners, err := collect(ctx, i.DB, func(rows *sql.Rows) (o apivulnerabilities.Owner, err error) {
		err = rows.Scan(&o.Model, &o.ID)
		o.Model = strings.TrimPrefix(o.Model, `App\Models\`)
		return o, err
	}, "SELECT DISTINCT resource_type,resource_id FROM image_scans WHERE server_id=$1", i.Server.ID)
	if err != nil {
		return err
	}
	for _, owner := range owners {
		scans, err := collect(ctx, i.DB, func(rows *sql.Rows) (s storedScan, err error) {
			err = rows.Scan(&s.id, &s.image, &s.ref, &s.deployment, &s.pullRequest)
			return s, err
		}, `SELECT i.id,i.image_id,COALESCE(i.image_ref,''),i.deployment_queue_id,COALESCE(q.pull_request_id,0) FROM image_scans i LEFT JOIN application_deployment_queues q ON q.id=i.deployment_queue_id
 WHERE i.server_id=$1 AND i.resource_type=$2 AND i.resource_id=$3 ORDER BY COALESCE(i.scanned_at,i.updated_at) DESC,i.id DESC`, i.Server.ID, owner.Morph(), owner.ID)
		if err != nil {
			return err
		}
		images, refs := []string{}, []string{}
		for _, r := range running {
			if r.Owner.Key() == owner.Key() {
				images, refs = append(images, r.Image), append(refs, r.Ref)
			}
		}
		var app *rollbackImages
		if owner.Model == "Application" {
			if app, err = i.rollbackImages(ctx, owner.ID, refs); err != nil {
				return err
			}
		}
		var old []int64
		for n, s := range scans {
			if !slices.Contains(images, s.image) && (app.isGonePreview(s) || n >= keptScans && !app.keeps(s)) {
				old = append(old, s.id)
			}
		}
		if len(old) == 0 {
			continue
		}
		if _, err := i.DB.ExecContext(ctx, "DELETE FROM image_scans WHERE server_id=$1 AND id=ANY($2)", i.Server.ID, old); err != nil {
			return err
		}
	}
	return nil
}

// rollbackImages are the images that the Docker cleanup keeps for rollbacks, and the previews of an application.
type rollbackImages struct {
	repository  string
	deployments []int64
	refs        []string
	previews    []int64
}

func (i *Images) rollbackImages(ctx context.Context, application int64, running []string) (*rollbackImages, error) {
	r := &rollbackImages{}
	var keep int64
	err := i.DB.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(NULLIF(a.docker_registry_image_name,''),'0'),a.uuid),
 CASE WHEN (SELECT bool_or(disable_application_image_retention) FROM server_settings WHERE server_id=$2) THEN 0 ELSE GREATEST(0,COALESCE((SELECT max(docker_images_to_keep) FROM application_settings WHERE application_id=a.id),2)) END
 FROM applications a WHERE a.id=$1`, application, i.Server.ID).Scan(&r.repository, &keep)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	number := func(rows *sql.Rows) (n int64, err error) { return n, rows.Scan(&n) }
	if r.previews, err = collect(ctx, i.DB, number, "SELECT pull_request_id FROM application_previews WHERE application_id=$1 AND deleted_at IS NULL", application); err != nil || keep == 0 {
		return r, err
	}
	type deployment struct {
		id     int64
		commit string
	}
	deployments, err := collect(ctx, i.DB, func(rows *sql.Rows) (d deployment, err error) { return d, rows.Scan(&d.id, &d.commit) },
		`SELECT id,COALESCE(commit,'') FROM application_deployment_queues WHERE application_id=$1 AND pull_request_id=0 AND status='finished' ORDER BY created_at DESC,id DESC`, strconv.FormatInt(application, 10))
	if err != nil {
		return nil, err
	}
	kept := map[string]bool{}
	for _, d := range deployments {
		ref := r.repository + ":" + d.commit[:min(len(d.commit), maxCommitTag)]
		if strings.TrimSpace(d.commit) != "" && !kept[d.commit] && int64(len(kept)) < keep && !slices.Contains(running, ref) {
			kept[d.commit] = true
			r.refs = append(r.refs, ref)
		}
	}
	for _, d := range deployments {
		if kept[d.commit] {
			r.deployments = append(r.deployments, d.id)
		}
	}
	return r, nil
}

func (r *rollbackImages) keeps(s storedScan) bool {
	return r != nil && (s.deployment.Valid && slices.Contains(r.deployments, s.deployment.Int64) || slices.Contains(r.refs, s.ref))
}

// isGonePreview finds the pull request of a scan by its deployment, or by the tag {image}:pr-{number}-{commit}.
func (r *rollbackImages) isGonePreview(s storedScan) bool {
	if r == nil {
		return false
	}
	if s.pullRequest <= 0 {
		tag, ok := strings.CutPrefix(s.ref, r.repository+":pr-")
		number, _, found := strings.Cut(tag, "-")
		if !ok || !found || !digits.MatchString(number) {
			return false
		}
		s.pullRequest, _ = strconv.ParseInt(number, 10, 64)
	}
	return !slices.Contains(r.previews, s.pullRequest)
}

var digits = regexp.MustCompile(`^[0-9]+$`)

// deleteUnusedSBOMs deletes the files first, so that no file stays without a row.
func (i *Images) deleteUnusedSBOMs(ctx context.Context, scanner *Scanner) error {
	const unused = " AND NOT EXISTS(SELECT 1 FROM image_scans i WHERE i.image_sbom_id=image_sboms.id)"
	type sbom struct {
		id    int64
		image string
	}
	sboms, err := collect(ctx, i.DB, func(rows *sql.Rows) (s sbom, err error) { return s, rows.Scan(&s.id, &s.image) },
		"SELECT id,image_id FROM image_sboms WHERE server_id=$1 AND last_used_at<$2"+unused+" ORDER BY id LIMIT "+strconv.Itoa(maxSBOMDeletes),
		i.Server.ID, i.Now().UTC().AddDate(0, 0, -unusedSBOMDays).Format(time.DateTime))
	if err != nil {
		return err
	}
	var ids []int64
	var paths []string
	for _, s := range sboms {
		if validImageID.MatchString(s.image) {
			ids, paths = append(ids, s.id), append(paths, sbomDir+"/"+localImage{id: s.image}.hex()+".json")
		}
	}
	if len(ids) == 0 {
		return nil
	}
	output, err := scanner.execute(ctx, []string{scanner.removeContainer(), shell("rm -f " + quoteAll("", paths) + `; echo "` + marker + ` sbom-delete $?"`)}, shortStep)
	if err != nil || !parse(output).succeeded("sbom-delete") {
		return err
	}
	_, err = i.DB.ExecContext(ctx, "DELETE FROM image_sboms WHERE server_id=$1 AND id=ANY($2)"+unused, i.Server.ID, ids)
	return err
}

func collect[T any](ctx context.Context, db *sql.DB, scan func(*sql.Rows) (T, error), query string, args ...any) (list []T, err error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, item)
	}
	return list, rows.Err()
}

// Container is a running container.
type Container struct {
	Image, Ref string
	Labels     *apiwrite.Map
}

// Containers lists the running containers. ok is false when Docker did not answer. A list that is too long is cut.
func (s *Scanner) Containers(ctx context.Context) (list []Container, cut, ok bool, err error) {
	format := remote.Quote(`{"id":{{json .Image}},"ref":{{json .Config.Image}},"labels":{{json .Config.Labels}}}`)
	output, err := s.execute(ctx, []string{s.removeContainer(), shell(`ids=$(docker ps -q --no-trunc 2>/dev/null); rc=$?; echo "` + marker + ` containers $rc"; echo ` + payloadStart +
		`; if [ -n "$ids" ]; then docker inspect --format ` + format + ` $ids 2>/dev/null | head -c ` + strconv.Itoa(outputLimit+1) + "; fi")}, shortStep)
	r := parse(output)
	if err != nil || !r.succeeded("containers") {
		return nil, false, false, err
	}
	text, cut := r.lines("containers")
	for line := range strings.SplitSeq(text, "\n") {
		value, _ := apiwrite.Decode([]byte(strings.TrimSpace(line)))
		row, _ := value.(*apiwrite.Map)
		if id, _ := row.Get("id").(string); validImageID.MatchString(id) {
			ref, _ := row.Get("ref").(string)
			labels, _ := row.Get("labels").(*apiwrite.Map)
			list = append(list, Container{id, cmp.Or(ref, id), labels})
		}
	}
	return list, cut, true, nil
}

// UpdateDatabase runs under the lock, so that no scan reads the database while it changes. A failure keeps the last database.
func (p Preparation) UpdateDatabase(ctx context.Context) (ok bool, err error) {
	release, ok, err := p.Lock(ctx)
	if err != nil || !ok {
		return false, err
	}
	defer release()
	output, err := p.execute(ctx, p.dbUpdate(), updateStep)
	if err == nil && parse(output).succeeded("db-update") {
		err = p.storeDetails(ctx)
	}
	return true, err
}

// KeepState keeps the state of a server with few updates, so that its page does not ask to prepare the scanner again.
func (p Preparation) KeepState(ctx context.Context) error {
	key := PrepareKey(p.Server.ID)
	if state, _, err := p.Cache.Get(ctx, key); err != nil || state != "ready" {
		return err
	}
	built, ok, err := p.Cache.Get(ctx, key+":built-at")
	if ok && err == nil {
		err = p.Cache.Put(ctx, key+":built-at", built, week)
	}
	return cmp.Or(err, p.Cache.Put(ctx, key, "ready", week))
}
