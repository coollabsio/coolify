package webdata

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/backupstorage"
	"app/internal/inertia"
	"app/internal/live"
	"app/internal/outbound"
	"app/internal/remote"
	"app/internal/webauth"
	"app/internal/webresource"
)

const (
	serviceDatabase    = `App\Models\ServiceDatabase`
	serviceApplication = `App\Models\ServiceApplication`
	linkTime           = 15 * time.Minute // FileDownloadStorageService::LINK_TTL_MINUTES
)

// refused is a JSON answer of a download route.
type refused struct {
	status  int
	message string
}

func (r refused) Error() string { return r.message }

// unknownBackup is the answer for a backup that does not exist, and for one that the user cannot see. One answer for both
// does not tell which IDs exist.
var unknownBackup = refused{http.StatusNotFound, "Backup not found."}

// backupFile is a finished run of a schedule.
type backupFile struct {
	team      int64
	name      string
	onServer  bool
	server    int64 // 0 without a server
	kind      string
	storages  string // The table of its copies.
	execution int64
	primary   any // The main storage of the schedule.
	missing   string
}

// ownerOf gives the application, service or standalone database of a resource with storages or backups. A part of a stack
// belongs to its service or to its Compose application.
func ownerOf(u *apiwrite.Unit, class string, id any) (ownerClass string, ownerID int64, err error) {
	table := map[string]string{serviceDatabase: "service_databases", serviceApplication: "service_applications"}[class]
	if table == "" {
		return class, apiwrite.Int(id), nil
	}
	column := "NULL::bigint"
	if class == serviceDatabase {
		column = "application_id"
	}
	var service, application sql.NullInt64
	err = u.Tx.QueryRowContext(u.Ctx, "SELECT service_id,"+column+" FROM "+table+" WHERE id=$1 AND deleted_at IS NULL", id).Scan(&service, &application)
	if application.Int64 != 0 {
		return `App\Models\Application`, application.Int64, err
	}
	return `App\Models\Service`, service.Int64, err
}

// tableOf is the table of an application, service or standalone database, or "".
func tableOf(class string) string {
	for _, kind := range slices.Concat([]string{"application", "service"}, apiwrite.Databases) {
		if model := apiwrite.ModelOf(kind); model.Class == class {
			return model.Table
		}
	}
	return ""
}

// teamOf is $resource->team()->id. It is false for a resource outside an environment.
func teamOf(u *apiwrite.Unit, class string, id int64) (team int64, found bool, err error) {
	if class == `App\Models\StandalonePostgresql` && id == 0 {
		return 0, true, nil
	}
	table := tableOf(class)
	if table == "" {
		return 0, false, errors.New("no resource " + class)
	}
	err = u.Tx.QueryRowContext(u.Ctx, "SELECT p.team_id FROM "+table+" r JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id WHERE r.id=$1 AND r.deleted_at IS NULL", id).Scan(&team)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return team, err == nil, err
}

// serverOf is the server of an application, service or standalone database, or 0.
func serverOf(u *apiwrite.Unit, class string, id int64) (server int64, err error) {
	column := "d.server_id"
	if class == `App\Models\Service` {
		column = "coalesce(d.server_id,r.server_id)"
	}
	err = u.Tx.QueryRowContext(u.Ctx, "SELECT coalesce((SELECT s.id FROM "+tableOf(class)+` r LEFT JOIN (SELECT 'App\Models\StandaloneDocker' kind,id,server_id FROM standalone_dockers
 UNION ALL SELECT 'App\Models\SwarmDocker',id,server_id FROM swarm_dockers) d ON d.kind=r.destination_type AND d.id=r.destination_id JOIN servers s ON s.id=`+column+` AND s.deleted_at IS NULL WHERE r.id=$1),-1)`, id).Scan(&server)
	return server, err
}

// blocked is RequireTeamTwoFactor::blocks().
func blocked(c *webauth.Context, team int64) error {
	if member := c.User.Membership(team); member != nil && member.TwoFactorRequired && !c.User.TwoFactor && !c.User.ForcePasswordReset {
		return refused{http.StatusForbidden, "Your team requires two-factor authentication. Configure it to continue."}
	}
	return nil
}

// permits checks an ability on the owner of a backup. Its error is denied, or unknownBackup when the user cannot see the owner.
func permits(c *webauth.Context, u *apiwrite.Unit, class string, id int64, ability string, denied refused) error {
	allowed, err := can(c, u, class, id, ability)
	if err != nil || allowed {
		return err
	}
	if visible, err := can(c, u, class, id, "view"); err != nil || visible {
		return cmp.Or(err, error(denied))
	}
	return unknownBackup
}

// can checks an ability on the application, service or standalone database.
func can(c *webauth.Context, u *apiwrite.Unit, class string, id int64, ability string) (bool, error) {
	if class == `App\Models\StandalonePostgresql` && id == 0 {
		return c.User.InstanceAdmin(), nil // DatabasePolicy::allows() for coolify-db.
	}
	p, err := webresource.OpenModel(c, u, class, id)
	if _, denied := errors.AsType[*webauth.Abort](err); denied {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return p.Can(ability)
}

func databaseBackup(c *webauth.Context, u *apiwrite.Unit, id int64) (*backupFile, error) {
	var file sql.NullString
	var class, database string
	var gone, noLocal, toS3 sql.NullBool
	var primary sql.NullInt64
	err := u.Tx.QueryRowContext(u.Ctx, `SELECT x.filename,x.local_storage_deleted,b.database_type,b.database_id,b.disable_local_backup,b.save_s3,b.s3_storage_id
 FROM scheduled_database_backup_executions x JOIN scheduled_database_backups b ON b.id=x.scheduled_database_backup_id WHERE x.id=$1`, id).
		Scan(&file, &gone, &class, &database, &noLocal, &toS3, &primary)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, unknownBackup
	}
	if err != nil {
		return nil, err
	}
	owner, ownerID, err := ownerOf(u, class, database)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, unknownBackup
	}
	if err != nil {
		return nil, err
	}
	team, found, err := teamOf(u, owner, ownerID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, unknownBackup
	}
	if err := blocked(c, team); err != nil {
		return nil, err
	}
	denied := refused{http.StatusForbidden, "You need write access on this database to download its backups."}
	if err := permits(c, u, owner, ownerID, "manageBackups", denied); err != nil {
		return nil, err
	}
	b := &backupFile{team: team, name: file.String, kind: "application/octet-stream", storages: "database_backup_s3_replicas", execution: id, primary: primary.Int64,
		onServer: !gone.Bool && strings.TrimSpace(file.String) != "", missing: "Backup not found locally on the server."}
	if noLocal.Bool && toS3.Bool {
		b.missing = "Backup not available locally, but available on S3."
	}
	if !b.onServer {
		return b, nil
	}
	if class == serviceDatabase && owner == `App\Models\Application` {
		// PHP reads the server of the service, which this database does not have.
		return nil, errors.New("PHP cannot download a local backup of a Compose application")
	}
	b.server, err = serverOf(u, owner, ownerID)
	return b, err
}

func volumeBackup(c *webauth.Context, u *apiwrite.Unit, id int64) (*backupFile, error) {
	var file, kind sql.NullString
	var gone sql.NullBool
	var team, target, primary sql.NullInt64
	err := u.Tx.QueryRowContext(u.Ctx, `SELECT x.filename,x.local_storage_deleted,b.team_id,b.backupable_type,b.backupable_id,x.s3_storage_id
 FROM scheduled_volume_backup_executions x JOIN scheduled_volume_backups b ON b.id=x.scheduled_volume_backup_id WHERE x.id=$1`, id).
		Scan(&file, &gone, &team, &kind, &target, &primary)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, unknownBackup
	}
	if err != nil {
		return nil, err
	}
	if c.User.Membership(team.Int64) == nil || !team.Valid {
		return nil, unknownBackup
	}
	if err := blocked(c, team.Int64); err != nil {
		return nil, err
	}
	denied := refused{http.StatusForbidden, "You need write access on this resource to download its backups."}
	table := map[string]string{`App\Models\LocalPersistentVolume`: "local_persistent_volumes", `App\Models\LocalFileVolume`: "local_file_volumes"}[kind.String]
	if table == "" {
		return nil, denied
	}
	var class sql.NullString
	var resource sql.NullInt64
	err = u.Tx.QueryRowContext(u.Ctx, "SELECT resource_type,resource_id FROM "+table+" WHERE id=$1", target.Int64).Scan(&class, &resource)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (!class.Valid || !resource.Valid) {
		return nil, denied
	}
	if err != nil {
		return nil, err
	}
	owner, ownerID, err := ownerOf(u, class.String, resource.Int64)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, denied
	}
	if err != nil {
		return nil, err
	}
	if err := permits(c, u, owner, ownerID, "update", denied); err != nil {
		return nil, err
	}
	b := &backupFile{team: team.Int64, name: file.String, kind: "application/gzip", storages: "volume_backup_s3_replicas", execution: id, primary: primary.Int64,
		missing: "Backup not found locally on the server."}
	if strings.TrimSpace(b.name) == "" {
		return nil, refused{http.StatusNotFound, b.missing}
	}
	if gone.Bool {
		return b, nil
	}
	b.server, err = serverOf(u, owner, ownerID)
	if b.onServer = b.server >= 0; !b.onServer {
		b.missing = "Server not found."
	}
	return b, err
}

// downloadBackup serves a backup file from the server, or from the first storage that still has a copy.
func downloadBackup(open func(*webauth.Context, *apiwrite.Unit, int64) (*backupFile, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		response, err := func() (*webauth.Response, error) {
			id, err := strconv.ParseInt(c.Params["executionId"], 10, 64)
			if err != nil {
				return nil, err
			}
			var b *backupFile
			if err := c.Write(func(u *apiwrite.Unit) (err error) {
				b, err = open(c, u, id)
				return err
			}); err != nil {
				return nil, err
			}
			if b.onServer {
				response, err := fromServer(c, b)
				if response != nil || err != nil {
					return response, err
				}
			}
			response, err := fromStorage(c, b)
			if err == nil && response == nil {
				err = refused{http.StatusNotFound, b.missing}
			}
			return response, err
		}()
		if answer, ok := errors.AsType[refused](err); ok {
			return c.JSON(answer.status, inertia.P("message", answer.message))
		}
		if err != nil {
			log.Printf("web: download of a backup: %v", err)
			return c.JSON(http.StatusInternalServerError, inertia.P("message", "Failed to download backup."))
		}
		return response, nil
	}
}

var onlyDigits = regexp.MustCompile(`\A[0-9]+\z`)

// fromServer is streamBackupFromServer(). It returns nil when the server has no such file.
func fromServer(c *webauth.Context, b *backupFile) (*webauth.Response, error) {
	server, err := remote.LoadServer(c, c.App.DB, b.server)
	if err != nil {
		return nil, err
	}
	var owned bool
	err = c.App.DB.QueryRowContext(c, "SELECT EXISTS(SELECT 1 FROM servers s JOIN private_keys k ON k.id=s.private_key_id AND k.team_id=s.team_id WHERE s.id=$1)", b.server).Scan(&owned)
	if err != nil {
		return nil, err
	}
	if !owned {
		return nil, errors.New("Private key not found for this server.")
	}
	run, file := c.App.Write.Remote, remote.Quote(b.name)
	out, err := run.Run(c, server, []string{"test -f " + file + " && stat -c %s -- " + file}, remote.Opts{IgnoreErrors: true})
	if err != nil {
		return nil, err
	}
	if !onlyDigits.MatchString(out.Text) {
		return nil, nil
	}
	size, err := strconv.ParseInt(out.Text, 10, 64)
	if err != nil {
		return nil, err
	}
	command := "cat -- " + file
	if server.IsNonRoot() {
		command = remote.SudoLines([]string{command}, server.User)[0]
	}
	return webauth.Download(b.kind, `attachment; filename="`+path.Base(b.name)+`"`, size, func(w io.Writer) error {
		sent, result, err := run.Pipe(c, server, command, w, remote.PipeOpts{Unlimited: true})
		if err == nil && (result.Code != 0 || sent != size) {
			err = fmt.Errorf("the backup ended after %d of %d bytes with exit code %d", sent, size, result.Code)
		}
		return err
	}), nil
}

// fromStorage is s3Download(): a link to the first copy, the main storage first. Only a usable storage of the team counts.
func fromStorage(c *webauth.Context, b *backupFile) (*webauth.Response, error) {
	if strings.TrimSpace(b.name) == "" {
		return nil, nil
	}
	rows, err := c.App.DB.QueryContext(c, "SELECT s.id FROM "+b.storages+` r JOIN s3_storages s ON s.id=r.s3_storage_id
 WHERE r.execution_id=$1 AND r.s3_uploaded AND NOT r.s3_storage_deleted AND s.team_id=$2 AND s.is_usable ORDER BY (s.id=$3) DESC,r.id`, b.execution, b.team, b.primary)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil || len(ids) == 0 {
		return nil, err
	}
	d := &live.Deps{DB: c.App.DB, HTTP: c.App.Write.HTTP, Write: c.App.Write, Now: c.App.Now}
	storages, err := backupstorage.Load(c, d, "id", "id=ANY($1) AND team_id=$2", ids, b.team)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(storages, func(x, y *backupstorage.Storage) int {
		return cmp.Compare(slices.Index(ids, x.ID), slices.Index(ids, y.ID))
	})
	for _, storage := range storages {
		if storage.IsS3() {
			if storage.Unreadable {
				return nil, errors.New("the keys of the storage are not readable")
			}
			link, err := outbound.PresignURL(storage.Storage, http.MethodGet, b.name, []outbound.Pair{{Name: "response-content-disposition", Value: storedDisposition(path.Base(b.name))}}, linkTime, c.App.Now())
			if err != nil {
				return nil, err
			}
			return c.Redirect(link), nil
		}
		response, err := throughCoolify(c, d, storage, b.name)
		if response != nil || err != nil {
			return response, err
		}
	}
	return nil, nil
}

// throughCoolify is streamedDownload(). It returns nil when the storage does not answer or has no such file.
func throughCoolify(c *webauth.Context, d *live.Deps, storage *backupstorage.Storage, name string) (*webauth.Response, error) {
	// The browser can close the connection when it has the last byte, and the session with the storage must still end well.
	files, err := storage.Files(context.WithoutCancel(c), d)
	if err != nil {
		return nil, c.Err()
	}
	size, err := files.Size(name)
	if err != nil {
		files.Close()
		return nil, c.Err()
	}
	if c.R.Method == http.MethodHead {
		files.Close()
	}
	return webauth.Download("application/octet-stream", attachment(path.Base(name)), size, func(w io.Writer) error {
		defer files.Close()
		return files.Download(name, w, size)
	}), nil
}

var unsafeInHeader = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// storedDisposition is FileDownloadStorageService::contentDisposition().
func storedDisposition(name string) string {
	// PHP replaces each byte.
	fallback := unsafeInHeader.ReplaceAllStringFunc(name, func(found string) string { return strings.Repeat("_", len(found)) })
	return `attachment; filename="` + cmp.Or(fallback, "download") + `"; filename*=UTF-8''` + strings.ReplaceAll(url.QueryEscape(name), "+", "%20")
}

func registerDownloads(app *webauth.App) {
	app.Handle("download.backup", downloadBackup(databaseBackup))
	app.Handle("download.volume-backup", downloadBackup(volumeBackup))
}
