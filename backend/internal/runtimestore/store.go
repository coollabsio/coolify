// Package runtimestore opens what Coolify keeps in Redis: the cache, the locks, the limits and the queues. An installation
// with SQLite has no Redis. Its address is sqlite:/path, and the same *redis.Client then runs the commands on that file, so
// that the callers do not know the difference.
//
// These files are not the database of Coolify. A poll of the queue or a counter must not wait for a long transaction there,
// and a backup must not contain old jobs. The cache and the queues have their own file, as their own database in Redis: a
// lock can have the name of a cache entry, and cache:clear must not delete locks.
package runtimestore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/redis/go-redis/v9/maintnotifications"
	_ "modernc.org/sqlite"
)

const scheme = "sqlite:"

// Open returns a client for a Redis address or for sqlite:/path. change can set options of a connection to Redis.
func Open(address string, change ...func(*redis.Options)) (*redis.Client, error) {
	if path, ok := strings.CutPrefix(address, scheme); ok {
		s, err := open(path)
		if err != nil {
			return nil, err
		}
		client := redis.NewClient(&redis.Options{Addr: address, MaxRetries: -1,
			MaintNotificationsConfig: &maintnotifications.Config{Mode: maintnotifications.ModeDisabled}})
		client.AddHook(hook{s})
		return client, nil
	}
	options, err := redis.ParseURL(address)
	if err != nil {
		return nil, errors.New("the address of Redis is not valid")
	}
	for _, change := range change {
		change(options)
	}
	return redis.NewClient(options), nil
}

// Of returns the file behind a client, or nil for a client of Redis.
func Of(client redis.UniversalClient) *Store {
	c, ok := client.(*redis.Client)
	if !ok {
		return nil
	}
	path, ok := strings.CutPrefix(c.Options().Addr, scheme)
	if !ok {
		return nil
	}
	mu.Lock()
	defer mu.Unlock()
	return stores[path]
}

// Store is one file. The processes of an installation share it, and all clients of a process share one Store.
type Store struct {
	db      *sql.DB
	watcher *sql.DB       // One connection that never writes, see version.
	writing chan struct{} // Writers of this process wait here in order. SQLite itself only tries again after a pause.
	pruned  time.Time     // Guarded by writing.
}

var (
	mu     sync.Mutex
	stores = map[string]*Store{}
)

// An entry with a field is a member of a hash, or of a sorted set with the score as its value. A string has no field.
// All times are Unix milliseconds. AUTOINCREMENT never gives the ID of a deleted job to another one.
const tables = `
CREATE TABLE IF NOT EXISTS entries (key TEXT NOT NULL, field TEXT NOT NULL, value TEXT NOT NULL, expires_at INTEGER, PRIMARY KEY (key, field)) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS entries_expires_at ON entries (expires_at) WHERE expires_at IS NOT NULL;
CREATE TABLE IF NOT EXISTS jobs (id INTEGER PRIMARY KEY AUTOINCREMENT, queue TEXT NOT NULL, payload TEXT NOT NULL, attempts INTEGER NOT NULL DEFAULT 0, available_at INTEGER NOT NULL, leased_until INTEGER);
CREATE INDEX IF NOT EXISTS jobs_next ON jobs (queue, leased_until, available_at, id);
`

func open(path string) (*Store, error) {
	mu.Lock()
	defer mu.Unlock()
	if s := stores[path]; s != nil {
		return s, nil
	}
	// The file holds arguments of jobs and tokens.
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("cannot open the runtime file: %w", err)
	}
	file.Close()
	query := url.Values{"_txlock": {"immediate"}, "_pragma": {"busy_timeout(10000)", "journal_mode(wal)", "synchronous(normal)"}}
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath()+"?"+query.Encode())
	if err != nil {
		return nil, err
	}
	watcher, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath()+"?_pragma=busy_timeout(10000)")
	if err != nil {
		return nil, err
	}
	watcher.SetMaxOpenConns(1)
	db.SetMaxIdleConns(4)
	db.SetConnMaxIdleTime(time.Minute)
	if _, err := db.Exec(tables); err != nil {
		db.Close()
		watcher.Close()
		return nil, fmt.Errorf("cannot prepare the runtime file %s: %w", path, err)
	}
	s := &Store{db: db, watcher: watcher, writing: make(chan struct{}, 1)}
	stores[path] = s
	return s, nil
}

// version changes with each write of any process. To read it costs much less than a query.
func (s *Store) version(ctx context.Context) (n int64, err error) {
	err = s.watcher.QueryRowContext(ctx, `PRAGMA data_version`).Scan(&n)
	return n, err
}

const pruneEvery = 10 * time.Minute

// update runs a unit of work that no other process can interrupt, like a script in Redis.
func (s *Store) update(ctx context.Context, run func(*Tx) (any, error)) (any, error) {
	select {
	case s.writing <- struct{}{}:
		defer func() { <-s.writing }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// A canceled commit could leave a claimed job without a worker.
	ctx = context.WithoutCancel(ctx)
	real, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer real.Rollback()
	tx := &Tx{ctx: ctx, db: real, now: time.Now().UnixMilli()}
	if now := time.Now(); now.Sub(s.pruned) > pruneEvery {
		tx.exec(`DELETE FROM entries WHERE expires_at<=?`, tx.now)
		s.pruned = now
	}
	reply, err := run(tx)
	if err := firstError(tx.err, err); err != nil {
		return nil, err
	}
	return reply, real.Commit()
}

func firstError(first, second error) error {
	if first != nil {
		return first
	}
	return second
}

// hook answers the commands of a client in place of a connection.
type hook struct{ *Store }

func (hook) DialHook(redis.DialHook) redis.DialHook {
	return func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("this installation has no Redis")
	}
}

// ProcessPipelineHook runs all commands in one unit, also those of a pipeline without a transaction.
func (h hook) ProcessPipelineHook(redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		replies := make([]any, len(cmds))
		_, err := h.update(ctx, func(tx *Tx) (any, error) {
			for i, cmd := range cmds {
				if name := cmd.Name(); name == "multi" || name == "exec" {
					continue
				}
				run, args, err := parse(cmd.Args())
				if err != nil {
					return nil, err
				}
				if replies[i], err = run.command(tx, args); err != nil {
					return nil, err
				}
			}
			return nil, nil
		})
		first := err
		for i, cmd := range cmds {
			if name := cmd.Name(); name == "multi" || name == "exec" {
				continue
			}
			failed := err
			if failed == nil {
				failed = answer(cmd, replies[i])
			}
			if failed != nil {
				cmd.SetErr(failed)
				first = firstError(first, failed)
			}
		}
		return first
	}
}

func (h hook) ProcessHook(redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		reply, err := h.run(ctx, cmd.Args())
		if err == nil {
			err = answer(cmd, reply)
		}
		if err != nil {
			cmd.SetErr(err)
		}
		return err
	}
}

func (s *Store) run(ctx context.Context, raw []any) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	run, args, err := parse(raw)
	if err != nil {
		return nil, err
	}
	if run.writes {
		return s.update(ctx, func(tx *Tx) (any, error) { return run.command(tx, args) })
	}
	tx := &Tx{ctx: ctx, db: s.db, now: time.Now().UnixMilli()}
	reply, err := run.command(tx, args)
	return reply, firstError(tx.err, err)
}

type parsed struct {
	command
	writes bool
}

func parse(raw []any) (parsed, []string, error) {
	args := make([]string, len(raw))
	for i, arg := range raw {
		var err error
		if args[i], err = text(arg); err != nil {
			return parsed{}, nil, err
		}
	}
	name := strings.ToLower(args[0])
	if run := reads[name]; run != nil {
		return parsed{run, false}, args[1:], nil
	}
	if run := writes[name]; run != nil {
		return parsed{run, true}, args[1:], nil
	}
	return parsed{}, nil, fmt.Errorf("runtimestore: the command %s is not supported", name)
}
