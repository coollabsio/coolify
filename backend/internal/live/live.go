// Package live runs real jobs in Go. README.md explains how to add one.
package live

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/outbound"
	"app/internal/remote"
	"app/internal/sqltext"
	"github.com/redis/go-redis/v9"
	"go.laravel.com/crypt"
)

// Deps is shared by all jobs of a worker. Every field is safe for concurrent use.
type Deps struct {
	DB          *sqltext.DB   // Writer connection with a UTC session.
	Redis       *redis.Client // Laravel's cache connection.
	CachePrefix string        // REDIS_PREFIX + CACHE_PREFIX, for every key in Redis.
	Queue       *handoff.Queue
	Remote      *remote.Runner    // SSH and SCP to managed servers.
	HTTP        *outbound.Client  // Requests to providers and user URLs.
	Write       *apiwrite.Service // Eloquent-compatible writes: Write.InTx.
	Key         *crypt.Encrypter
	Now         func() time.Time
	Instance    Instance

	pools []*sqltext.DB // The connections behind DB.
}

// Instance holds the configuration that PHP reads with config() and isCloud().
type Instance struct {
	Version string
	Cloud   bool
	Root    string // Laravel's base_path().
}

// Job handles one run. args holds the constructor arguments by PHP parameter
// name; read a model argument into handoff.ModelRef. Stop when ctx ends.
type Job func(ctx context.Context, d *Deps, args json.RawMessage) error

// KeyFunc returns the part of a lock key that depends on the arguments.
type KeyFunc func(ctx context.Context, d *Deps, args json.RawMessage) (string, error)

// Options mirrors the queue properties of the PHP job class.
type Options struct {
	Tries         int             // $tries. 0 means 1, the default of Coolify's Horizon workers.
	Timeout       time.Duration   // $timeout. 0 means the Horizon default of 11 hours.
	Wait          time.Duration   // A delay() that the class sets itself.
	Backoff       []time.Duration // backoff(), one entry per attempt; the last one repeats.
	LocalBackoff  []time.Duration // Replaces Backoff on a development instance.
	RetryUntil    time.Duration   // retryUntil(), counted from the dispatch. It replaces Tries.
	MaxExceptions int             // $maxExceptions
	Unique        *Unique         // ShouldBeUnique
	Overlap       *Overlap        // WithoutOverlapping middleware
	// Limits replaces Timeout and Overlap.ExpireAfter for a job whose arguments set them.
	Limits func(ctx context.Context, d *Deps, args json.RawMessage) (timeout, lock time.Duration, err error)
	// DeleteWhenMissingModels applies to ErrMissingModel.
	DeleteWhenMissingModels bool
	// Failed is failed(). It runs after the last attempt, and again only when the worker stops or loses the lease of the
	// job before it recorded the failure. ctx ends after one minute, or when another worker took the job.
	Failed func(ctx context.Context, d *Deps, args json.RawMessage, cause error) error
}

// Unique uses the lock of Illuminate\Bus\UniqueLock, so a queued PHP job
// blocks the same Go job and the reverse.
type Unique struct {
	ID              KeyFunc       // uniqueId(). Nil means an empty ID.
	For             time.Duration // $uniqueFor. 0 means no expiry.
	UntilProcessing bool          // ShouldBeUniqueUntilProcessing
	// DelayedApart gives a job with a delay its own lock, so while it waits it does not drop a job that can run now.
	DelayedApart bool
}

// Overlap uses the lock of the WithoutOverlapping middleware.
type Overlap struct {
	Key          KeyFunc
	Shared       bool          // ->shared()
	ExpireAfter  time.Duration // ->expireAfter()
	Release      bool          // False means ->dontRelease(): the job is dropped.
	ReleaseAfter time.Duration // ->releaseAfter()
	// Dropped runs when another run holds the lock and the job is dropped.
	Dropped func(ctx context.Context, d *Deps, args json.RawMessage) error
}

// ErrMissingModel means that a model argument no longer exists. PHP deletes or
// fails such a job before handle() runs.
var ErrMissingModel = errors.New("a model of the job no longer exists")

// Missing is ErrMissingModel for a query without a row, and any other error as it is.
func Missing(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrMissingModel
	}
	return err
}

type (
	attemptKey struct{}
	idKey      struct{}
)

// Attempt is $this->attempts(): 1 for the first run. The Failed hook can call it too.
func Attempt(ctx context.Context) int {
	n, _ := ctx.Value(attemptKey{}).(int)
	return n
}

// ID is $this->job->uuid(). It is the same for all attempts and in the Failed hook.
func ID(ctx context.Context) string {
	id, _ := ctx.Value(idKey{}).(string)
	return id
}

type releaseError time.Duration

func (e releaseError) Error() string {
	return fmt.Sprintf("job released for %s", time.Duration(e))
}

// Release puts the job back on the queue, like $this->release($delay).
func Release(delay time.Duration) error { return releaseError(delay) }

type failError struct{ error }

func (e failError) Unwrap() error { return e.error }

// Fail ends the job without another attempt, like $this->fail($e).
func Fail(err error) error { return failError{err} }

type registration struct {
	job   Job
	class string
	Options
}

var registry = map[string]registration{}

// Register adds a job by the short name of its class in App\Jobs. Call it from init().
func Register(name string, job Job, options ...Options) {
	register(`App\Jobs\`+name, job, options...)
}

// RegisterAction adds a queued action by its class below App\Actions, for example
// `Database\StartDatabase`. args holds the parameters of asJob() or handle() by name.
func RegisterAction(name string, job Job, options ...Options) {
	register(`App\Actions\`+name, job, options...)
}

// RegisterNotification adds a queued notification by its class below App\Notifications,
// for example `Database\BackupFailed`. args also holds the notifiable.
func RegisterNotification(name string, job Job, options ...Options) {
	register(handoff.Notifications+name, job, options...)
}

// RegisterEvent adds a broadcast event by its class below App\Events.
func RegisterEvent(name string, job Job, options ...Options) {
	register(handoff.Events+name, job, options...)
}

// RegisterQueue adds a class below App\Queue, which PHP has only for Go.
func RegisterQueue(name string, job Job, options ...Options) {
	register(`App\Queue\`+name, job, options...)
}

func register(class string, job Job, options ...Options) {
	name := nameOf(class)
	if _, found := registry[name]; found || name == "" || job == nil || len(options) > 1 {
		panic("live: invalid or duplicate job " + class)
	}
	r := registration{job: job, class: class}
	if len(options) == 1 {
		r.Options = options[0]
	}
	if r.Tries == 0 {
		r.Tries = 1
	}
	if r.Timeout == 0 {
		r.Timeout = 11 * time.Hour
	}
	registry[name] = r
}

// nameOf is the short name of a job or action, and the full class of a notification or event, because two
// notifications can have the same short name.
func nameOf(class string) string {
	if handoff.Group(class) != "" {
		return class
	}
	return handoff.ShortName(class)
}

// Names returns the registered jobs and actions in order, without the notifications and events.
func Names() []string {
	names := slices.Sorted(maps.Keys(registry))
	return slices.DeleteFunc(names, func(name string) bool { return handoff.Group(name) != "" })
}
