package runtimestore

import (
	"context"
	"strings"
	"time"

	"go.laravel.com/queue"
	"go.laravel.com/queue/redisqueue"

	"github.com/redis/go-redis/v9"
)

// Queue is the part of a queue driver that Coolify uses.
type Queue interface {
	queue.Driver
	queue.Sizer
}

// NewQueue returns the driver for the queues of a client. Reserve waits up to block for a job.
func NewQueue(client redis.UniversalClient, block time.Duration) Queue {
	if s := Of(client); s != nil {
		return fileQueue{s, block}
	}
	return redisqueue.New(client, block)
}

// pollEvery is how often a waiting worker looks for a change of the file. The server pushes from another process, which
// cannot wake it.
const pollEvery = 100 * time.Millisecond

// fileQueue has the behavior of redisqueue.
type fileQueue struct {
	*Store
	block time.Duration
}

func (q fileQueue) Push(ctx context.Context, name string, payload []byte, delay time.Duration) error {
	_, err := q.update(ctx, func(tx *Tx) (any, error) {
		tx.exec(`INSERT INTO jobs (queue, payload, available_at) VALUES (?, ?, ?)`, name, string(payload), tx.after(delay))
		return nil, nil
	})
	return err
}

// after rounds up, so that a job never runs early.
func (t *Tx) after(delay time.Duration) int64 {
	return t.now + (max(0, delay) + time.Millisecond - 1).Milliseconds()
}

// Reserve returns no error when ctx ends. A job that comes due while it waits starts with the next call, as with Redis.
func (q fileQueue) Reserve(ctx context.Context, names []string) (queue.Reserved, error) {
	end := time.Now().Add(q.block)
	for {
		// Read it before the look, so that a push in between counts as a change.
		seen, err := q.version(ctx)
		ready := false
		if err == nil {
			ready, err = q.ready(ctx, names) // A look without a job must not take the lock for writing.
		}
		if ctx.Err() != nil {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if ready {
			// Another worker can be faster.
			if job, err := q.take(ctx, names); job != nil || err != nil {
				return job, err
			}
		}
		for changed := seen; changed == seen; {
			if !time.Now().Before(end) {
				return nil, nil
			}
			select {
			case <-ctx.Done():
				return nil, nil
			case <-time.After(pollEvery):
			}
			if changed, err = q.version(ctx); ctx.Err() != nil {
				return nil, nil
			} else if err != nil {
				return nil, err
			}
		}
	}
}

const (
	lapsed = `queue=? AND leased_until<=?`
	due    = `queue=? AND leased_until IS NULL AND available_at<=?`
)

func (q fileQueue) ready(ctx context.Context, names []string) (bool, error) {
	if len(names) == 0 {
		return false, nil
	}
	now := time.Now().UnixMilli()
	parts, args := []string{}, []any{}
	for _, name := range names {
		parts = append(parts, `EXISTS (SELECT 1 FROM jobs WHERE `+lapsed+`) OR EXISTS (SELECT 1 FROM jobs WHERE `+due+`)`)
		args = append(args, name, now, name, now)
	}
	var found bool
	err := q.db.QueryRowContext(ctx, `SELECT `+strings.Join(parts, ` OR `), args...).Scan(&found)
	return found, err
}

// take prefers a job whose lease ended, then the one that waits longest.
func (q fileQueue) take(ctx context.Context, names []string) (queue.Reserved, error) {
	j := &job{store: q.Store}
	found, err := q.update(ctx, func(tx *Tx) (any, error) {
		for _, name := range names {
			var payload string
			if tx.row(`SELECT id, payload, attempts FROM jobs WHERE `+lapsed+` ORDER BY leased_until, id LIMIT 1`, []any{name, tx.now}, &j.id, &payload, &j.attempts) ||
				tx.row(`SELECT id, payload, attempts FROM jobs WHERE `+due+` ORDER BY available_at, id LIMIT 1`, []any{name, tx.now}, &j.id, &payload, &j.attempts) {
				j.queue, j.payload = name, []byte(payload)
				j.attempts++
				tx.exec(`UPDATE jobs SET attempts=?, leased_until=? WHERE id=?`, j.attempts, tx.after(queue.Lease), j.id)
				return true, nil
			}
		}
		return false, nil
	})
	if err != nil || found != true {
		return nil, err
	}
	return j, nil
}

func (q fileQueue) Clear(ctx context.Context, name string) (int64, error) {
	n, err := q.update(ctx, func(tx *Tx) (any, error) { return tx.exec(`DELETE FROM jobs WHERE queue=?`, name), nil })
	count, _ := n.(int64)
	return count, err
}

func (q fileQueue) Sizes(ctx context.Context, name string) (sizes queue.Sizes, err error) {
	now := time.Now().UnixMilli()
	err = q.db.QueryRowContext(ctx, `SELECT coalesce(sum(leased_until<=?1 OR leased_until IS NULL AND available_at<=?1), 0),
 coalesce(sum(leased_until IS NULL AND available_at>?1), 0), coalesce(sum(leased_until>?1), 0) FROM jobs WHERE queue=?2`, now, name).
		Scan(&sizes.Pending, &sizes.Delayed, &sizes.Reserved)
	return sizes, err
}

// Waiting is a job without a worker.
type Waiting struct {
	Payload string
	DueAt   time.Time // Zero for a job that can start now.
}

// Next returns at most limit jobs that can start now, in the order in which Reserve takes them, and as many delayed ones.
func (s *Store) Next(ctx context.Context, name string, limit int) ([]Waiting, error) {
	now := time.Now().UnixMilli()
	var jobs []Waiting
	for _, query := range []string{
		`SELECT payload, 0 FROM jobs WHERE queue=?1 AND (leased_until<=?2 OR leased_until IS NULL AND available_at<=?2) ORDER BY leased_until IS NULL, leased_until, available_at, id LIMIT ?3`,
		`SELECT payload, available_at FROM jobs WHERE queue=?1 AND leased_until IS NULL AND available_at>?2 ORDER BY available_at, id LIMIT ?3`,
	} {
		rows, err := s.db.QueryContext(ctx, query, name, now, limit)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var job Waiting
			var due int64
			if err := rows.Scan(&job.Payload, &due); err != nil {
				rows.Close()
				return nil, err
			}
			if due > 0 {
				job.DueAt = time.UnixMilli(due)
			}
			jobs = append(jobs, job)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return jobs, nil
}

type job struct {
	store    *Store
	id       int64
	queue    string
	payload  []byte
	attempts int
}

func (j *job) Queue() string   { return j.queue }
func (j *job) Payload() []byte { return j.payload }
func (j *job) Attempts() int   { return j.attempts }

func (j *job) Renew(ctx context.Context) (bool, error) {
	return j.settle(ctx, `UPDATE jobs SET leased_until=?1`, queue.Lease)
}

func (j *job) Delete(ctx context.Context) (bool, error) { return j.settle(ctx, `DELETE FROM jobs`, 0) }

func (j *job) Release(ctx context.Context, delay time.Duration) (bool, error) {
	return j.settle(ctx, `UPDATE jobs SET leased_until=NULL, available_at=?1`, delay)
}

// settle changes the job only while this worker owns it: another worker that took it counted one more attempt.
func (j *job) settle(ctx context.Context, change string, delay time.Duration) (bool, error) {
	n, err := j.store.update(ctx, func(tx *Tx) (any, error) {
		return tx.exec(change+` WHERE ?1 IS NOT NULL AND id=?2 AND attempts=?3 AND leased_until IS NOT NULL`, tx.after(delay), j.id, j.attempts), nil
	})
	return n == int64(1), err
}
