package runtimestore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// Tx has the commands for a script. After an error, each command returns the zero value, and the script changes nothing.
type Tx struct {
	ctx context.Context
	db  interface {
		ExecContext(context.Context, string, ...any) (sql.Result, error)
		QueryContext(context.Context, string, ...any) (*sql.Rows, error)
		QueryRowContext(context.Context, string, ...any) *sql.Row
	}
	now int64
	err error
}

// live needs the current time as its argument.
const live = `(expires_at IS NULL OR expires_at>?)`

func (t *Tx) exec(query string, args ...any) int64 {
	if t.err != nil {
		return 0
	}
	result, err := t.db.ExecContext(t.ctx, query, args...)
	if err != nil {
		t.err = err
		return 0
	}
	n, _ := result.RowsAffected()
	return n
}

func (t *Tx) row(query string, args []any, into ...any) (found bool) {
	if t.err != nil {
		return false
	}
	err := t.db.QueryRowContext(t.ctx, query, args...).Scan(into...)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		t.err = err
	}
	return err == nil
}

func (t *Tx) list(query string, args ...any) []string {
	values := []string{}
	if t.err != nil {
		return values
	}
	rows, err := t.db.QueryContext(t.ctx, query, args...)
	if err != nil {
		t.err = err
		return values
	}
	defer rows.Close()
	for rows.Next() {
		var value string
		if t.err = rows.Scan(&value); t.err != nil {
			return values
		}
		values = append(values, value)
	}
	t.err = rows.Err()
	return values
}

func (t *Tx) reply(key, field string) any {
	var value string
	if !t.row(`SELECT value FROM entries WHERE key=? AND field=? AND `+live, []any{key, field, t.now}, &value) {
		return nil
	}
	return value
}

func (t *Tx) Get(key string) (value string, found bool) {
	value, found = t.reply(key, "").(string)
	return value, found
}

// Int is tonumber(GET key) or the fallback.
func (t *Tx) Int(key string, fallback int64) int64 {
	value, _ := t.Get(key)
	if n, err := strconv.ParseInt(value, 10, 64); err == nil {
		return n
	}
	return fallback
}

// Set replaces the value and its end. A ttl of 0 keeps it forever.
func (t *Tx) Set(key string, value any, ttl time.Duration) {
	var end any
	if ttl > 0 {
		end = t.now + ttl.Milliseconds()
	}
	t.exec(`INSERT INTO entries (key, field, value, expires_at) VALUES (?, '', ?, ?)
 ON CONFLICT (key, field) DO UPDATE SET value=excluded.value, expires_at=excluded.expires_at`, key, fmt.Sprint(value), end)
}

// Incr keeps the end of the counter.
func (t *Tx) Incr(key string) int64 { return t.add(key, 1) }

// Decr keeps the end of the counter.
func (t *Tx) Decr(key string) int64 { return t.add(key, -1) }

func (t *Tx) add(key string, by int64) int64 {
	value, found := t.Get(key)
	if !found {
		t.Set(key, by, 0)
		return by
	}
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		t.err = firstError(t.err, errors.New("runtimestore: the value is not a number"))
	}
	t.exec(`UPDATE entries SET value=? WHERE key=? AND field=''`, strconv.FormatInt(n+by, 10), key)
	return n + by
}

// keys supports one pattern: a prefix, in which a backslash makes the next character plain, and an asterisk.
func (t *Tx) keys(pattern string) (any, error) {
	prefix, ok := strings.CutSuffix(pattern, "*")
	plain := escaped.ReplaceAllString(prefix, "$1")
	if !ok || strings.ContainsAny(escaped.ReplaceAllString(prefix, ""), `*?[\`) {
		return nil, fmt.Errorf("runtimestore: the pattern %q is not a prefix", pattern)
	}
	return t.list(`SELECT DISTINCT key FROM entries WHERE substr(key, 1, length(?1))=?1 AND (expires_at IS NULL OR expires_at>?2) ORDER BY key`, plain, t.now), nil
}

var escaped = regexp.MustCompile(`\\(.)`)

func (t *Tx) Expire(key string, ttl time.Duration) int64 {
	return min(1, t.exec(`UPDATE entries SET expires_at=? WHERE key=? AND `+live, t.now+ttl.Milliseconds(), key, t.now))
}

func (t *Tx) Exists(keys ...string) (count int64) {
	for _, key := range keys {
		if t.row(`SELECT 1 FROM entries WHERE key=? AND `+live+` LIMIT 1`, []any{key, t.now}, new(int)) {
			count++
		}
	}
	return count
}

func (t *Tx) Del(keys ...string) (count int64) {
	for _, key := range keys {
		count += t.Exists(key)
		t.exec(`DELETE FROM entries WHERE key=?`, key)
	}
	return count
}

// Put sets a field of a hash, or the score of a member of a set. No hash or set of Coolify has an end.
func (t *Tx) Put(key, field, value string) {
	t.exec(`INSERT INTO entries (key, field, value) VALUES (?, ?, ?) ON CONFLICT (key, field) DO UPDATE SET value=excluded.value`, key, field, value)
}

func (t *Tx) Remove(key string, fields ...string) (count int64) {
	for _, field := range fields {
		count += t.exec(`DELETE FROM entries WHERE key=? AND field=?`, key, field)
	}
	return count
}

// Members returns the fields of a hash or the members of a set by name.
func (t *Tx) Members(key string) []string {
	return t.list(`SELECT field FROM entries WHERE key=? AND field<>'' AND `+live+` ORDER BY field`, key, t.now)
}

// Field reads a field of a hash.
func (t *Tx) Field(key, field string) string {
	value, _ := t.reply(key, field).(string)
	return value
}

// A Script is atomic. It has a version for Redis and a version for the file, and both must do the same.
type script func(tx *Tx, keys, args []string) any

var scripts = map[string]script{}

// NewScript is redis.NewScript with the version for the file. Call it for a package variable only. The reply is an int64,
// a string, a []any of both, or nil.
func NewScript(lua string, run func(tx *Tx, keys, args []string) any) *redis.Script {
	s := redis.NewScript(lua)
	scripts[s.Hash()] = run
	return s
}

// DeleteOwned deletes the key only while its value is the first argument, as the release of a lock.
func DeleteOwned(tx *Tx, keys, args []string) any {
	if owner, _ := tx.Get(keys[0]); owner != args[0] {
		return int64(0)
	}
	return tx.Del(keys[0])
}

func runScript(tx *Tx, args []string) (any, error) {
	run := scripts[args[0]]
	count, err := strconv.Atoi(args[1])
	if run == nil || err != nil || len(args) < 2+count {
		return nil, errors.New("runtimestore: the script has no version for SQLite")
	}
	return run(tx, args[2:2+count], args[2+count:]), nil
}

// Number reads an argument of a script that the caller gave as a number.
func Number(arg string) int64 {
	n, _ := strconv.ParseInt(arg, 10, 64)
	return n
}

// Seconds is Number as a duration.
func Seconds(arg string) time.Duration { return time.Duration(Number(arg)) * time.Second }
