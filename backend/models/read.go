package models

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"sync"

	"app/internal/apiwrite"
	"app/internal/sqltext"
)

// A condition is the SQL after WHERE, with the arguments from $1, or "true" for all rows. An order is the SQL after ORDER BY. It can
// end with LIMIT, and it is "" when the order does not matter. The queries leave out the deleted rows of a model with soft deletes.

type trashedKey struct{}

// WithTrashed lets a query also read the deleted rows: models.Find[models.Server](models.WithTrashed(ctx), id). Use the result only in
// the call.
func WithTrashed(ctx context.Context) context.Context {
	return context.WithValue(ctx, trashedKey{}, true)
}

// Find reads the model with the ID. It is nil when there is no such row.
func Find[T Model](ctx context.Context, id int64) (*T, error) {
	return First[T](ctx, "", "id=$1", id)
}

// Lock is Find that keeps the row locked until the commit.
func Lock[T Model](ctx context.Context, id int64) (*T, error) { return Load[T](ctx, "id=$1", id) }

// First reads one model. It is nil when no row matches.
func First[T Model](ctx context.Context, order, condition sqltext.SQL, args ...any) (*T, error) {
	return one[T](ctx, condition, orderBy(order)+" LIMIT 1", args)
}

// FirstOrFail is First with the error sql.ErrNoRows when no row matches.
func FirstOrFail[T Model](ctx context.Context, order, condition sqltext.SQL, args ...any) (*T, error) {
	m, err := First[T](ctx, order, condition, args...)
	if err == nil && m == nil {
		err = sql.ErrNoRows
	}
	return m, err
}

// Load reads one model and locks its row until the commit. It is nil when no row matches.
func Load[T Model](ctx context.Context, condition sqltext.SQL, args ...any) (*T, error) {
	return one[T](ctx, condition, " LIMIT 1 FOR UPDATE", args)
}

// List reads all matching models.
func List[T Model](ctx context.Context, order, condition sqltext.SQL, args ...any) ([]*T, error) {
	return read[T](ctx, condition, orderBy(order), args)
}

// Exists tells if a row matches.
func Exists[T Model](ctx context.Context, condition sqltext.SQL, args ...any) (bool, error) {
	found, err := column[T, int](ctx, "1", condition, " LIMIT 1", args)
	return len(found) > 0, err
}

// Count is the number of matching rows.
func Count[T Model](ctx context.Context, condition sqltext.SQL, args ...any) (int, error) {
	return Value[T, int](ctx, "count(*)", condition, args...)
}

// Value reads one column of one row. The error is sql.ErrNoRows when no row matches. V is a pointer for a column that can be NULL.
func Value[T Model, V any](ctx context.Context, name, condition sqltext.SQL, args ...any) (V, error) {
	found, err := column[T, V](ctx, name, condition, " LIMIT 1", args)
	if err == nil && len(found) == 0 {
		err = sql.ErrNoRows
	}
	if err != nil {
		return *new(V), err
	}
	return found[0], nil
}

// Pluck reads one column of all matching rows.
func Pluck[T Model, V any](ctx context.Context, name, order, condition sqltext.SQL, args ...any) ([]V, error) {
	return column[T, V](ctx, name, condition, orderBy(order), args)
}

func orderBy(order sqltext.SQL) sqltext.SQL {
	if order == "" {
		return ""
	}
	return " ORDER BY " + order
}

func one[T Model](ctx context.Context, condition, tail sqltext.SQL, args []any) (*T, error) {
	list, err := read[T](ctx, condition, tail, args)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

// Select runs any query and reads each row into an R: a struct with db tags, or the type of the only column.
func Select[R any](ctx context.Context, text sqltext.SQL, args ...any) (list []*R, err error) {
	db, err := apiwrite.Reader(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, text, args...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	names, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		row := new(R)
		if err := rows.Scan(targets(row, names)...); err != nil {
			return nil, err
		}
		list = append(list, row)
	}
	return list, rows.Err()
}

// targets skips the columns without a field.
func targets(row any, names []string) []any {
	v := reflect.ValueOf(row).Elem()
	if v.Kind() != reflect.Struct || v.Type() == timeType {
		return []any{row}
	}
	fields, out := fieldsOf(v.Type()), make([]any, len(names))
	for i, name := range names {
		out[i] = new(any)
		if index, known := fields.index[name]; known {
			out[i] = v.FieldByIndex(index).Addr().Interface()
		}
	}
	return out
}

// read takes the columns that the table has now. A migration can run this code before a later one adds the other columns.
func read[T Model](ctx context.Context, condition, tail sqltext.SQL, args []any) ([]*T, error) {
	return Select[T](ctx, query[T](ctx, "*", condition, tail), args...)
}

func column[T Model, V any](ctx context.Context, name, condition, tail sqltext.SQL, args []any) ([]V, error) {
	rows, err := Select[V](ctx, query[T](ctx, name, condition, tail), args...)
	if err != nil {
		return nil, err
	}
	list := make([]V, len(rows))
	for i, row := range rows {
		list[i] = *row
	}
	return list, nil
}

func query[T Model](ctx context.Context, columns, condition, tail sqltext.SQL) sqltext.SQL {
	table := sqltext.Name((*new(T)).TableName())
	text := "SELECT " + columns + " FROM " + table + " WHERE (" + condition + ")"
	if keepsDeleted[T]() && ctx.Value(trashedKey{}) == nil {
		text += " AND " + table + ".deleted_at IS NULL"
	}
	return text + tail
}

// columns are the fields of a model with a db tag.
type columns struct {
	names []string
	index map[string][]int
}

var modelColumns sync.Map // reflect.Type to *columns

func fieldsOf(t reflect.Type) *columns {
	if known, ok := modelColumns.Load(t); ok {
		return known.(*columns)
	}
	c := &columns{index: map[string][]int{}}
	c.add(t, nil)
	modelColumns.Store(t, c)
	return c
}

func (c *columns) add(t reflect.Type, parent []int) {
	for i := range t.NumField() {
		field, index := t.Field(i), append(parent[:len(parent):len(parent)], i)
		if name, _, _ := strings.Cut(field.Tag.Get("db"), ","); name != "" {
			c.names, c.index[name] = append(c.names, name), index
		} else if field.Anonymous {
			c.add(field.Type, index)
		}
	}
}
