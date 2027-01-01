package live

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"app/internal/config"
	"app/internal/contain"
	"app/internal/downtime"
	"app/internal/handoff"
	"app/internal/nophp"
	"app/internal/remote"
	"app/internal/runtimestore"
	"github.com/redis/go-redis/v9"
	"go.laravel.com/queue"
)

// Worker runs the jobs of the Go queues. Each job moves from the inbox to the
// ready queue once its unique lock is held, and then to one of the slots.
// Redis holds a lease per running job, so a crashed worker loses no job.
type Worker struct {
	*Deps
	Pools     []Pool
	Grace     time.Duration // How long running jobs may continue after shutdown starts.
	Debug     bool          // Log the errors of jobs. Only for tests.
	Scheduler bool          // This process also runs the schedule. Only for the report of the node.
	// Finish ends the worker without a time limit when it is closed: no new job starts, and all running jobs end. Nil never does.
	Finish <-chan struct{}

	// tick replaces each regular wait of the worker in the tests of this package. Zero keeps the real waits.
	tick time.Duration

	id, host         string
	startedAt        time.Time
	since            int64 // See sinceKey. Zero runs each job, however old it is.
	paused, stopping atomic.Bool
	mu               sync.Mutex
	jobs             map[string]NodeJob // The jobs that run now, by ID and attempt.
	slots            map[string]*slots  // By the name of the pool. Run sets it once.
}

var errShutdown = errors.New("the worker stopped before the job finished")

func (w *Worker) every(wait time.Duration) time.Duration {
	if w.tick > 0 {
		return w.tick
	}
	return wait
}

// Lifetimes returns two contexts for a program that stops in two steps. taking ends when the program must start nothing
// new: when ctx ends or finish is closed. running ends grace after ctx ended, so a closed finish alone sets no limit.
func Lifetimes(ctx context.Context, finish <-chan struct{}, grace time.Duration) (taking, running context.Context, release func()) {
	taking, stopTaking := context.WithCancel(ctx)
	running, stopRunning := context.WithCancelCause(context.WithoutCancel(ctx))
	forget := context.AfterFunc(ctx, func() {
		time.AfterFunc(grace, func() { stopRunning(errShutdown) })
	})
	go func() {
		select {
		case <-finish:
			stopTaking()
		case <-taking.Done():
		}
	}()
	return taking, running, func() {
		forget()
		stopTaking()
		stopRunning(nil)
	}
}

// Run works until ctx ends or Finish is closed, and then waits for the running jobs. After ctx ended they have Grace.
func (w *Worker) Run(ctx context.Context) {
	ctx, running, release := Lifetimes(ctx, w.Finish, w.Grace)
	defer release()
	defer context.AfterFunc(ctx, func() { w.stopping.Store(true) })()
	w.id, w.startedAt = rand.Text(), time.Now()
	w.host, _ = os.Hostname()
	if !w.join(ctx) {
		return
	}
	// A restart ends a pause, as in Horizon.
	if Continue(ctx, w.Queue, w.host) != nil {
		log.Print("live: cannot end the pause of this node")
	}
	w.slots = map[string]*slots{}
	for _, pool := range w.Pools {
		w.slots[pool.Name] = newSlots(pool.Slots)
	}
	w.report(ctx) // Reads the saved slots before the first job starts.
	// The jobs still store their results after running ended, so the reports do not depend on it.
	reporting, end := context.WithCancel(context.WithoutCancel(ctx))
	var report sync.WaitGroup
	report.Go(func() { w.announce(reporting) })
	defer report.Wait()
	defer end()
	block := time.Second
	if w.tick > 0 {
		block = 0 // Redis cannot block for less than a second.
	}
	driver := runtimestore.NewQueue(w.Queue.Redis, block)
	var group sync.WaitGroup
	group.Go(func() { w.serve(ctx, running, driver, []string{w.Queue.InboxName()}, newSlots(1), w.admit) })
	for _, pool := range w.Pools {
		names := make([]string, len(pool.Queues))
		for i, name := range pool.Queues {
			names[i] = w.Queue.ReadyName(name)
		}
		group.Go(func() { w.serve(ctx, running, driver, names, w.slots[pool.Name], w.process) })
	}
	group.Wait()
}

// Drain runs the jobs that are ready now, one at a time, and at most limit
// attempts when limit is positive. It leaves delayed jobs.
func (w *Worker) Drain(ctx context.Context, limit int) error {
	driver := runtimestore.NewQueue(w.Queue.Redis, 0)
	for attempts := 0; limit <= 0 || attempts < limit; {
		inbox, err := driver.Reserve(ctx, []string{w.Queue.InboxName()})
		if err != nil {
			return err
		}
		if inbox != nil {
			w.admit(ctx, driver, inbox)
			continue
		}
		job, err := driver.Reserve(ctx, w.Queue.Names()[1:])
		if job == nil || err != nil {
			return err
		}
		w.process(ctx, driver, job)
		attempts++
	}
	return nil
}

type step func(context.Context, queue.Driver, queue.Reserved)

// serve takes a job only when a slot is free, so a job never waits in this process. One connection to Redis waits for
// all slots.
func (w *Worker) serve(ctx, running context.Context, driver queue.Driver, names []string, free *slots, next step) {
	var jobs sync.WaitGroup
	defer jobs.Wait()
	for {
		if !free.take(ctx) {
			return
		}
		job := w.reserve(ctx, running, driver, names, free)
		if job == nil {
			return
		}
		jobs.Go(func() {
			defer free.release()
			next(running, driver, job)
		})
	}
}

// reserve waits for a job. It returns nil when ctx ended.
func (w *Worker) reserve(ctx, running context.Context, driver queue.Driver, names []string, free *slots) queue.Reserved {
	broken := false
	for ctx.Err() == nil {
		down, err := w.down(running)
		if err != nil {
			broken = true
		}
		if down || err != nil || w.paused.Load() || free.over() {
			pause(ctx, w.every(time.Second))
			continue
		}
		if broken {
			// The leases of running jobs can have ended during the break. Their workers renew them first.
			pause(ctx, afterBreak)
			broken = false
			continue
		}
		// A canceled call could leave a claimed job without a runner.
		// The driver waits one second at most, so shutdown stays fast.
		job, err := driver.Reserve(running, names)
		if err != nil {
			log.Print("live: cannot read the Go queue")
			broken = true
			pause(ctx, w.every(time.Second))
			continue
		}
		if job != nil {
			return job
		}
		if w.tick > 0 {
			pause(ctx, w.tick)
		}
	}
	return nil
}

func pause(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// down reports maintenance mode, in which Horizon also starts no job.
func (w *Worker) down(ctx context.Context) (bool, error) {
	n, err := w.Redis.Exists(ctx, w.CachePrefix+downtime.Key).Result()
	return n > 0, err
}

// settling lets a job record its result after its own context ended.
func settling(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
}

// After a break of Redis, every worker waits afterBreak before it takes a job. In this time each running job renews its
// lease: it tries again each second, for renewFor at most.
const renewFor = 3 * time.Second

// hookFor is the time limit of a Failed hook. A hook can run remote commands, so it gets more time than settling gives.
const hookFor = time.Minute

var errLost = errors.New("another worker took the job")

// renew keeps the lease of r until the returned function is called. It calls lost when another worker took the job.
func (w *Worker) renew(ctx context.Context, r queue.Reserved, lost context.CancelCauseFunc) (stop func()) {
	var heartbeat sync.WaitGroup
	done := make(chan struct{})
	heartbeat.Go(func() {
		wait := w.every(queue.Heartbeat)
		for {
			select {
			case <-done:
				return
			case <-time.After(wait):
				renewing, cancel := context.WithTimeout(context.WithoutCancel(ctx), renewFor)
				owned, err := r.Renew(renewing)
				cancel()
				if err == nil && !owned {
					lost(errLost)
					return
				}
				wait = w.every(queue.Heartbeat)
				if err != nil {
					wait = w.every(time.Second) // Be back before another worker takes the job, see afterBreak.
				}
			}
		}
	})
	return func() {
		close(done)
		heartbeat.Wait()
	}
}

var afterBreak = 10 * time.Second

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

// Attempts also counts the attempts of PHP for a job that waited in Horizon.
func (d *delivery) Attempts() int { return d.Before + d.Reserved.Attempts() }

// open returns false when it settled the delivery itself.
func (w *Worker) open(ctx context.Context, r queue.Reserved) (*delivery, bool) {
	d := &delivery{Reserved: r}
	if json.Unmarshal(r.Payload(), &d.Envelope) != nil || d.ID == "" {
		log.Print("live: dropped a job with an invalid payload")
		w.check(r.Delete(ctx))
		return nil, false
	}
	d.name = nameOf(d.Class)
	if r.Attempts() > 1 {
		var failed bool
		if err := w.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM failed_jobs WHERE uuid=$1)`, d.ID).Scan(&failed); err != nil {
			log.Printf("live: cannot read the earlier attempts of %s", d.name)
			return nil, false // The lease ends and the job comes back.
		}
		if failed {
			log.Printf("live: dropped %s, which already failed", d.name)
			w.unlockUnique(ctx, d)
			w.check(r.Delete(ctx))
			return nil, false
		}
	}
	var found bool
	if d.registration, found = registry[d.name]; !found || d.Class != d.class {
		if nophp.On() {
			w.fail(ctx, d, nophp.Refused(d.name, "it has no Go handler"))
			return nil, false
		}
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
func (w *Worker) admit(ctx context.Context, driver queue.Driver, r queue.Reserved) {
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
		if d.Unique.DelayedApart && d.Delay > 0 && !d.FromPHP {
			key += ":delayed"
		}
		if d.FromPHP {
			// The job holds this lock with the owner that PHP made up.
			err = w.Queue.Redis.SetArgs(ctx, w.CachePrefix+key, d.ID, redis.SetArgs{Mode: "XX", KeepTTL: true}).Err()
		}
		got := false
		if err == nil || errors.Is(err, redis.Nil) {
			got, err = w.lock(ctx, key, d.ID, d.Unique.For)
		}
		if err != nil {
			log.Printf("live: cannot lock %s, trying again", d.name)
			w.check(r.Release(ctx, time.Second))
			return
		}
		if !got {
			// A job that waits until processing sees the newest state, so nothing is lost and the log stays short.
			if !d.Unique.UntilProcessing {
				log.Printf("live: dropped %s, another job holds the unique lock", d.name)
			}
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
	delay := time.Duration(d.Delay) * time.Second
	if !d.FromPHP {
		delay = max(d.Wait, delay)
	}
	if err := driver.Push(ctx, w.Queue.ReadyName(w.queueOf(d)), payload, delay); err != nil {
		log.Printf("live: cannot admit %s, trying again", d.name)
		return // The lease ends and another admission finds its own lock. See copyFor.
	}
	w.check(r.Delete(ctx))
}

func (w *Worker) process(ctx context.Context, _ queue.Driver, r queue.Reserved) {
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
	if d.RetryUntil == 0 && d.Attempts() > d.Tries {
		w.fail(ctx, d, fmt.Errorf(`%s has been attempted too many times.`, d.Class))
		return
	}
	if w.expired(d) {
		w.fail(ctx, d, fmt.Errorf(`%s has been attempted too many times.`, d.Class))
		return
	}
	if w.leftover(d) {
		w.fail(ctx, d, fmt.Errorf("%s was left in the queue while no Go worker ran. Retry it if you still need it.", d.Class))
		return
	}
	defer w.track(d)()
	limitsErr := w.limit(ctx, d)
	jobCtx, cancel := context.WithTimeoutCause(ctx, d.Timeout, fmt.Errorf("%s %w", d.Class, ErrTimeout))
	defer cancel()
	jobCtx, lose := context.WithCancelCause(jobCtx)
	defer lose(nil)
	stop := w.renew(ctx, r, lose)
	err := limitsErr
	if err == nil {
		err = caught(func() error { return w.handle(jobCtx, d) })
	}
	if err != nil && jobCtx.Err() != nil {
		err = errors.Join(context.Cause(jobCtx), err)
	}
	stop()

	// fail and missing get ctx, because the Failed hook has its own time limit and the record after it has a new one.
	settle, cancel := settling(ctx)
	defer cancel()
	if owned, renewErr := r.Renew(settle); renewErr != nil || !owned {
		log.Printf("live: %s no longer holds its lease; another worker settles it", d.name)
		return
	}
	var release releaseError
	switch {
	case err == nil:
		w.unlockUnique(settle, d)
		w.check(r.Delete(settle))
	case errors.As(err, &release):
		log.Printf("live: %s runs again in %.0f seconds", d.name, time.Duration(release).Seconds())
		w.check(r.Release(settle, time.Duration(release)))
	case errors.Is(err, ErrMissingModel):
		w.missing(ctx, d)
	case w.final(settle, d, err):
		w.fail(ctx, d, err)
	default:
		var backoff time.Duration
		steps := d.Backoff
		if len(d.LocalBackoff) > 0 && config.Get().Local() {
			steps = d.LocalBackoff
		}
		if n := len(steps); n > 0 {
			backoff = steps[min(d.Attempts(), n)-1]
		}
		log.Printf("live: %s failed attempt %d and runs again in %.0f seconds%s", d.name, d.Attempts(), backoff.Seconds(), w.detail(err))
		w.check(r.Release(settle, backoff))
	}
}

// ErrTimeout is the cause of a job that ran longer than its timeout.
var ErrTimeout = errors.New("has timed out.")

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
	return remote.WithJob(context.WithValue(context.WithValue(ctx, attemptKey{}, d.Attempts()), idKey{}, d.ID), d.Class)
}

// caught turns a panic into an error. A panic that ends the process would come back with the job after each restart.
func caught(run func() error) error { return contain.Panic(run) }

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
	ctx, cancel := settling(ctx)
	defer cancel()
	w.unlockUnique(ctx, d)
	w.check(d.Delete(ctx))
}

// fail records the job in failed_jobs with the payload of the PHP handoff, so
// `php artisan queue:retry` runs it in PHP. The row has the ID of the job, so open
// recognizes a job that comes back because it could not be removed from Redis.
func (w *Worker) fail(ctx context.Context, d *delivery, cause error) {
	log.Printf("live: %s failed%s", d.name, w.detail(cause))
	// The hook comes first. A worker that stops before the row exists runs it again, and never loses it.
	if d.Failed != nil && d.args != nil && !w.hook(ctx, d, cause) {
		log.Printf("live: %s lost its lease in the failed hook; another worker settles it", d.name)
		return
	}
	ctx, cancel := settling(ctx)
	defer cancel()
	e := d.Envelope
	e.Queue = w.queueOf(d) // The list of failed jobs shows it, and a retry uses it.
	_, payload, err := w.Queue.Payload(e, recordTags(d.args)...)
	if err == nil {
		_, err = w.DB.ExecContext(ctx, `INSERT INTO failed_jobs (uuid, connection, queue, payload, exception, failed_at) VALUES ($1, 'redis', 'high', $2, $3, $4) ON CONFLICT (uuid) DO NOTHING`,
			d.ID, string(payload), cause.Error(), w.Now().UTC().Format(time.DateTime))
	}
	if err != nil {
		// Keep the lease. The job comes back when it ends and is recorded then.
		log.Printf("live: cannot record the failure of %s", d.name)
		return
	}
	w.unlockUnique(ctx, d)
	w.check(d.Delete(ctx))
}

// hook runs the Failed hook and keeps the lease in this time, also when the worker stops. It returns false when another
// worker took the job, which then runs the hook again.
func (w *Worker) hook(ctx context.Context, d *delivery, cause error) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), hookFor)
	defer cancel()
	ctx, lose := context.WithCancelCause(ctx)
	defer lose(nil)
	stop := w.renew(ctx, d.Reserved, lose)
	err := caught(func() error { return d.Failed(d.context(ctx), w.Deps, d.args, cause) })
	stop()
	if errors.Is(context.Cause(ctx), errLost) {
		return false
	}
	if err != nil {
		log.Printf("live: the failed hook of %s returned an error", d.name)
	}
	return true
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

var unlock = runtimestore.NewScript(`
if redis.call('get', KEYS[1]) == ARGV[1] then return redis.call('del', KEYS[1]) end
return 0
`, runtimestore.DeleteOwned)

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
