package apiwrite

import (
	"errors"
	"slices"
	"sync"

	"app/internal/sqltext"
)

var errRowChanged = errors.New("the row changed during the request")

// Bind is New for a typed model of app/models. written gets the stored row after each write of the record.
func (u *Unit) Bind(kind string, written func(row *Map) error) *Record {
	rec := u.New(kind)
	rec.bound = written
	return rec
}

// BindStored is Bind for a saved model with its raw column values.
func (u *Unit) BindStored(kind string, raw *Map, written func(row *Map) error) (*Record, error) {
	m := ModelOf(kind)
	raw, err := u.inColumnOrder(m.Table, raw)
	if err != nil {
		return nil, err
	}
	rec := &Record{Model: m, Exists: true, unit: u, raw: raw, bound: written}
	rec.sync()
	return rec, u.fire(rec, "retrieved")
}

var tableColumns sync.Map // table name to []string

// inColumnOrder sorts the values as SELECT * does. The fields of a typed model can have another order, and the changed
// fields in the audit log follow the order of the values.
func (u *Unit) inColumnOrder(table string, raw *Map) (*Map, error) {
	columns, known := tableColumns.Load(table)
	if !known {
		rows, err := u.Tx.QueryContext(u.Ctx, "SELECT * FROM "+sqltext.Ident(table)+" LIMIT 0")
		if err != nil {
			return nil, err
		}
		names, err := rows.Columns()
		if err := errors.Join(err, rows.Close()); err != nil {
			return nil, err
		}
		tableColumns.Store(table, names)
		columns = names
	}
	out := M()
	for _, column := range slices.Concat(columns.([]string), raw.Keys()) {
		if raw.Has(column) && !out.Has(column) {
			out.Set(column, raw.Get(column))
		}
	}
	return out, nil
}

// Unit is the unit of work of the record.
func (r *Record) Unit() *Unit { return r.unit }

// Columns are the names of the raw values.
func (r *Record) Columns() []string { return r.raw.Keys() }
