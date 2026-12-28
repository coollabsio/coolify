package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"modernc.org/sqlite"
)

// lockWait is how long a transaction waits for the one that writes.
const lockWait = 30 * time.Second

// slowWrite is how long a transaction can write before the log names it: all other writes wait for it.
const slowWrite = 2 * time.Second

func openSQLite(address string, readOnly bool) (*sql.DB, error) {
	path := sqlitePath(address)
	if path == "" || strings.Contains(path, "?") {
		return nil, errors.New("DATABASE_URL is not valid: use sqlite:/path/to/file")
	}
	query := url.Values{"_dqs": {"0"}, "_pragma": {"foreign_keys(1)", "journal_mode(wal)", "synchronous(normal)",
		fmt.Sprintf("busy_timeout(%d)", lockWait.Milliseconds())}}
	if readOnly {
		query.Add("_pragma", "query_only(1)")
	}
	real, err := sqlite.NewConnector("file:" + (&url.URL{Path: path}).EscapedPath() + "?" + query.Encode())
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(connector{real, &texts{}})
	db.SetMaxIdleConns(8)
	db.SetConnMaxIdleTime(time.Minute)
	return db, nil
}

type connector struct {
	driver.Connector
	texts *texts
}

func (c connector) Connect(ctx context.Context) (driver.Conn, error) {
	real, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	link, ok := real.(remote)
	if !ok {
		return nil, errors.Join(errors.New("the SQLite driver has no contexts"), real.Close())
	}
	return &conn{real: link, texts: c.texts}, nil
}

// remote is what the SQLite driver must support.
type remote interface {
	driver.Conn
	driver.ExecerContext
	driver.QueryerContext
}

type unitKey struct{}

// unit is one unit of work. Its transaction is set while it can write.
type unit struct {
	outer   *unit
	claimed atomic.Bool
	writer  atomic.Pointer[conn]
}

func unitOf(ctx context.Context) *unit {
	u, _ := ctx.Value(unitKey{}).(*unit)
	return u
}

// writerOf is the connection of the transaction around ctx that writes now, or nil.
func writerOf(ctx context.Context) *conn {
	for u := unitOf(ctx); u != nil; u = u.outer {
		if c := u.writer.Load(); c != nil {
			return c
		}
	}
	return nil
}

// conn is a connection to the file. A transaction starts for SQLite at its first write or lock. The reads before it see each
// committed change, as in PostgreSQL, and block nobody.
type conn struct {
	real  remote
	texts *texts
	// mu protects real, because a unit of work can use the connection of the unit around it.
	mu     sync.Mutex
	tx     *transaction
	broken bool
}

type transaction struct {
	ctx      context.Context
	snapshot bool  // All reads see the same state.
	unit     *unit // It is nil when the unit has another transaction already.
	started  bool
	since    time.Time
	first    string
	// host is the connection of the outer transaction that this one is a part of, as the savepoint name.
	host *conn
	name string
}

var savepoints atomic.Int64

func (c *conn) command(ctx context.Context, text string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.real.ExecContext(ctx, text, nil)
	return err
}

// boundary starts or ends a transaction. The driver can report the end of ctx although the statement ran, and the interrupt can
// also stop the ROLLBACK after it. In the pool, the open transaction would then keep all others from writing. So the pool drops
// the connection after an error, which ends its transaction.
func (c *conn) boundary(ctx context.Context, text string) error {
	err := c.command(ctx, text)
	if err != nil {
		c.broken = true
	}
	return err
}

// IsValid tells the pool whether it can use the connection again.
func (c *conn) IsValid() bool {
	real, ok := c.real.(driver.Validator)
	return !c.broken && (!ok || real.IsValid())
}

func (c *conn) BeginTx(ctx context.Context, options driver.TxOptions) (driver.Tx, error) {
	c.tx = &transaction{ctx: ctx, snapshot: options.ReadOnly || sql.IsolationLevel(options.Isolation) >= sql.LevelRepeatableRead}
	if u := unitOf(ctx); u != nil && u.claimed.CompareAndSwap(false, true) {
		c.tx.unit = u
	}
	return c, nil
}

// target is the connection for a statement. It starts the transaction when that is necessary.
func (c *conn) target(ctx context.Context, s *statement) (*conn, error) {
	t := c.tx
	switch {
	case t == nil && s.writes:
		if host := writerOf(ctx); host != nil {
			return host, nil
		}
		return c, nil
	case t == nil || !t.started && !s.writes && !t.snapshot:
		return c, nil
	case t.started && t.host != nil:
		return t.host, nil
	case t.started:
		return c, nil
	case t.snapshot:
		t.started = true
		return c, c.boundary(t.ctx, "BEGIN")
	}
	t.since, t.first = time.Now(), s.text
	if host := writerOf(t.ctx); host != nil {
		t.name = "nested" + strconv.FormatInt(savepoints.Add(1), 10)
		if err := host.command(t.ctx, "SAVEPOINT "+t.name); err != nil {
			return nil, err
		}
		t.host, t.started = host, true
		return host, nil
	}
	if err := c.boundary(t.ctx, "BEGIN IMMEDIATE"); err != nil {
		return nil, err
	}
	if waited := time.Since(t.since); waited > slowWrite {
		log.Printf("database: a transaction waited %s to write: %.120s", waited.Round(time.Millisecond), t.first)
	}
	t.started, t.since = true, time.Now()
	if t.unit != nil {
		t.unit.writer.Store(c)
	}
	return c, nil
}

func (c *conn) end(own, nested string) error {
	t := c.tx
	c.tx = nil
	if t == nil {
		return nil
	}
	if t.unit != nil {
		defer t.unit.claimed.Store(false)
		t.unit.writer.Store(nil)
	}
	if !t.started {
		return nil
	}
	ctx := context.WithoutCancel(t.ctx)
	if t.host != nil {
		return t.host.command(ctx, strings.ReplaceAll(nested, "?", t.name))
	}
	err := c.boundary(ctx, own)
	if kept := time.Since(t.since); !t.snapshot && kept > slowWrite {
		log.Printf("database: a transaction kept all others from writing for %s: %.120s", kept.Round(time.Millisecond), t.first)
	}
	if err != nil && own == "COMMIT" {
		return errors.Join(err, c.command(ctx, "ROLLBACK"))
	}
	return err
}

func (c *conn) Commit() error { return c.end("COMMIT", "RELEASE ?") }

func (c *conn) Rollback() error { return c.end("ROLLBACK", "ROLLBACK TO ?; RELEASE ?") }

func (c *conn) translated(ctx context.Context, query string) (*statement, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.texts.translated(ctx, query, c.real)
}

func (c *conn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	s, err := c.translated(ctx, query)
	if err != nil {
		return nil, err
	}
	at, err := c.target(ctx, s)
	if err != nil {
		return nil, err
	}
	at.mu.Lock()
	defer at.mu.Unlock()
	result, err := at.real.ExecContext(ctx, s.text, args)
	if s.changesTables {
		c.texts.forget()
	}
	return result, explained(err, s)
}

func (c *conn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	s, err := c.translated(ctx, query)
	if err != nil {
		return nil, err
	}
	at, err := c.target(ctx, s)
	if err != nil {
		return nil, err
	}
	at.mu.Lock()
	defer at.mu.Unlock()
	real, err := at.real.QueryContext(ctx, s.text, args)
	if err != nil {
		return nil, explained(err, s)
	}
	names := real.Columns()
	r := &rows{real: real, on: at, names: names, kinds: make([]string, len(names)), values: make([]driver.Value, len(names))}
	if typed, ok := real.(driver.RowsColumnTypeDatabaseTypeName); ok {
		for i := range names {
			r.kinds[i] = typed.ColumnTypeDatabaseTypeName(i)
		}
	}
	return r, nil
}

// explained logs a statement that SQLite does not accept, which only a developer can repair. The callers hide such errors.
func explained(err error, s *statement) error {
	if refused, ok := errors.AsType[*sqlite.Error](err); ok && refused.Code() == 1 {
		err = fmt.Errorf("%w in: %s", err, s.text)
		log.Print("database: ", err)
	}
	return err
}

func (c *conn) Close() error { return errors.Join(c.Rollback(), c.real.Close()) }

func (c *conn) Begin() (driver.Tx, error) { return c.BeginTx(context.Background(), driver.TxOptions{}) }

func (c *conn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("the SQLite connection has no prepared statements")
}

// timeFormat is how SQLite keeps a time, so that the order of the texts is the order of the times.
const timeFormat = "2006-01-02 15:04:05.999999"

// CheckNamedValue turns an argument into a value of SQLite. A list becomes a JSON array, which json_each reads.
func (c *conn) CheckNamedValue(arg *driver.NamedValue) error {
	if valuer, ok := arg.Value.(driver.Valuer); ok {
		if v := reflect.ValueOf(valuer); v.Kind() == reflect.Pointer && v.IsNil() {
			arg.Value = nil
			return nil
		}
		value, err := valuer.Value()
		if err != nil {
			return err
		}
		arg.Value = value
	}
	v := reflect.ValueOf(arg.Value)
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			arg.Value = nil
			return nil
		}
		v = v.Elem()
		arg.Value = v.Interface()
	}
	switch value := arg.Value.(type) {
	case nil:
		return nil
	case time.Time:
		arg.Value = value.UTC().Format(timeFormat)
		return nil
	}
	switch v.Kind() {
	case reflect.Slice, reflect.Array, reflect.Map, reflect.Struct:
		if v.Kind() == reflect.Slice && v.IsNil() {
			arg.Value = nil
			return nil
		}
		if v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.Uint8 {
			arg.Value = string(v.Bytes())
			return nil
		}
		text, err := json.Marshal(arg.Value)
		arg.Value = string(text)
		return err
	}
	value, err := driver.DefaultParameterConverter.ConvertValue(arg.Value)
	arg.Value = value
	return err
}

type rows struct {
	real   driver.Rows
	on     *conn
	names  []string
	kinds  []string
	values []driver.Value
}

func (r *rows) Columns() []string { return r.names }

func (r *rows) ColumnTypeDatabaseTypeName(i int) string { return r.kinds[i] }

func (r *rows) Close() error {
	r.on.mu.Lock()
	defer r.on.mu.Unlock()
	return r.real.Close()
}

func (r *rows) Next(row []driver.Value) error {
	r.on.mu.Lock()
	defer r.on.mu.Unlock()
	if err := r.real.Next(row); err != nil {
		return err
	}
	for i, value := range row {
		switch value := value.(type) {
		case int64:
			if r.kinds[i] == "BOOLEAN" {
				row[i] = value != 0
			}
		case float64:
			if r.kinds[i] == "NUMERIC" {
				row[i] = strconv.FormatFloat(value, 'f', -1, 64)
			}
		case string:
			if r.kinds[i] == "JSON TEXT" {
				row[i] = []byte(value)
			}
		}
	}
	return nil
}

func (r *rows) NextRow() error { return r.Next(r.values) }

var timeType = reflect.TypeFor[time.Time]()

// ScanColumn also reads what the column type does not tell: a time or a list from an expression.
func (r *rows) ScanColumn(scan driver.ScanContext, i int, target any) error {
	value := r.values[i]
	text, isText := value.(string)
	if !isText {
		return sql.ConvertAssign(scan, target, value)
	}
	switch target := target.(type) {
	case *sql.NullTime, *sql.Null[time.Time]:
		at, err := parseTime(text)
		if err != nil {
			return err
		}
		return sql.ConvertAssign(scan, target, at)
	case *any, *string, sql.Scanner:
		return sql.ConvertAssign(scan, target, value)
	}
	kind := reflect.TypeOf(target).Elem()
	for kind.Kind() == reflect.Pointer {
		kind = kind.Elem()
	}
	switch {
	case kind == timeType:
		at, err := parseTime(text)
		if err != nil {
			return err
		}
		return sql.ConvertAssign(scan, target, at)
	case kind.Kind() == reflect.Slice && kind.Elem().Kind() == reflect.Uint8:
		return sql.ConvertAssign(scan, target, []byte(text))
	case kind.Kind() == reflect.Slice:
		return json.Unmarshal([]byte(text), target)
	}
	return sql.ConvertAssign(scan, target, value)
}

func parseTime(text string) (time.Time, error) {
	for _, layout := range []string{"2006-01-02 15:04:05", time.DateOnly, time.RFC3339, "2006-01-02 15:04:05Z07:00", "2006-01-02 15:04:05Z07"} {
		if at, err := time.Parse(layout, text); err == nil {
			return at.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("%q is not a time", text)
}
