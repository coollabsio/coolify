// Package handoff starts background jobs after a Go request or job commits.
//
// A job goes to Laravel Horizon by default. Go pushes the string payload that
// Queue::push('App\Queue\GoHandoff@handle', $data) writes, and that PHP class
// dispatches the real job. PHP therefore applies the queue, tries, timeout,
// afterCommit and ShouldBeUnique rules of the job class itself.
//
// Jobs named in COOLIFY_GO_JOBS go to the Go worker (internal/live) instead.
package handoff

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"app/internal/config"
	"app/internal/cryptreader"
	"app/internal/nophp"
	"app/internal/phpvalue"
	"app/internal/runtimestore"
	"github.com/redis/go-redis/v9"
	"go.laravel.com/crypt"
	"go.laravel.com/queue"
)

const (
	handler = `App\Queue\GoHandoff`
	// Self-hosted and Cloud Horizon supervisors both work on this queue.
	handoffQueue = "high"
	// Horizon expires the record of a pending job after horizon.trim.pending minutes.
	pendingExpiry = 30 * time.Minute
)

// Args holds the arguments by PHP parameter name. Use Model for a model.
type Args map[string]any

// ModelRef names an Eloquent model that PHP loads again, like SerializesModels.
type ModelRef struct {
	Model string `json:"model"`
	ID    int64  `json:"id"`
}

// Model refers to App\Models\<class>. ID 0 is a valid record.
func Model(class string, id int64) ModelRef { return ModelRef{class, id} }

// Job is one dispatch of a PHP job class or action.
type Job struct {
	Class string        // Full PHP class, for example App\Jobs\RestartProxyJob.
	Args  Args          // Omit an argument to use the PHP default.
	Queue string        // Only when the PHP call has ->onQueue().
	Delay time.Duration // Only when the PHP call has ->delay(), in whole seconds.
	ID    string        // Only for a job that can be sent again. The Go worker runs one job with this ID in 24 hours.
}

// Envelope is the stored form of a job. Args are encrypted with APP_KEY,
// because most Coolify jobs implement ShouldBeEncrypted.
type Envelope struct {
	Class string `json:"class"`
	Args  string `json:"args"`
	Queue string `json:"queue,omitempty"`
	Delay int64  `json:"delay,omitempty"`

	// Only for the Go worker.
	ID        string `json:"id,omitempty"`
	CreatedAt int64  `json:"created_at,omitempty"`
	Lock      string `json:"lock,omitempty"` // The unique lock that the job holds.
	Copy      string `json:"copy,omitempty"` // Tells apart two admissions of one job.
	// Only for a job that waited in Horizon, see internal/horizon.
	FromPHP bool `json:"from_php,omitempty"` // PHP took its unique lock already, and its delay is what is left.
	Before  int  `json:"before,omitempty"`   // The attempts in PHP.
}

// Config locates the queues of one Coolify instance.
type Config struct {
	Redis         redis.UniversalClient // Laravel's default Redis connection, not the cache one.
	Prefix        string                // REDIS_PREFIX
	HorizonPrefix string                // HORIZON_PREFIX
	Key           *crypt.Encrypter
	GoJobs        []string // Short class names that the Go worker runs.
	Now           func() time.Time
}

// Queue pushes jobs. It is safe for concurrent use.
type Queue struct {
	Config
	goJobs map[string]bool
	goPush queue.Driver
}

func New(c Config) (*Queue, error) {
	if c.Redis == nil || c.Key == nil || c.Prefix == "" || c.HorizonPrefix == "" {
		return nil, errors.New("handoff requires Redis, APP_KEY, REDIS_PREFIX and HORIZON_PREFIX")
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	q := &Queue{Config: c, goJobs: map[string]bool{}, goPush: runtimestore.NewQueue(c.Redis, 0)}
	for _, name := range c.GoJobs {
		if name = strings.TrimSpace(name); name != "" {
			q.goJobs[name] = true
		}
	}
	return q, nil
}

// FromEnv uses COOLIFY_QUEUE_URL (the Laravel queue database), REDIS_PREFIX,
// HORIZON_PREFIX, APP_KEY and COOLIFY_GO_JOBS. Close q.Redis at shutdown.
func FromEnv() (*Queue, error) { return FromEnvWith(func(*redis.Options) {}) }

// FromEnvWith is FromEnv with other options for the Redis connection.
func FromEnvWith(change func(*redis.Options)) (*Queue, error) {
	settings := config.Get()
	client, err := runtimestore.Open(settings.QueueURL, change)
	if err != nil {
		return nil, fmt.Errorf("COOLIFY_QUEUE_URL, the Laravel queue database: %w", err)
	}
	key, err := cryptreader.New()
	if err != nil {
		return nil, err
	}
	return New(Config{
		Redis: client, Key: key,
		Prefix: settings.RedisPrefix, HorizonPrefix: settings.HorizonPrefix,
		GoJobs: settings.Worker.GoJobs,
	})
}

// Push starts a job. Call it only after the transaction of the caller commits.
func (q *Queue) Push(ctx context.Context, job Job) error {
	e, err := q.Seal(job)
	if err != nil {
		return err
	}
	return q.push(ctx, e, cmp.Or(job.ID, phpvalue.UUID()))
}

// PushSealed starts a job that has the form of Seal. It counts as a new job.
func (q *Queue) PushSealed(ctx context.Context, e Envelope) error {
	return q.push(ctx, e, phpvalue.UUID())
}

func (q *Queue) push(ctx context.Context, e Envelope, id string) error {
	if q.RunsInGo(e.Class) {
		e.ID, e.CreatedAt, e.Lock, e.Copy, e.FromPHP, e.Before = id, q.Now().Unix(), "", "", false, 0
		return q.PushInbox(ctx, e)
	}
	return q.PushPHP(ctx, e)
}

// PushInbox gives an envelope with an ID to the Go worker. A second one with the same ID does not run.
func (q *Queue) PushInbox(ctx context.Context, e Envelope) error {
	payload, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return q.goPush.Push(ctx, q.InboxName(), payload, 0)
}

// COOLIFY_GO_JOBS selects all classes of these namespaces with one name: Notifications or Events.
const (
	Notifications = `App\Notifications\`
	Events        = `App\Events\`
)

// VolumeTransfer copies the volumes of a resource. PHP queues a chain of jobs for it.
const VolumeTransfer = `App\Queue\GoVolumeTransfer`

// Group is that name for a class, or empty for a class that is selected by its own short name.
func Group(class string) string {
	switch {
	case strings.HasPrefix(class, Notifications):
		return "Notifications"
	case strings.HasPrefix(class, Events):
		return "Events"
	}
	return ""
}

// RunsInGo reports whether COOLIFY_GO_JOBS selects the class. "all" selects each class, also one that Go does not have:
// the worker gives it to PHP.
// Without PHP, each job runs in Go.
func (q *Queue) RunsInGo(class string) bool {
	if nophp.On() {
		return true
	}
	if group := Group(class); group != "" {
		return q.goJobs["all"] || q.goJobs[group]
	}
	job := class == VolumeTransfer || strings.HasPrefix(class, `App\Jobs\`) || strings.HasPrefix(class, `App\Actions\`)
	return job && (q.goJobs["all"] || q.goJobs[ShortName(class)])
}

// InboxName and ReadyName are queues that only the Go worker reads. Their keys
// are "queues:{go-queues:...}", so they never equal a prefixed Horizon key.
func (q *Queue) InboxName() string { return "go-queues:" + q.Prefix + "inbox" }

// ReadyName is the queue of the jobs that wait for a slot, for one of Queues.
func (q *Queue) ReadyName(queue string) string { return "go-queues:" + q.Prefix + "ready:" + queue }

// Queues are the queues of config/horizon.php, the most urgent one first.
var Queues = []string{"high", "deployments", "crons", "webhooks", "sentinel", "default", "maintenance"}

// Names returns all Go queues of this instance: the inbox, and the ready queues in the order of Queues.
func (q *Queue) Names() []string {
	names := []string{q.InboxName()}
	for _, name := range Queues {
		names = append(names, q.ReadyName(name))
	}
	return names
}

// ShortName removes the namespace of a class.
func ShortName(class string) string { return class[strings.LastIndexByte(class, '\\')+1:] }

// Seal validates a job and encrypts its arguments.
func (q *Queue) Seal(job Job) (Envelope, error) {
	if !strings.HasPrefix(job.Class, `App\`) || job.Delay < 0 || job.Delay%time.Second != 0 {
		return Envelope{}, fmt.Errorf("invalid job %q", job.Class)
	}
	if job.Args == nil {
		job.Args = Args{}
	}
	args, err := json.Marshal(job.Args)
	if err != nil {
		return Envelope{}, fmt.Errorf("cannot encode the arguments of %s", job.Class)
	}
	return Envelope{Class: job.Class, Args: q.Key.EncryptString(string(args)), Queue: job.Queue, Delay: int64(job.Delay / time.Second)}, nil
}

// Open returns the JSON arguments of an envelope.
func (q *Queue) Open(e Envelope) (json.RawMessage, error) {
	args, err := cryptreader.String(q.Key, e.Args)
	if err != nil || !json.Valid([]byte(args)) {
		return nil, fmt.Errorf("cannot read the arguments of %s", e.Class)
	}
	return json.RawMessage(args), nil
}

type payload struct {
	UUID          string   `json:"uuid"`
	DisplayName   string   `json:"displayName"`
	Job           string   `json:"job"`
	MaxTries      *int     `json:"maxTries"`
	MaxExceptions *int     `json:"maxExceptions"`
	FailOnTimeout bool     `json:"failOnTimeout"`
	Backoff       *int     `json:"backoff"`
	Timeout       *int     `json:"timeout"`
	Data          Envelope `json:"data"`
	CreatedAt     int64    `json:"createdAt"`
	ID            string   `json:"id"`
	Attempts      int      `json:"attempts"`
	Delay         *int     `json:"delay"`
	Type          string   `json:"type"`
	Tags          []string `json:"tags"`
	Silenced      bool     `json:"silenced"`
	PushedAt      string   `json:"pushedAt"`
}

// Payload returns the uuid and the exact payload that Horizon's RedisQueue
// writes for a string job. A failed_jobs row with it can use queue:retry. The
// tags name the records of the job.
func (q *Queue) Payload(e Envelope, tags ...string) (string, []byte, error) {
	now, id := q.Now(), phpvalue.UUID()
	e.ID, e.CreatedAt, e.Lock, e.Copy, e.FromPHP, e.Before = "", 0, "", "", false, 0
	data, err := json.Marshal(payload{
		UUID: id, DisplayName: handler, Job: handler + "@handle", Data: e, CreatedAt: now.Unix(),
		ID: id, Type: "job", Tags: append([]string{}, tags...), PushedAt: microtime(now),
	})
	return id, data, err
}

// The first two commands are LuaScripts::push(). The rest is Horizon's
// RedisJobRepository::pushed(), which the JobPending event would run in PHP.
var push = redis.NewScript(`
redis.call('zadd', KEYS[3], ARGV[3], ARGV[2])
redis.call('zadd', KEYS[4], ARGV[3], ARGV[2])
redis.call('hset', KEYS[5], 'id', ARGV[2], 'connection', 'redis', 'queue', ARGV[4], 'name', ARGV[5],
    'status', 'pending', 'payload', ARGV[1], 'created_at', ARGV[6], 'updated_at', ARGV[6])
redis.call('expireat', KEYS[5], ARGV[7])
redis.call('rpush', KEYS[1], ARGV[1])
redis.call('rpush', KEYS[2], 1)
`)

// PushPHP hands an envelope to Horizon, regardless of COOLIFY_GO_JOBS.
func (q *Queue) PushPHP(ctx context.Context, e Envelope) error {
	if nophp.On() {
		return nophp.Refused(ShortName(e.Class), "a job goes to Horizon")
	}
	id, data, err := q.Payload(e)
	if err != nil {
		return err
	}
	now := q.Now()
	list := q.Prefix + "queues:" + handoffQueue
	err = push.Run(ctx, q.Redis,
		[]string{list, list + ":notify", q.HorizonPrefix + "recent_jobs", q.HorizonPrefix + "pending_jobs", q.HorizonPrefix + id},
		data, id, "-"+microtime(now), handoffQueue, handler, microtime(now), now.Add(pendingExpiry).Unix()).Err()
	if err != nil && !errors.Is(err, redis.Nil) {
		return fmt.Errorf("cannot queue %s", e.Class)
	}
	return nil
}

func microtime(t time.Time) string {
	return strconv.FormatFloat(float64(t.UnixMicro())/1e6, 'f', -1, 64)
}
