package models

import (
	"context"
	"database/sql"
	"errors"
	"reflect"

	"app/internal/apiwrite"
	"app/internal/sqltext"
)

// Model is implemented by each model of this package. RecordKind is its key in models.json of internal/apiwrite.
type Model interface {
	TableName() string
	RecordKind() string
}

// softDeletes are models that keep a deleted row.
type softDeletes interface{ softDeletes() }

func keepsDeleted[T Model]() bool {
	_, soft := any(*new(T)).(softDeletes)
	return soft
}

// Create is Model::create() with the attributes in their order: apiwrite.M("name", name, "team_id", team). It runs the mutators,
// casts and hooks, and writes the audit event. The result has the stored values, also the defaults of the columns.
func Create[T Model](ctx context.Context, attributes *apiwrite.Map) (*T, error) {
	return create[T](ctx, attributes, (*apiwrite.Unit).Save)
}

// CreateQuietly is Create without hooks and audit event.
func CreateQuietly[T Model](ctx context.Context, attributes *apiwrite.Map) (*T, error) {
	return create[T](ctx, attributes, (*apiwrite.Unit).SaveQuietly)
}

func create[T Model](ctx context.Context, attributes *apiwrite.Map, save func(*apiwrite.Unit, *apiwrite.Record) error) (*T, error) {
	u, err := apiwrite.UnitOf(ctx)
	if err != nil {
		return nil, err
	}
	m := new(T)
	rec := u.Bind((*m).RecordKind(), written(m))
	if err := rec.Fill(attributes); err != nil {
		return nil, err
	}
	return m, save(u, rec)
}

// Update is $model->update(): only changed columns are written. m has the stored values afterwards.
func Update[T Model](ctx context.Context, m *T, attributes *apiwrite.Map) error {
	return update(ctx, m, attributes, (*apiwrite.Unit).Save)
}

// UpdateQuietly is Update without hooks and audit event.
func UpdateQuietly[T Model](ctx context.Context, m *T, attributes *apiwrite.Map) error {
	return update(ctx, m, attributes, (*apiwrite.Unit).SaveQuietly)
}

func update[T Model](ctx context.Context, m *T, attributes *apiwrite.Map, save func(*apiwrite.Unit, *apiwrite.Record) error) error {
	rec, err := Record(ctx, m)
	if err != nil {
		return err
	}
	if err := rec.Fill(attributes); err != nil {
		return err
	}
	return save(rec.Unit(), rec)
}

// Delete is $model->delete(). It keeps the row of a model with soft deletes.
func Delete[T Model](ctx context.Context, m *T) error {
	rec, err := Record(ctx, m)
	if err != nil {
		return err
	}
	return rec.Unit().Delete(rec)
}

func ForceDelete[T Model](ctx context.Context, m *T) error {
	rec, err := Record(ctx, m)
	if err != nil {
		return err
	}
	return rec.Unit().ForceDelete(rec)
}

// DeleteWhere deletes all matching rows without hooks and audit events, and gives their number. The condition is as in List.
func DeleteWhere[T Model](ctx context.Context, condition sqltext.SQL, args ...any) (int64, error) {
	m := *new(T)
	if keepsDeleted[T]() {
		return 0, errors.New("a " + m.RecordKind() + " has soft deletes: use Delete or ForceDelete")
	}
	u, err := apiwrite.UnitOf(ctx)
	if err != nil {
		return 0, err
	}
	result, err := u.Tx.ExecContext(ctx, "DELETE FROM "+sqltext.Name(m.TableName())+" WHERE "+condition, args...)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// Refresh reads the row again, also a deleted one.
func Refresh[T Model](ctx context.Context, m *T) error {
	fresh, err := Find[T](WithTrashed(ctx), reflect.ValueOf(m).Elem().FieldByName("ID").Int())
	if err == nil && fresh == nil {
		err = sql.ErrNoRows
	}
	if err == nil {
		*m = *fresh
	}
	return err
}

// Record is the model for code that still takes a record. A Save of the record changes m.
func Record[T Model](ctx context.Context, m *T) (*apiwrite.Record, error) {
	u, err := apiwrite.UnitOf(ctx)
	if err != nil {
		return nil, err
	}
	attributes := apiwrite.M()
	v := reflect.ValueOf(m).Elem()
	fields := fieldsOf(v.Type())
	for _, name := range fields.names {
		value, err := raw(v.FieldByIndex(fields.index[name]).Interface())
		if err != nil {
			return nil, err
		}
		attributes.Set(name, value)
	}
	return u.BindStored((*m).RecordKind(), attributes, written(m))
}

// written sets the model to the row that a write stored.
func written[T Model](m *T) func(*apiwrite.Map) error {
	return func(row *apiwrite.Map) error { return fill(m, row.Get, row.Keys()) }
}

// Of is the typed model of a record, with its unsaved changes. A new record has only the attributes that were set.
func Of[T Model](rec *apiwrite.Record) (*T, error) {
	m := new(T)
	if kind := (*m).RecordKind(); rec.Model.Type != kind {
		return nil, errors.New("a " + rec.Model.Type + " is not a " + kind)
	}
	return m, fill(m, rec.Raw, rec.Columns())
}

// Get is $model->field with the cast and the accessor of PHP. It needs the context of a unit.
func Get[T Model](ctx context.Context, m *T, field string) (any, error) {
	rec, err := Record(ctx, m)
	if err != nil {
		return nil, err
	}
	return rec.Unit().Attribute(rec, field)
}
