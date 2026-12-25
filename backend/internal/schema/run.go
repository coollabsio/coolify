package schema

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/cryptreader"
)

type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// run is one migration that runs.
type run struct {
	*Migrator
	ctx   context.Context
	name  string
	db    querier
	tx    *sql.Tx // nil without a transaction
	after []func(context.Context) error
	// tolerant is file.tolerant.
	tolerant bool
}

const chunk = 500

// now is now() of PHP in SQL: without parts of a second, which PostgreSQL would round up.
const now = "date_trunc('second', now())"

func (r *run) exec(query string, args ...any) error {
	_, err := r.db.ExecContext(r.ctx, query, args...)
	return err
}

// row has the columns of a row as text.
type row map[string]sql.NullString

func (r row) text(column string) string { return r[column].String }

// truthy is the condition $row->column of PHP for a text.
func (r row) truthy(column string) bool { return r.text(column) != "" && r.text(column) != "0" }

func (r row) is(column string) bool { return r.text(column) == "true" }

// rows reads whole columns as text. The query names its columns with AS where they are expressions.
func (r *run) rows(query string, args ...any) (list []row, err error) {
	rows, err := r.db.QueryContext(r.ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		values, targets := make([]sql.NullString, len(names)), make([]any, len(names))
		for i := range values {
			targets[i] = &values[i]
		}
		if err := rows.Scan(targets...); err != nil {
			return nil, err
		}
		item := row{}
		for i, name := range names {
			item[name] = values[i]
		}
		list = append(list, item)
	}
	return list, rows.Err()
}

// each reads the rows of a table by id in chunks. condition is SQL, or "" for all rows.
func (r *run) each(table, columns, condition string, fn func([]row) error) error {
	if condition != "" {
		condition = "(" + condition + ") AND "
	}
	var selected []string
	for column := range strings.FieldsSeq(columns) {
		selected = append(selected, fmt.Sprintf(`%[1]q::text AS %[1]q`, column))
	}
	last := fmt.Sprint(math.MinInt64)
	for {
		list, err := r.rows(fmt.Sprintf(`SELECT "id"::text AS "id", %s FROM %q WHERE %s "id" > $1::bigint ORDER BY %q."id" LIMIT %d`,
			strings.Join(selected, ", "), table, condition, table, chunk), last)
		if err != nil || len(list) == 0 {
			return err
		}
		last = list[len(list)-1].text("id")
		if err := fn(list); err != nil {
			return err
		}
	}
}

type changes map[string]any

// change writes the columns that fn returns for each row.
func (r *run) change(table, columns, condition string, fn func(row) changes) error {
	return r.each(table, columns, condition, func(list []row) error {
		for _, item := range list {
			if err := r.save(table, item.text("id"), fn(item)); err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *run) save(table, id string, c changes) error {
	if len(c) == 0 {
		return nil
	}
	var sets []string
	args := []any{id}
	for _, column := range slices.Sorted(maps.Keys(c)) {
		if c[column] == touch {
			sets = append(sets, fmt.Sprintf("%q = %s", column, now))
			continue
		}
		args = append(args, c[column])
		sets = append(sets, fmt.Sprintf("%q = $%d", column, len(args)))
	}
	return r.exec(fmt.Sprintf(`UPDATE %q SET %s WHERE "id" = $1::bigint`, table, strings.Join(sets, ", ")), args...)
}

type touched struct{}

// touch is the current time as a value of changes.
var touch touched

func (r *run) encrypt(text string) string { return r.Write.Crypt.EncryptString(text) }

func (r *run) decrypt(text string) (string, bool) {
	plain, err := r.Write.Crypt.DecryptString(text)
	return plain, err == nil
}

// variable reads a value of environment_variables, which PHP serializes before the encryption.
func (r *run) variable(text string) (string, bool) {
	plain, err := cryptreader.SerializedString(r.Write.Crypt, text)
	return plain, err == nil
}

// unit gives the models of the write routes. Only a migration in a transaction can use it.
func (r *run) unit() *apiwrite.Unit {
	unit, after := r.Write.Joined(r.ctx, r.tx)
	r.after = append(r.after, after)
	return unit
}
