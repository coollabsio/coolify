// Package latetx opens a database whose transactions take a connection at their first statement, not at their start.
//
// A unit of work commits before slow work such as SSH commands and starts the next transaction at once. Without this package,
// that empty transaction keeps a connection of the pool until the slow work ends. A few slow servers then stop every request.
package latetx

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
)

// Open returns a database that takes the connections of its transactions from one database, and those of single queries from
// another one. A single query inside a transaction then never waits for a connection that another transaction keeps. The limits
// of both databases count only the connections in use.
func Open(transactions, queries *sql.DB) *sql.DB {
	late := sql.OpenDB(connector{transactions, queries})
	// These connections are only Go values.
	late.SetMaxIdleConns(0)
	return late
}

type connector struct{ transactions, queries *sql.DB }

func (c connector) Connect(context.Context) (driver.Conn, error) { return &conn{connector: c}, nil }

func (c connector) Driver() driver.Driver { return c.transactions.Driver() }

// remote is what the driver of db must support.
type remote interface {
	driver.ConnBeginTx
	driver.ExecerContext
	driver.QueryerContext
}

type conn struct {
	connector
	// lease and real are the connection, from the first statement to the end of the transaction. Only this conn uses it then.
	lease *sql.Conn
	real  remote
	// ctx and options are those of the transaction, and tx is set from its first statement.
	ctx     context.Context
	options driver.TxOptions
	tx      driver.Tx
}

// take returns the real connection. In a transaction, it starts the real one.
func (c *conn) take(ctx context.Context) (remote, error) {
	db := c.queries
	if c.ctx != nil {
		ctx, db = c.ctx, c.transactions
	}
	if c.lease == nil {
		lease, err := db.Conn(ctx)
		if err != nil {
			return nil, err
		}
		err = lease.Raw(func(real any) error {
			var ok bool
			if c.real, ok = real.(remote); !ok {
				return errors.New("latetx cannot use this driver")
			}
			return nil
		})
		if err != nil {
			return nil, errors.Join(err, lease.Close())
		}
		c.lease = lease
	}
	if c.ctx != nil && c.tx == nil {
		tx, err := c.real.BeginTx(ctx, c.options)
		if err != nil {
			return nil, err
		}
		c.tx = tx
	}
	return c.real, nil
}

func (c *conn) BeginTx(ctx context.Context, options driver.TxOptions) (driver.Tx, error) {
	c.ctx, c.options = ctx, options
	return c, nil
}

func (c *conn) end(finish func(driver.Tx) error) (err error) {
	if c.tx != nil {
		err = finish(c.tx)
	}
	c.ctx, c.tx = nil, nil
	return errors.Join(err, c.release())
}

func (c *conn) release() error {
	lease := c.lease
	c.lease, c.real = nil, nil
	if lease == nil {
		return nil
	}
	return lease.Close()
}

func (c *conn) Commit() error { return c.end(driver.Tx.Commit) }

func (c *conn) Rollback() error { return c.end(driver.Tx.Rollback) }

func (c *conn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	real, err := c.take(ctx)
	if err != nil {
		return nil, err
	}
	return real.ExecContext(ctx, query, args)
}

// QueryContext returns the rows of the driver, because they can scan more types than the interface shows, for example arrays.
func (c *conn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	real, err := c.take(ctx)
	if err != nil {
		return nil, err
	}
	return real.QueryContext(ctx, query, args)
}

// CheckNamedValue leaves each argument as it is, as pgx does.
func (c *conn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c *conn) Close() error { return c.Rollback() }

func (c *conn) Begin() (driver.Tx, error) { return c.BeginTx(context.Background(), driver.TxOptions{}) }

func (c *conn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("latetx has no prepared statements")
}
