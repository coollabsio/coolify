package latetx

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"slices"
	"testing"
	"time"
)

// server records what reaches the database. Its connections answer each query with one row: the text of the query and a null.
type server struct{ log []string }

func (s *server) Connect(context.Context) (driver.Conn, error) { return &link{s}, nil }
func (s *server) Driver() driver.Driver                        { return nil }

type link struct{ *server }

func (l *link) add(text string) error                    { l.log = append(l.log, text); return nil }
func (l *link) Prepare(string) (driver.Stmt, error)      { return nil, errors.New("unused") }
func (l *link) Close() error                             { return nil }
func (l *link) Begin() (driver.Tx, error)                { return nil, errors.New("unused") }
func (l *link) Commit() error                            { return l.add("commit") }
func (l *link) Rollback() error                          { return l.add("rollback") }
func (l *link) CheckNamedValue(*driver.NamedValue) error { return nil }

func (l *link) BeginTx(_ context.Context, options driver.TxOptions) (driver.Tx, error) {
	if options.ReadOnly {
		return l, l.add("begin read only")
	}
	return l, l.add("begin")
}

func (l *link) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	return driver.RowsAffected(1), l.add(query)
}

func (l *link) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	return &answer{text: query}, l.add(query)
}

type answer struct {
	text string
	done bool
}

func (a *answer) Columns() []string { return []string{"a", "b"} }
func (a *answer) Close() error      { return nil }
func (a *answer) Next(row []driver.Value) error {
	if a.done {
		return io.EOF
	}
	row[0], row[1], a.done = []byte(a.text), nil, true
	return nil
}

// NextRow and ScanColumn are the way of pgx to scan an array into a slice.
func (a *answer) NextRow() error { return a.Next(make([]driver.Value, 2)) }

func (a *answer) ScanColumn(scan driver.ScanContext, at int, target any) error {
	if list, ok := target.(*[]string); ok {
		*list = []string{a.text}
		return nil
	}
	return sql.ConvertAssign(scan, target, []any{[]byte(a.text), nil}[at])
}

func open(t *testing.T) (*server, *sql.DB, context.Context) {
	fake := &server{}
	transactions, queries := sql.OpenDB(fake), sql.OpenDB(fake)
	transactions.SetMaxOpenConns(1)
	queries.SetMaxOpenConns(1)
	late := Open(transactions, queries)
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(func() { stop(); late.Close(); transactions.Close(); queries.Close() })
	return fake, late, ctx
}

func TestATransactionWithoutAStatementTakesNoConnection(t *testing.T) {
	fake, late, ctx := open(t)
	waiting, err := late.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	other, err := late.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.ExecContext(ctx, "one"); err != nil {
		t.Fatalf("the only connection is not free: %v", err)
	}
	if err := errors.Join(other.Commit(), waiting.Rollback()); err != nil {
		t.Fatal(err)
	}
	if want := []string{"begin", "one", "commit"}; !slices.Equal(fake.log, want) {
		t.Errorf("the database got %v", fake.log)
	}
}

func TestATransactionKeepsItsStatementsTogether(t *testing.T) {
	fake, late, ctx := open(t)
	tx, _ := late.BeginTx(ctx, nil)
	var text string
	var none *string
	if err := tx.QueryRowContext(ctx, "one").Scan(&text, &none); err != nil || text != "one" || none != nil {
		t.Fatalf("%q, %v, %v", text, none, err)
	}
	if _, err := tx.ExecContext(ctx, "two"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := late.QueryRowContext(ctx, "three").Scan(&text, &none); err != nil {
		t.Fatal(err)
	}
	if want := []string{"begin", "one", "two", "rollback", "three"}; !slices.Equal(fake.log, want) {
		t.Errorf("the database got %v", fake.log)
	}
}

func TestASingleQueryDoesNotWaitForATransaction(t *testing.T) {
	fake, late, ctx := open(t)
	tx, _ := late.BeginTx(ctx, nil)
	if _, err := tx.ExecContext(ctx, "one"); err != nil {
		t.Fatal(err)
	}
	if _, err := late.ExecContext(ctx, "two"); err != nil {
		t.Fatalf("a query in a transaction has no connection: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if want := []string{"begin", "one", "two", "commit"}; !slices.Equal(fake.log, want) {
		t.Errorf("the database got %v", fake.log)
	}
}

func TestTheEndOfTheContextFreesTheConnection(t *testing.T) {
	fake, late, ctx := open(t)
	gone, leave := context.WithCancel(ctx)
	tx, _ := late.BeginTx(gone, nil)
	if _, err := tx.ExecContext(gone, "one"); err != nil {
		t.Fatal(err)
	}
	leave()
	next, _ := late.BeginTx(ctx, nil)
	if _, err := next.ExecContext(ctx, "two"); err != nil {
		t.Fatal(err)
	}
	if err := next.Commit(); err != nil {
		t.Fatal(err)
	}
	if want := []string{"begin", "one", "rollback", "begin", "two", "commit"}; !slices.Equal(fake.log, want) {
		t.Errorf("the database got %v", fake.log)
	}
	if err := tx.Commit(); err == nil {
		t.Error("a commit after the end of the context must fail")
	}
}

func TestATransactionScansTheTypesOfTheDriver(t *testing.T) {
	fake, late, ctx := open(t)
	tx, err := late.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	var list []string
	var none *string
	if err := tx.QueryRowContext(ctx, "one").Scan(&list, &none); err != nil || !slices.Equal(list, []string{"one"}) {
		t.Fatalf("%v, %v", list, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if want := []string{"begin read only", "one", "commit"}; !slices.Equal(fake.log, want) {
		t.Errorf("the database got %v", fake.log)
	}
}
