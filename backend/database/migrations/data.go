package migrations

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
	"app/internal/sqltext"

	"go.laravel.com/db"
)

// Services is what the migrations of rows need besides the database.
type Services struct {
	// Write has the key, the queue and the Redis cache.
	Write *apiwrite.Service
	// Log gets one line for each problem that does not stop the run. The lines have no secrets.
	Log func(format string, args ...any)
}

type servicesKey struct{}

// With gives the migrations that run with the context their services.
func With(ctx context.Context, services Services) context.Context {
	return context.WithValue(ctx, servicesKey{}, services)
}

func servicesOf(ctx context.Context) Services { return ctx.Value(servicesKey{}).(Services) }

// run reads and changes rows in a migration.
type run struct {
	Services
	ctx context.Context
}

func newRun(ctx context.Context) *run { return &run{Services: servicesOf(ctx), ctx: ctx} }

const chunk = 500

// timeSQL is now() of PHP in SQL: without parts of a second, which PostgreSQL would round up.
const timeSQL = "date_trunc('second', now())"

func (r *run) exec(query string, args ...any) error {
	_, err := db.From(r.ctx).ExecContext(r.ctx, query, args...)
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
	rows, err := db.From(r.ctx).QueryContext(r.ctx, query, args...)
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
			sets = append(sets, fmt.Sprintf("%q = %s", column, timeSQL))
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
func (r *run) unit() (*apiwrite.Unit, error) {
	unit, after := r.Write.Joined(r.ctx, sqltext.On(db.From(r.ctx)))
	return unit, db.AfterCommit(r.ctx, func(ctx context.Context) error {
		if err := after(ctx); err != nil {
			r.Log("A task after a migration failed: %v", err)
		}
		return nil
	})
}

// encryptColumns encrypts all texts of the columns. The values that PHP reads as false become null.
func encryptColumns(table string, columns ...string) func(*run) error {
	return func(r *run) error {
		return r.change(table, strings.Join(columns, " "), "", func(item row) changes {
			c := changes{}
			for _, column := range columns {
				c[column] = nil
				if item.truthy(column) {
					c[column] = r.encrypt(item.text(column))
				}
			}
			return c
		})
	}
}

// encryptPlain encrypts the texts that the key of this installation cannot read.
func (r *run) encryptPlain(table string, columns ...string) error {
	return r.change(table, strings.Join(columns, " "), "", func(item row) changes {
		c := changes{}
		for _, column := range columns {
			if _, encrypted := r.decrypt(item.text(column)); item.truthy(column) && !encrypted {
				c[column] = r.encrypt(item.text(column))
			}
		}
		return c
	})
}
