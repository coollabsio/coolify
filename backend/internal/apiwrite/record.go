package apiwrite

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"app/internal/handoff"
)

func parseModels(raw []byte) (map[string]*Model, error) {
	var out map[string]*Model
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	for kind, m := range out {
		m.Type = kind
	}
	return out, nil
}

// Record is one Eloquent model instance. The columns keep their order, because
// changed_fields in audit events has the order of the attributes.
type Record struct {
	Model    *Model
	Exists   bool
	Changed  []string       // getChanges() of the last Save.
	Extra    map[string]any // PHP properties that are not columns, for the hooks.
	unit     *Unit
	bound    func(row *Map) error // See Unit.Bind.
	raw      *Map
	original *Map
	objects  []string       // See SetObject.
	lists    map[string]any // See SetList.
}

// ID is the primary key. 0 is a valid ID.
func (r *Record) ID() int64 { return Int(r.raw.Get("id")) }

// UUID returns the uuid column.
func (r *Record) UUID() string { return String(r.raw.Get("uuid")) }

// Ref is the model argument of a job.
func (r *Record) Ref() handoff.ModelRef {
	return handoff.Model(handoff.ShortName(r.Model.Class), r.ID())
}

// Raw is the column value without casts: nil, bool, int64, float64 or string.
func (r *Record) Raw(field string) any { return r.raw.Get(field) }

// Has reports whether the attribute exists on the instance.
func (r *Record) Has(field string) bool { return r.raw.Has(field) }

// Get casts the column like $model->field. It decrypts encrypted columns and
// returns nil for a value that it cannot decrypt.
func (r *Record) Get(field string) any {
	value, _ := r.Model.read(r.unit.Crypt, field, r.raw.Get(field))
	return value
}

// Text is (string) $model->field.
func (r *Record) Text(field string) string { return String(r.Get(field)) }

// Original is getOriginal(): the value before the changes since the last save.
func (r *Record) Original(field string) any {
	value, _ := r.Model.read(r.unit.Crypt, field, r.original.Get(field))
	return value
}

// Set assigns an attribute with its mutator and cast. Use int64, float64, bool,
// string, []any, *Map, time.Time or nil.
func (r *Record) Set(field string, value any) error {
	if n, ok := value.(int); ok {
		value = int64(n)
	}
	key := r.Model.Type + "." + field
	if r.Model.SafeStrings && (field == "name" || field == "description" && value != nil) {
		value = StripTags(String(value))
	}
	if fn := mutators[key]; fn != nil {
		raw, err := fn(r.unit, r, value)
		if err == nil {
			r.raw.Set(field, raw)
		}
		return err
	}
	if slices.Contains(r.Model.Mutators, field) {
		return fmt.Errorf("mutator %s is not ported: use RegisterMutator", key)
	}
	raw, err := r.Model.write(r.unit.Crypt, field, value)
	if err == nil {
		r.raw.Set(field, raw)
	}
	return err
}

// Fill sets several attributes in order.
func (r *Record) Fill(attributes *Map) error {
	for _, field := range attributes.Keys() {
		if err := r.Set(field, attributes.Get(field)); err != nil {
			return err
		}
	}
	return nil
}

// Dirty is array_keys($model->getDirty()).
func (r *Record) Dirty() []string {
	var out []string
	for _, field := range r.raw.Keys() {
		if slices.Contains(r.objects, field) || !r.original.Has(field) || !r.Model.unchanged(r.unit.Crypt, field, r.raw.Get(field), r.original.Get(field)) {
			out = append(out, field)
		}
	}
	return out
}

// ChangedFields is auditChangedFields(): the attributes that the next Save
// changes, without timestamps and loosely equal values.
func (r *Record) ChangedFields() []string {
	out := []string{}
	for _, field := range r.Dirty() {
		a, b := r.Original(field), r.Get(field)
		_, listA := a.([]any)
		_, listB := b.([]any)
		lists := (listA || listB) && a != nil && b != nil // PHP: null == []
		if _, object := a.(*Map); object && b != nil {
			lists = !looselySame(a, b)
		}
		if field != "created_at" && field != "updated_at" && (lists || !looseEqual(a, b)) {
			out = append(out, field)
		}
	}
	return out
}

func (r *Record) sync() { r.original, r.objects, r.lists = copyMap(r.raw), nil, nil }

func copyMap(m *Map) *Map {
	out := M()
	for _, key := range m.Keys() {
		out.Set(key, m.Get(key))
	}
	return out
}

// New makes an unsaved instance with the defaults of the model.
func (u *Unit) New(kind string) *Record {
	m := ModelOf(kind)
	raw := M()
	if defaults, _ := Decode(m.Defaults); defaults != nil {
		raw = defaults.(*Map)
	}
	return &Record{Model: m, unit: u, raw: raw, original: M()}
}

// Create is Model::create($attributes). Later reads see only the attributes
// that were set. Call Refresh for the database defaults.
func (u *Unit) Create(kind string, attributes *Map) (*Record, error) {
	rec := u.New(kind)
	if err := rec.Fill(attributes); err != nil {
		return nil, err
	}
	return rec, u.Save(rec)
}

// Load reads one record and locks it until the commit. The result is nil when no
// row matches. It skips soft-deleted rows. The condition starts at $1:
// u.Load("private_key", "team_id=$1 AND uuid=$2", team, uuid).
func (u *Unit) Load(kind, where string, args ...any) (*Record, error) {
	list, err := u.query(ModelOf(kind), where, " LIMIT 1 FOR UPDATE", args)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

// List reads all matching records. order is a column list, for example "id".
func (u *Unit) List(kind, order, where string, args ...any) ([]*Record, error) {
	return u.query(ModelOf(kind), where, " ORDER BY "+order, args)
}

func (u *Unit) query(m *Model, where, suffix string, args []any) ([]*Record, error) {
	where = "(" + where + ")"
	if m.SoftDeletes {
		where += " AND deleted_at IS NULL"
	}
	rows, err := u.Tx.QueryContext(u.Ctx, "SELECT * FROM "+quote(m.Table)+" WHERE "+where+suffix, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list, err := scanRows(rows)
	if err != nil {
		return nil, err
	}
	out := make([]*Record, len(list))
	for i, raw := range list {
		out[i] = &Record{Model: m, Exists: true, unit: u, raw: raw}
		out[i].sync()
	}
	for _, rec := range out {
		if err := u.fire(rec, "retrieved"); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// scanRows gives the raw values of each row.
func scanRows(rows *sql.Rows) (out []*Map, err error) {
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		values, targets := make([]any, len(columns)), make([]any, len(columns))
		for i := range values {
			targets[i] = &values[i]
		}
		if err := rows.Scan(targets...); err != nil {
			return nil, err
		}
		row := M()
		for i, column := range columns {
			row.Set(column, pdo(values[i]))
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// returned runs a write with RETURNING * and gives the stored row to the model of the record.
func (u *Unit) returned(rec *Record, query string, args []any) (*Map, error) {
	rows, err := u.Tx.QueryContext(u.Ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list, err := scanRows(rows)
	if err != nil {
		return nil, err
	}
	if len(list) != 1 {
		return nil, errRowChanged
	}
	return list[0], rec.bound(list[0])
}

// pdo gives the PHP type that PDO returns for a column.
func pdo(value any) any {
	switch v := value.(type) {
	case []byte:
		return string(v)
	case time.Time:
		return v.Format("2006-01-02 15:04:05.999999")
	case int32:
		return int64(v)
	case int16:
		return int64(v)
	}
	return value
}

func quote(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

// bind sends each value as text, as PDO does. PostgreSQL then converts it to
// the column type. A boolean is 1 or 0, which SQLite converts too.
func bind(value any) any {
	switch v := value.(type) {
	case nil:
		return nil
	case bool:
		if v {
			return "1"
		}
		return "0"
	}
	return String(value)
}

// Refresh reads the row again.
func (u *Unit) Refresh(rec *Record) error {
	list, err := u.query(&Model{Table: rec.Model.Table}, "id=$1", "", []any{rec.ID()})
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return sql.ErrNoRows
	}
	rec.raw = list[0].raw
	rec.sync()
	return nil
}

// Save is $model->save(): hooks, dirty check, timestamps, audit event and search
// cache. It writes nothing for a clean record.
func (u *Unit) Save(rec *Record) error {
	// The trait looks at the changes before the hooks of the model add theirs.
	clears := rec.Model.ClearsSearchCache && rec.searchable()
	if err := u.fire(rec, "saving"); err != nil {
		return err
	}
	if clears {
		if err := u.clearSearchCache(rec); err != nil {
			return err
		}
	}
	var err error
	if rec.Exists {
		err = u.update(rec)
	} else {
		err = u.insert(rec)
	}
	if err != nil {
		return err
	}
	if err := u.fire(rec, "saved"); err != nil {
		return err
	}
	rec.sync()
	return nil
}

// SaveQuietly writes without hooks, audit event and cache eviction.
func (u *Unit) SaveQuietly(rec *Record) error {
	model := *rec.Model
	// The new type name matches no registered hook.
	model.Type += " without events"
	model.Hooks, model.Audited, model.ClearsSearchCache = nil, false, false
	quiet := *rec
	quiet.Model = &model
	err := u.Save(&quiet)
	rec.raw, rec.original, rec.Exists, rec.Changed = quiet.raw, quiet.original, quiet.Exists, quiet.Changed
	return err
}

func (r *Record) searchable() bool {
	dirty := r.Dirty()
	fields := []string{"name", "description"}
	switch r.Model.Type {
	case "application":
		fields = append(fields, "fqdn", "docker_compose_domains")
	case "server":
		fields = append(fields, "ip")
	case "node":
		fields = append(fields, "ip", "node_cluster_id")
	case "node_workload":
		fields = append(fields, "docker_registry_image_name", "git_repository", "source_type", "database_type", "environment_id")
	case "node_stack":
		fields = append(fields, "template", "git_repository", "environment_id", "node_cluster_id")
	}
	return slices.ContainsFunc(fields, func(field string) bool { return slices.Contains(dirty, field) })
}

func (u *Unit) insert(rec *Record) error {
	if rec.Model.PublicID && !Bool(rec.Raw("uuid")) {
		id, err := NewPublicID()
		if err != nil {
			return err
		}
		rec.raw.Set("uuid", id)
	}
	if err := u.fire(rec, "creating"); err != nil {
		return err
	}
	now := u.Now().Format(timeFormat)
	for _, field := range []string{"updated_at", "created_at"} {
		if !rec.raw.Has(field) && (field == "created_at" && rec.Model.CreatedAt || field == "updated_at" && rec.Model.Timestamps) {
			rec.raw.Set(field, now)
		}
	}
	if rec.Model.Type == "environment_variable" && rec.Raw("resourceable_type") != nil && rec.Raw("resourceable_id") != nil {
		// EnvironmentVariable::performInsert() has its own transaction.
		return u.AsSavepoint(func() error { return u.insertRow(rec) })
	}
	return u.insertRow(rec)
}

func (u *Unit) insertRow(rec *Record) error {
	id, err := u.insertValues(rec)
	if err != nil {
		return err
	}
	rec.raw.Set("id", id)
	rec.Exists, rec.Changed = true, []string{}
	if err := u.auditModel(rec, "created", nil); err != nil {
		return err
	}
	if rec.Model.ClearsSearchCache {
		if err := u.clearSearchCache(rec); err != nil {
			return err
		}
	}
	return u.fire(rec, "created")
}

func (u *Unit) insertValues(rec *Record) (id int64, err error) {
	var columns, marks []string
	var args []any
	for i, field := range rec.raw.Keys() {
		columns = append(columns, quote(field))
		marks = append(marks, fmt.Sprintf("$%d", i+1))
		args = append(args, bind(rec.raw.Get(field)))
	}
	insert := "INSERT INTO " + quote(rec.Model.Table) + "(" + strings.Join(columns, ",") + ") VALUES(" + strings.Join(marks, ",") + ") RETURNING "
	if rec.bound == nil {
		err = u.Tx.QueryRowContext(u.Ctx, insert+"id", args...).Scan(&id)
		return id, err
	}
	row, err := u.returned(rec, insert+"*", args)
	return Int(row.Get("id")), err
}

func (u *Unit) update(rec *Record) error {
	if len(rec.Dirty()) == 0 {
		rec.Changed = []string{}
		return nil
	}
	if err := u.fire(rec, "updating"); err != nil {
		return err
	}
	if rec.Model.Timestamps && !slices.Contains(rec.Dirty(), "updated_at") {
		rec.raw.Set("updated_at", u.Now().Format(timeFormat))
	}
	dirty := rec.Dirty()
	if len(dirty) == 0 {
		rec.Changed = []string{}
		return nil
	}
	if err := u.write(rec, dirty); err != nil {
		return err
	}
	rec.Changed = dirty
	if err := u.auditModel(rec, "updated", dirty); err != nil {
		return err
	}
	return u.fire(rec, "updated")
}

func (u *Unit) write(rec *Record, fields []string) error {
	var sets []string
	var args []any
	for i, field := range fields {
		sets = append(sets, fmt.Sprintf("%s=$%d", quote(field), i+1))
		args = append(args, bind(rec.raw.Get(field)))
	}
	id := rec.original.Get("id")
	if id == nil {
		id = rec.raw.Get("id")
	}
	update := fmt.Sprintf("UPDATE %s SET %s WHERE id=$%d", quote(rec.Model.Table), strings.Join(sets, ","), len(args)+1)
	args = append(args, id)
	if rec.bound != nil {
		_, err := u.returned(rec, update+" RETURNING *", args)
		return err
	}
	result, err := u.Tx.ExecContext(u.Ctx, update, args...)
	return oneRow(result, err)
}

func oneRow(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errRowChanged
	}
	return nil
}

// Delete is $model->delete(). It sets deleted_at on a model with SoftDeletes.
func (u *Unit) Delete(rec *Record) error { return u.remove(rec, rec.Model.SoftDeletes) }

// ForceDelete is $model->forceDelete().
func (u *Unit) ForceDelete(rec *Record) error { return u.remove(rec, false) }

func (u *Unit) remove(rec *Record, soft bool) error {
	if !soft && rec.Model.SoftDeletes {
		if err := u.fire(rec, "forceDeleting"); err != nil {
			return err
		}
	}
	if err := u.fire(rec, "deleting"); err != nil {
		return err
	}
	// The team comes from the parents, so find it before the row is gone.
	if rec.Model.ClearsSearchCache {
		if err := u.clearSearchCache(rec); err != nil {
			return err
		}
	}
	var err error
	if soft {
		now := u.Now().Format(timeFormat)
		fields := []string{"deleted_at"}
		if rec.Model.Timestamps {
			fields = append(fields, "updated_at")
		}
		for _, field := range fields {
			rec.raw.Set(field, now)
			rec.original.Set(field, now)
		}
		err = u.write(rec, fields)
	} else {
		var result sql.Result
		result, err = u.Tx.ExecContext(u.Ctx, "DELETE FROM "+quote(rec.Model.Table)+" WHERE id=$1", rec.ID())
		if err = oneRow(result, err); err == nil {
			rec.Exists = false
		}
	}
	if err != nil {
		return err
	}
	if err := u.auditModel(rec, "deleted", nil); err != nil {
		return err
	}
	return u.fire(rec, "deleted")
}

// team finds the team of a record like Auditable::auditTeamId().
func (u *Unit) team(rec *Record) (int64, bool, error) {
	if rec.Model.Type == "team" {
		return rec.ID(), true, nil
	}
	if id := rec.Raw("team_id"); id != nil {
		return Int(id), true, nil
	}
	query := ""
	var id any
	switch {
	case rec.Raw("project_id") != nil:
		id, query = rec.Raw("project_id"), "SELECT team_id FROM projects WHERE id=$1"
	case rec.Raw("environment_id") != nil:
		id, query = rec.Raw("environment_id"), "SELECT p.team_id FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1"
	case rec.Raw("server_id") != nil:
		id, query = rec.Raw("server_id"), "SELECT team_id FROM servers WHERE id=$1 AND deleted_at IS NULL"
	case rec.Raw("resourceable_id") != nil:
		parent := modelByClass(String(rec.Raw("resourceable_type")))
		if parent == nil {
			return 0, false, nil
		}
		owner, err := u.query(parent, "id=$1", "", []any{rec.Raw("resourceable_id")})
		if err != nil || len(owner) == 0 {
			return 0, false, err
		}
		return u.team(owner[0])
	default:
		return 0, false, nil
	}
	var team int64
	err := u.Tx.QueryRowContext(u.Ctx, query, id).Scan(&team)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return team, err == nil, err
}
