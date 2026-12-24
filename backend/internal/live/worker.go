package live

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"app/internal/handoff"
	"github.com/redis/go-redis/v9"
	"go.laravel.com/queue"
	"go.laravel.com/queue/redisqueue"
)

// Worker runs the jobs of the Go queues. Each job moves from the inbox to the
// ready queue once its unique lock is held, and then to one of the slots.
// Redis holds a lease per running job, so a crashed worker loses no job.
type Worker struct {
	*Deps
	Concurrency int
	Grace       time.Duration // How long running jobs may continue after shutdown starts.
	Debug       bool          // Log the errors of jobs. Only for tests.
	HandBack    bool          // Give each job to PHP when it is due, instead of running it.
}

var errShutdown = errors.New("the worker stopped before the job finished")

// Run works until ctx ends, then waits for running jobs up to Grace.
func (w *Worker) Run(ctx context.Context) {
	running, stop := context.WithCancelCause(context.WithoutCancel(ctx))
	defer stop(nil)
	defer context.AfterFunc(ctx, func() {
		time.AfterFunc(w.Grace, func() { stop(errShutdown) })
	})()
	driver := redisqueue.New(w.Queue.Redis, time.Second)
	var group sync.WaitGroup
	group.Go(func() { w.loop(ctx, running, driver, w.Queue.InboxName(), w.admit) })
	for range max(1, w.Concurrency) {
		group.Go(func() { w.loop(ctx, running, driver, w.Queue.ReadyName(), w.process) })
	}
	group.Wait()
}

// Return gives all jobs of the Go queues to PHP and ends when none is left. It waits for delayed jobs and for the lease
// of a job that ran when another worker stopped.
func (w *Worker) Return(ctx context.Context) error {
	w.HandBack = true
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	driver := redisqueue.New(w.Queue.Redis, 0)
	left := func() (n int, err error) {
		for _, name := range []string{w.Queue.InboxName(), w.Queue.ReadyName()} {
			sizes, err := driver.Sizes(ctx, name)
			if err != nil {
				return 0, errors.New("cannot read the Go queues")
			}
			n += int(sizes.Pending + sizes.Delayed + sizes.Reserved)
		}
		return n, nil
	}
	n, err := left()
	if n == 0 || err != nil {
		return err
	}
	log.Printf("live: giving %d jobs to PHP", n)
	var running sync.WaitGroup
	defer running.Wait()
	defer stop()
	running.Go(func() { w.Run(ctx) })
	for n > 0 && ctx.Err() == nil {
		pause(ctx, time.Second)
		if n, err = left(); err != nil && ctx.Err() == nil {
			return err
		}
	}
	return nil
}

// Drain runs the jobs that are ready now, one at a time, and at most limit
// attempts when limit is positive. It leaves delayed jobs.
func (w *Worker) Drain(ctx context.Context, limit int) error {
	driver := redisqueue.New(w.Queue.Redis, 0)
	for attempts := 0; limit <= 0 || attempts < limit; {
		inbox, err := driver.Reserve(ctx, []string{w.Queue.InboxName()})
		if err != nil {
			return err
		}
		if inbox != nil {
			w.admit(ctx, driver, inbox)
			continue
		}
		job, err := driver.Reserve(ctx, []string{w.Queue.ReadyName()})
		if job == nil || err != nil {
			return err
		}
		w.process(ctx, driver, job)
		attempts++
	}
	return nil
}

type step func(context.Context, *redisqueue.Driver, queue.Reserved)

func (w *Worker) loop(ctx, running context.Context, driver *redisqueue.Driver, name string, next step) {
	for ctx.Err() == nil {
		if w.down(running) {
			pause(ctx, time.Second)
			continue
		}
		// A canceled call could leave a claimed job without a runner.
		// The driver waits one second at most, so shutdown stays fast.
		job, err := driver.Reserve(running, []string{name})
		if err != nil {
			log.Print("live: cannot read the Go queue")
			pause(ctx, time.Second)
			continue
		}
		if job != nil {
			next(running, driver, job)
		}
	}
}

func pause(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// down reports maintenance mode, in which Horizon also starts no job.
func (w *Worker) down(ctx context.Context) bool {
	n, err := w.Redis.Exists(ctx, w.CachePrefix+"illuminate:foundation:down").Result()
	return err != nil || n > 0
}

// settling lets a job record its result after its own context ended.
func settling(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
}

// copyFor is how long a second copy of a job is recognized. A worker that stops between the push to the ready queue and
// the delete from the inbox leaves the job in both, and the next admission makes the copy about a minute later.
const copyFor = 24 * time.Hour

type delivery struct {
	handoff.Envelope
	registration
	name string
	args json.RawMessage
	queue.Reserved
}

// open returns false when it settled the delivery itself.
func (w *Worker) open(ctx context.Context, r queue.Reserved) (*delivery, bool) {
	d := &delivery{Reserved: r}
	if json.Unmarshal(r.Payload(), &d.Envelope) != nil || d.ID == "" {
		log.Print("live: dropped a job with an invalid payload")
		w.check(r.Delete(ctx))
		return nil, false
	}
	d.name = nameOf(d.Class)
	var found bool
	if d.registration, found = registry[d.name]; !found || d.Class != d.class {
		log.Printf("live: %s has no Go handler, PHP runs it", d.name)
		w.unlockUnique(ctx, d) // PHP takes the lock itself.
		if w.Queue.PushPHP(ctx, d.Envelope) == nil {
			w.check(r.Delete(ctx))
		}
		return nil, false
	}
	var err error
	if d.args, err = w.Queue.Open(d.Envelope); err != nil {
		w.fail(ctx, d, err)
		return nil, false
	}
	return d, true
}

// admit does what dispatch() does in PHP: it takes the unique lock, or drops the job.
func (w *Worker) admit(ctx context.Context, driver *redisqueue.Driver, r queue.Reserved) {
	d, ok := w.open(ctx, r)
	if !ok {
		return
	}
	if d.Unique != nil {
		id := ""
		var err error
		if d.Unique.ID != nil {
			err = caught(func() (err error) { id, err = d.Unique.ID(ctx, w.Deps, d.args); return err })
		}
		if errors.Is(err, ErrMissingModel) {
			w.missing(ctx, d)
			return
		}
		if err != nil {
			w.fail(ctx, d, err)
			return
		}
		key := "laravel_unique_job:" + d.Class + ":" + id
		got, err := w.lock(ctx, key, d.ID, d.Unique.For)
		if err != nil {
			log.Printf("live: cannot lock %s, trying again", d.name)
			w.check(r.Release(ctx, time.Second))
			return
		}
		if !got {
			log.Printf("live: dropped %s, another job holds the unique lock", d.name)
			w.check(r.Delete(ctx))
			return
		}
		d.Envelope.Lock = key
	}
	d.Copy = rand.Text()
	payload, err := json.Marshal(d.Envelope)
	if err != nil {
		w.fail(ctx, d, err)
		return
	}
	if err := driver.Push(ctx, w.Queue.ReadyName(), payload, max(d.Wait, time.Duration(d.Delay)*time.Second)); err != nil {
		log.Printf("live: cannot admit %s, trying again", d.name)
		return // The lease ends and another admission finds its own lock. See copyFor.
	}
	w.check(r.Delete(ctx))
}

func (w *Worker) process(ctx context.Context, _ *redisqueue.Driver, r queue.Reserved) {
	d, ok := w.open(ctx, r)
	if !ok {
		return
	}
	// The other copy owns the unique lock and the result, so this one only goes away.
	if first, err := w.lock(ctx, "go-job-copy:"+d.ID, d.Copy, copyFor); err == nil && !first {
		log.Printf("live: dropped a second copy of %s", d.name)
		w.check(r.Delete(ctx))
		return
	}
	if d.RetryUntil == 0 && r.Attempts() > d.Tries {
		w.fail(ctx, d, fmt.Errorf(`%s has been attempted too many times.`, d.Class))
		return
	}
	if w.expired(d) {
		w.fail(ctx, d, fmt.Errorf(`%s has been attempted too many times.`, d.Class))
		return
	}
	if w.HandBack {
		w.toPHP(ctx, d)
		return
	}
	limitsErr := w.limit(ctx, d)
	jobCtx, cancel := context.WithTimeoutCause(ctx, d.Timeout, fmt.Errorf("%s has timed out.", d.Class))
	defer cancel()
	jobCtx, lose := context.WithCancelCause(jobCtx)
	defer lose(nil)
	var heartbeat sync.WaitGroup
	done := make(chan struct{})
	heartbeat.Go(func() {
		for {
			select {
			case <-done:
				return
			case <-time.After(queue.Heartbeat):
				if owned, err := r.Renew(context.WithoutCancel(ctx)); err == nil && !owned {
					lose(errors.New("another worker took the job"))
					return
				}
			}
		}
	})
	err := limitsErr
	if err == nil {
		err = caught(func() error { return w.handle(jobCtx, d) })
	}
	if err != nil && jobCtx.Err() != nil {
		err = errors.Join(context.Cause(jobCtx), err)
	}
	close(done)
	heartbeat.Wait()

	ctx, cancel = settling(ctx)
	defer cancel()
	if owned, renewErr := r.Renew(ctx); renewErr != nil || !owned {
		log.Printf("live: %s no longer holds its lease; another worker settles it", d.name)
		return
	}
	var release releaseError
	switch {
	case err == nil:
		w.unlockUnique(ctx, d)
		w.check(r.Delete(ctx))
	case errors.Is(err, ErrRunInPHP):
		log.Printf("live: PHP runs %s%s", d.name, w.detail(err))
		w.toPHP(ctx, d)
	case errors.As(err, &release):
		log.Printf("live: %s runs again in %.0f seconds", d.name, time.Duration(release).Seconds())
		w.check(r.Release(ctx, time.Duration(release)))
	case errors.Is(err, ErrMissingModel):
		w.missing(ctx, d)
	case w.final(ctx, d, err):
		w.fail(ctx, d, err)
	default:
		var backoff time.Duration
		if n := len(d.Backoff); n > 0 {
			backoff = d.Backoff[min(r.Attempts(), n)-1]
		}
		log.Printf("live: %s failed attempt %d and runs again in %.0f seconds%s", d.name, r.Attempts(), backoff.Seconds(), w.detail(err))
		w.check(r.Release(ctx, backoff))
	}
}

// toPHP gives Horizon a job that is due. PHP takes the unique lock itself.
func (w *Worker) toPHP(ctx context.Context, d *delivery) {
	w.unlockUnique(ctx, d)
	d.Envelope.Delay = 0
	if w.Queue.PushPHP(ctx, d.Envelope) == nil {
		w.check(d.Delete(ctx))
	}
}

// limit applies Limits to this delivery. The registry keeps its own values.
func (w *Worker) limit(ctx context.Context, d *delivery) error {
	if d.Limits == nil {
		return nil
	}
	var timeout, lock time.Duration
	if err := caught(func() (err error) { timeout, lock, err = d.Limits(ctx, w.Deps, d.args); return err }); err != nil {
		return err
	}
	d.Timeout = timeout
	if d.Overlap != nil {
		overlap := *d.Overlap
		overlap.ExpireAfter = lock
		d.Overlap = &overlap
	}
	return nil
}

func (d *delivery) context(ctx context.Context) context.Context {
	return context.WithValue(context.WithValue(ctx, attemptKey{}, d.Attempts()), idKey{}, d.ID)
}

// caught turns a panic into an error. A panic that ends the process would come back with the job after each restart.
func caught(run func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	return run()
}

// handle applies the middleware of the job.
func (w *Worker) handle(ctx context.Context, d *delivery) error {
	if d.Overlap != nil {
		key, err := d.Overlap.Key(ctx, w.Deps, d.args)
		if err != nil {
			return err
		}
		if !d.Overlap.Shared {
			key = d.Class + ":" + key
		}
		key, owner := "laravel-queue-overlap:"+key, fmt.Sprintf("%s:%d", d.ID, d.Attempts())
		got, err := w.lock(ctx, key, owner, d.Overlap.ExpireAfter)
		if err != nil {
			return err
		}
		if !got && d.Overlap.Release {
			return Release(d.Overlap.ReleaseAfter)
		}
		if !got && d.Overlap.Dropped != nil {
			return d.Overlap.Dropped(ctx, w.Deps, d.args)
		}
		if !got {
			return nil
		}
		defer func() {
			ctx, cancel := settling(ctx)
			defer cancel()
			if unlock.Run(ctx, w.Queue.Redis, []string{w.CachePrefix + key}, owner).Err() != nil {
				log.Printf("live: cannot release the overlap lock of %s", d.name)
			}
		}()
	}
	if d.Unique != nil && d.Unique.UntilProcessing {
		w.unlockUnique(ctx, d)
	}
	return d.job(d.context(ctx), w.Deps, d.args)
}

// detail is empty in production, because an error can hold a secret.
func (w *Worker) detail(err error) string {
	if !w.Debug {
		return ""
	}
	return ": " + err.Error()
}

func (w *Worker) expired(d *delivery) bool {
	return d.RetryUntil > 0 && w.Now().After(time.Unix(d.CreatedAt, 0).Add(d.RetryUntil))
}

// final reports whether the job must not run again after err.
func (w *Worker) final(ctx context.Context, d *delivery, err error) bool {
	if errors.As(err, new(failError)) || w.expired(d) || d.RetryUntil == 0 && d.Attempts() >= d.Tries {
		return true
	}
	if d.MaxExceptions == 0 {
		return false
	}
	key := w.CachePrefix + "job-exceptions:" + d.ID
	n, countErr := w.Redis.Incr(ctx, key).Result()
	w.Redis.Expire(ctx, key, 24*time.Hour)
	return countErr != nil || n >= int64(d.MaxExceptions)
}

func (w *Worker) missing(ctx context.Context, d *delivery) {
	if !d.DeleteWhenMissingModels {
		w.fail(ctx, d, ErrMissingModel)
		return
	}
	w.unlockUnique(ctx, d)
	w.check(d.Delete(ctx))
}

// fail records the job in failed_jobs with the payload of the PHP handoff, so
// `php artisan queue:retry` runs it in PHP.
func (w *Worker) fail(ctx context.Context, d *delivery, cause error) {
	log.Printf("live: %s failed%s", d.name, w.detail(cause))
	id, payload, err := w.Queue.Payload(d.Envelope)
	if err == nil {
		_, err = w.DB.ExecContext(ctx, `INSERT INTO failed_jobs (uuid, connection, queue, payload, exception, failed_at) VALUES ($1, 'redis', 'high', $2, $3, $4)`,
			id, string(payload), cause.Error(), w.Now().UTC().Format(time.DateTime))
	}
	if err != nil {
		// Keep the lease. The job comes back when it ends and is recorded then.
		log.Printf("live: cannot record the failure of %s", d.name)
		return
	}
	if d.Failed != nil && d.args != nil {
		if err := caught(func() error { return d.Failed(d.context(ctx), w.Deps, d.args, cause) }); err != nil {
			log.Printf("live: the failed hook of %s returned an error", d.name)
		}
	}
	w.unlockUnique(ctx, d)
	w.check(d.Delete(ctx))
}

// unlockUnique removes the lock only while this job still owns it.
func (w *Worker) unlockUnique(ctx context.Context, d *delivery) {
	if d.Lock != "" && unlock.Run(ctx, w.Queue.Redis, []string{w.CachePrefix + d.Lock}, d.ID).Err() != nil {
		log.Printf("live: cannot release the unique lock of %s", d.name)
	}
}

// lock is RedisLock::acquire(). The same owner may take its own lock again.
func (w *Worker) lock(ctx context.Context, key, owner string, ttl time.Duration) (bool, error) {
	locks := w.Queue.Redis // The lock_connection of the redis store in config/cache.php.
	got, err := locks.SetNX(ctx, w.CachePrefix+key, owner, ttl).Result()
	if got || err != nil {
		return got, err
	}
	held, err := locks.Get(ctx, w.CachePrefix+key).Result()
	if errors.Is(err, redis.Nil) {
		return locks.SetNX(ctx, w.CachePrefix+key, owner, ttl).Result()
	}
	return held == owner, err
}

var unlock = redis.NewScript(`
if redis.call('get', KEYS[1]) == ARGV[1] then return redis.call('del', KEYS[1]) end
return 0
`)

func (w *Worker) check(owned bool, err error) {
	if err != nil {
		log.Print("live: cannot settle a job; its lease ends in a minute")
	} else if !owned {
		log.Print("live: another worker already took a settled job")
	}
}

// Handles reports whether a class has a Go handler.
func Handles(class string) bool {
	r, found := registry[nameOf(class)]
	return found && r.class == class
}
