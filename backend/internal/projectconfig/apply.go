package projectconfig

import (
	"database/sql"
	"errors"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/database"
	"app/internal/dns"
	"app/internal/envvars"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/internal/sqltext"
	"app/internal/stopping"
	"app/models"
)

// Apply is ApplyEnvironmentConfigJob: it applies a planned or approved revision. One apply of a link runs at a time.
func Apply(u *apiwrite.Unit, stops stopping.Deps, id int64) error {
	revision, err := revisionNow(u, id)
	if err != nil {
		return err
	}
	if suspended, err := models.Exists[models.EnvironmentConfigLink](u.Ctx, "id=$1 AND suspended_at IS NOT NULL", revision.LinkID); err != nil || suspended {
		return err
	}
	cache, err := u.Cache()
	if err != nil {
		return err
	}
	release, ok, err := cache.Lock(u.Ctx, "project-config:link:"+strconv.FormatInt(revision.LinkID, 10), 15*time.Minute)
	if err != nil {
		return err
	}
	if !ok {
		queueApply(u, revision, 30*time.Second)
		return nil
	}
	a := &applier{Unit: u, stops: stops, revision: revision}
	next, err := a.apply()
	if err == nil {
		// The next apply must read these rows.
		err = u.Commit()
	}
	release()
	if err == nil && next != nil {
		QueueApply(u, next)
	}
	return err
}

const revisionTable = "environment_config_revisions"

// revisionNow reads the revision without a lock, because the API can release it during the apply.
func revisionNow(u *apiwrite.Unit, id int64) (*models.EnvironmentConfigRevision, error) {
	revision, err := models.Find[models.EnvironmentConfigRevision](u.Ctx, id)
	if err == nil && revision == nil {
		err = sql.ErrNoRows
	}
	return revision, err
}

// move changes the status of a revision that has one of the statuses in from. set is the rest of the SET clause.
func move(u *apiwrite.Unit, id int64, from []string, status string, set sqltext.SQL, args ...any) (bool, error) {
	args = append([]any{id, from, status, u.Now().Format(time.DateTime)}, args...)
	result, err := u.Tx.ExecContext(u.Ctx, "UPDATE "+revisionTable+" SET status=$3, updated_at=$4::timestamp"+set+" WHERE id=$1 AND status=ANY($2)", args...)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	return changed > 0, err
}

type applier struct {
	*apiwrite.Unit
	stops    stopping.Deps
	revision *models.EnvironmentConfigRevision
	link     *Link
}

// apply returns a new revision to apply after the lock is released. The caller commits.
func (a *applier) apply() (*models.EnvironmentConfigRevision, error) {
	id, waiting := a.revision.ID, []string{Planned, WaitingApproval}
	newer, err := models.Exists[models.EnvironmentConfigRevision](a.Ctx, "link_id=$1 AND id>$2 AND status IN ($3,$4)", a.revision.LinkID, id, Applied, Applying)
	if err != nil {
		return nil, err
	}
	if newer {
		_, err := move(a.Unit, id, waiting, Superseded, "")
		return nil, err
	}
	if claimed, err := move(a.Unit, id, waiting, Applying, ", started_at=$4::timestamp"); err != nil || !claimed {
		return nil, err
	}
	if err := a.Commit(); err != nil {
		return nil, err
	}
	done, next, err := a.write()
	if err != nil {
		if a.Ctx.Err() != nil {
			return nil, err
		}
		// The resources stay as they were, and the revision tells the reason.
		return nil, a.fail(err)
	}
	if done == nil {
		return next, nil
	}
	return nil, a.finish(done)
}

func (a *applier) fail(cause error) error {
	if err := a.Restart(); err != nil {
		return err
	}
	revision, err := revisionNow(a.Unit, a.revision.ID)
	if err != nil {
		return err
	}
	link, err := RevisionLink(a.Unit, revision)
	if err != nil {
		return err
	}
	return link.Fail(a.Unit, revision, reason(cause), Applying)
}

// reason is userErrorMessage(): the text that the revision shows. The message of a database error can contain values of
// the file, so the log gets only its code.
func reason(err error) string {
	if code := database.Code(err); code != "" {
		log.Printf("projectconfig: database error %s in table %q, column %q, constraint %q", code, database.Table(err), database.Column(err), database.Constraint(err))
		return "A database error occurred. The Coolify log has the details."
	}
	return err.Error()
}

// written is what an applied revision still has to deploy, move and start.
type written struct {
	plan     *Plan
	missing  []string // UUIDs of the resources that wait for a required value.
	deploy   []Held
	restarts []restart
	moves    []moved
}

type restart struct {
	*apiwrite.Record
	created bool
}

type moved struct{ resource, from *apiwrite.Record }

// write plans again and writes the resources in one transaction. Both results are nil when another plan or an approval must
// come first.
func (a *applier) write() (*written, *models.EnvironmentConfigRevision, error) {
	var err error
	if a.revision, err = revisionNow(a.Unit, a.revision.ID); err != nil {
		return nil, nil, err
	}
	if err := SupersedeOlder(a.Unit, a.revision); err != nil {
		return nil, nil, err
	}
	if a.link, err = RevisionLink(a.Unit, a.revision); err != nil {
		return nil, nil, err
	}
	environment, err := a.link.Resolve(a.Unit, a.revision.FileContents.Text(a.Crypt))
	if err != nil {
		return nil, nil, err
	}
	// Unlock the link: its routes must work during a long write.
	if err := a.Commit(); err != nil {
		return nil, nil, err
	}
	context := WithoutActor(a.Unit, a.link)
	plan, err := context.Plan(environment)
	if err != nil {
		return nil, nil, err
	}
	switch {
	case len(plan.Errors) > 0:
		return nil, nil, a.link.Fail(a.Unit, a.revision, plan.Errors.Error(), Applying)
	case plan.StateHash != phpvalue.OrEmpty(a.revision.StateHash):
		next, err := a.replan()
		return nil, next, err
	case plan.Destructive() && a.revision.ApprovedAt == nil:
		return nil, nil, models.Update(a.Ctx, a.revision, apiwrite.M("status", WaitingApproval, "started_at", nil))
	}
	done := &written{plan: plan}
	err = envvars.WhileApplying(a.Unit, func() error {
		return (&writer{context, map[string]string{}}).environment(environment, a.revision, done)
	})
	if err != nil {
		return nil, nil, err
	}
	for _, key := range plan.missing.Keys() {
		rec, err := context.keyed(environment.resource(key).kind(), key)
		if err != nil {
			return nil, nil, err
		}
		if rec != nil {
			done.missing = append(done.missing, rec.UUID())
		}
	}
	return done, nil, a.Commit()
}

// replan stores a new plan, because the environment changed after the plan of the revision.
func (a *applier) replan() (*models.EnvironmentConfigRevision, error) {
	if err := models.Update(a.Ctx, a.revision, apiwrite.M("status", Failed, "error", "The environment changed after this plan. Coolify planned again.")); err != nil {
		return nil, err
	}
	context, err := a.creator()
	if err != nil {
		return nil, err
	}
	next, err := context.Record(File{Raw: a.revision.FileContents.Text(a.Crypt), Trigger: "retry", Commit: phpvalue.Nullable(a.revision.CommitSha), Held: HeldOf(a.revision)})
	if err != nil {
		return nil, err
	}
	switch next.Status {
	case Failed:
		return nil, a.link.Fail(a.Unit, next, phpvalue.OrEmpty(next.Error))
	case Planned:
		return next, nil
	}
	return nil, nil
}

// creator plans with the rights that the creator of the revision has now.
func (a *applier) creator() (*Context, error) {
	user := a.revision.CreatedBy
	if user == nil {
		return WithoutActor(a.Unit, a.link), nil
	}
	var role sql.NullString
	var grants []byte
	err := a.Tx.QueryRowContext(a.Ctx, "SELECT role, access FROM team_user WHERE user_id=$1 AND team_id=$2", user, a.link.Team).Scan(&role, &grants)
	if errors.Is(err, sql.ErrNoRows) {
		grants, err = []byte("[]"), nil
	}
	if err != nil {
		return nil, err
	}
	return ForActor(&apiwrite.Call{Unit: a.Unit, P: access.Member(*user, a.link.Team, role.String, grants)}, a.link), nil
}

// finish marks the revision applied and starts what the change needs.
func (a *applier) finish(done *written) error {
	applied, err := move(a.Unit, a.revision.ID, []string{Applying}, Applied, ", applied_at=$4::timestamp, error=NULL")
	if err != nil {
		return err
	}
	skip := done.missing
	if applied {
		if err := models.Update(a.Ctx, a.link.EnvironmentConfigLink, apiwrite.M("last_applied_revision_id", a.revision.ID)); err != nil {
			return err
		}
		if err := a.Audit("system.project_config.applied", apiwrite.M("team_id", a.link.Team, "environment_uuid", a.link.Environment.UUID,
			"revision_uuid", a.revision.UUID, "commit_sha", a.revision.CommitSha, "approved_by", a.revision.ApprovedBy, "changes", len(done.plan.Changes))); err != nil {
			return err
		}
	} else {
		// An admin released the apply, and its held deployments failed then.
		for _, h := range HeldOf(a.revision) {
			skip = append(skip, h.Application)
		}
	}
	if err := a.Commit(); err != nil {
		return err
	}
	// A moved resource stops on its old destination before it starts on the new one.
	for _, m := range done.moves {
		if err := a.stopOnOldDestination(m); err != nil {
			return err
		}
	}
	revision, err := revisionNow(a.Unit, a.revision.ID)
	if err != nil {
		return err
	}
	held := done.deploy
	for _, h := range HeldOf(revision) {
		held = add(held, h)
	}
	for _, h := range held {
		if slices.Contains(skip, h.Application) {
			continue
		}
		if err := a.link.Deploy(a.Unit, []Held{h}); err != nil {
			return err
		}
		if err := a.Commit(); err != nil {
			return err
		}
	}
	for _, r := range done.restarts {
		if !slices.Contains(skip, r.UUID()) {
			a.start(r)
		}
	}
	return nil
}

// start starts a new database or service, or restarts a changed one.
func (a *applier) start(r restart) {
	action, argument := "Service", "service"
	if r.Model.Type != "service" {
		action, argument = "Database", "database"
	}
	job := handoff.Job{Class: `App\Actions\` + action + `\Restart` + action, Args: handoff.Args{argument: r.Record.Ref()}}
	switch {
	case r.created:
		job.Class = `App\Actions\` + action + `\Start` + action
	case action == "Service":
		job.Args["pullLatestImages"] = false
	}
	a.Dispatch(job)
}

// environment is ConfigApplier::write().
func (w *writer) environment(e *Environment, revision *models.EnvironmentConfigRevision, done *written) error {
	changed, updated := map[string]bool{}, map[string]bool{}
	for _, change := range done.plan.Changes {
		var err error
		switch change.Kind {
		case "rename":
			err = w.setKeyOf(apiwrite.String(change.From), change.Key)
		case "unmanage":
			err = w.setKeyOf(change.Key, nil)
		case "import":
			err = w.adopt(e.resource(change.Key).kind(), apiwrite.String(change.To), change.Key)
		case "remove":
			err = w.remove(change, revision)
		case "create":
			changed[change.Key] = true
		case "update":
			updated[change.Key] = true
			if affectsRuntime(change.Path) {
				changed[change.Key] = true
			}
		}
		if err != nil {
			return err
		}
	}
	for _, d := range e.Resources {
		rec, err := w.keyed(d.kind(), d.Key)
		if err != nil {
			return err
		}
		created := rec == nil
		if created {
			if rec, err = w.create(d); err == nil {
				err = w.dnsChanges(rec, nil)
			}
		} else if updated[d.Key] {
			var old *apiwrite.Record
			if old, err = w.destinationOf(rec); err != nil {
				return err
			}
			if err = w.change(rec, d, old); err != nil {
				return err
			}
			if old != nil && (rec.Raw("destination_type") != old.Model.Class || apiwrite.Int(rec.Raw("destination_id")) != old.ID()) {
				done.moves = append(done.moves, moved{rec, old})
				changed[d.Key] = true
			}
		} else {
			var stale bool
			if stale, err = w.isStale(rec, d); err == nil && stale {
				err = w.change(rec, d, nil)
				changed[d.Key] = true
			}
		}
		if err == nil {
			err = w.collect(rec, d.Key)
		}
		if err != nil {
			return err
		}
		switch {
		case !changed[d.Key]:
		case d.kind() == "application":
			done.deploy = append(done.deploy, Held{Application: rec.UUID()})
		default:
			done.restarts = append(done.restarts, restart{rec, created})
		}
	}
	return nil
}

func (w *writer) change(rec *apiwrite.Record, d Desired, old *apiwrite.Record) error {
	var hostnames map[dns.Key][]string
	if hasDomains(rec) {
		var err error
		if hostnames, err = w.records(rec).HostnamesByModel(); err != nil {
			return err
		}
	}
	if err := w.update(rec, d, old); err != nil {
		return err
	}
	if err := w.Refresh(rec); err != nil {
		return err
	}
	return w.dnsChanges(rec, hostnames)
}

func hasDomains(rec *apiwrite.Record) bool {
	return rec.Model.Type == "application" || rec.Model.Type == "service"
}

func (w *writer) records(rec *apiwrite.Record) *dns.Resource {
	return dns.New(w.Unit).Resource(rec, w.Link.Team, !w.Template || w.P.CanUseTeamCredentials())
}

func (w *writer) dnsChanges(rec *apiwrite.Record, previous map[dns.Key][]string) error {
	if !hasDomains(rec) {
		return nil
	}
	return w.records(rec).QueueChanges(previous)
}

func affectsRuntime(path string) bool {
	group, _, _ := strings.Cut(path, ".")
	return !slices.Contains([]string{"tags", "scheduled_tasks", "backups", "storage_backups", "name", "description"}, group)
}

// isStale tells whether a stored variable differs from the value that its resource.<key>.<property> reference has now.
func (w *writer) isStale(rec *apiwrite.Record, d Desired) (bool, error) {
	for _, e := range entries(d.Entry.Get("env")) {
		for preview, entry := range map[bool]any{false: e.value, true: get(e.value, "preview")} {
			ref, _ := get(entry, "ref").(string)
			wanted, ok := w.refs[ref]
			if !ok {
				continue
			}
			rows, err := models.List[models.EnvironmentVariable](w.Ctx, "id", "resourceable_type=$1 AND resourceable_id=$2 AND key=$3 AND is_preview=$4", rec.Model.Class, rec.ID(), e.key, preview)
			if err != nil {
				return false, err
			}
			if len(rows) == 0 {
				return true, nil
			}
			value, err := envvars.Value(w.Unit, rows[0])
			if err != nil {
				return false, err
			}
			if value == nil || *value != wanted {
				return true, nil
			}
		}
	}
	return false, nil
}

func modelType(kind string) string {
	if kind == "application" || kind == "service" {
		return kind
	}
	return "standalone_" + kind
}

// keyed finds the resource of a type with a key, or nil.
func (c *Context) keyed(kind, key string) (*apiwrite.Record, error) {
	return c.inEnvironment(kind, "config_key", key)
}

func (c *Context) inEnvironment(kind string, column sqltext.SQL, value string) (*apiwrite.Record, error) {
	found, err := c.List(modelType(kind), "id", "environment_id=$1 AND "+column+"=$2", c.Link.Environment.ID, value)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	return found[0], nil
}

func (w *writer) destinationOf(rec *apiwrite.Record) (*apiwrite.Record, error) {
	found, err := w.List(apiwrite.Destination(rec.Text("destination_type")).Type, "id", "id=$1", rec.Raw("destination_id"))
	if err != nil || len(found) == 0 {
		return nil, err
	}
	return found[0], nil
}

// kinds are the resource types in the order of the adapters.
var kinds = []string{"application", "service", "postgresql", "mysql", "mariadb", "mongodb", "redis", "keydb", "dragonfly", "clickhouse", "sqlite"}

func (w *writer) setKeyOf(key string, next any) error {
	for _, kind := range kinds {
		rec, err := w.keyed(kind, key)
		if err != nil {
			return err
		}
		if rec != nil {
			return w.setKey(rec, next)
		}
	}
	return nil
}

func (w *writer) setKey(rec *apiwrite.Record, key any) error {
	if err := rec.Set("config_key", key); err != nil {
		return err
	}
	return w.SaveQuietly(rec)
}

func (w *writer) adopt(kind, uuid, key string) error {
	rec, err := w.inEnvironment(kind, "uuid", uuid)
	if err != nil || rec == nil {
		return err
	}
	return w.setKey(rec, key)
}

// remove deletes a resource like the Danger page. Its volumes stay, except when the approval names it.
func (w *writer) remove(change Change, revision *models.EnvironmentConfigRevision) error {
	rec, err := w.keyed(apiwrite.String(change.From), change.Key)
	if err != nil || rec == nil {
		return err
	}
	if err := w.setKey(rec, nil); err != nil {
		return err
	}
	if err := w.Delete(rec); err != nil {
		return err
	}
	w.Dispatch(handoff.Job{Class: `App\Jobs\DeleteResourceJob`, Args: handoff.Args{
		"resource": rec.Ref(), "deleteVolumes": slices.Contains(texts(entries(revision.DeleteData.Decode())), change.Key),
		"deleteConnectedNetworks": true, "deleteConfigurations": true, "dockerCleanup": true,
	}})
	return nil
}

// CreateTemplate creates every resource of a template plan as a normal resource: no key, and no variable that the file
// manages. Nothing deploys or starts.
func (t *Template) Create() ([]*apiwrite.Record, error) {
	var all []*apiwrite.Record
	w := &writer{t.context, map[string]string{}}
	err := envvars.WhileApplying(w.Unit, func() error {
		for _, d := range t.environment.Resources {
			rec, err := w.create(d)
			if err != nil {
				return err
			}
			if err := w.dnsChanges(rec, nil); err != nil {
				return err
			}
			if err := w.collect(rec, d.Key); err != nil {
				return err
			}
			all = append(all, rec)
		}
		for _, rec := range all {
			if err := w.setKey(rec, nil); err != nil {
				return err
			}
			if err := w.forgetFile(rec); err != nil {
				return err
			}
		}
		return nil
	})
	return all, err
}
