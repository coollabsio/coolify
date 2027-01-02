package live

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"app/internal/handoff"
	"app/internal/runtimestore"
	"github.com/redis/go-redis/v9"
)

// Workers is what the Settings > Workers page, GET /api/v1/workers and the MCP tool show.
type Workers struct {
	Nodes       []Node           `json:"nodes"`
	Queues      []QueueSize      `json:"queues"`
	QueuedJobs  []QueuedJob      `json:"queued_jobs"`
	DelayedJobs []DelayedJob     `json:"delayed_jobs"` // The one that starts first is the first one.
	Schedule    []ScheduledEvent `json:"schedule"`
}

// jobsPerQueue limits the queued and the delayed jobs, because the page reads them every second.
const jobsPerQueue = 50

// QueuedJob is a job that waits for a worker. It has no arguments, because they can hold secrets. All times are Unix seconds.
type QueuedJob struct {
	ID       string `json:"id"`
	Class    string `json:"class"`
	Queue    string `json:"queue"`
	QueuedAt *int64 `json:"queued_at"` // Nil when the job cannot be read.
}

// DelayedJob is a job that no worker can start before a time.
type DelayedJob struct {
	QueuedJob
	AvailableAt int64 `json:"available_at"`
}

// ScheduledEvent is an event that the Go scheduler starts again and again.
type ScheduledEvent struct {
	Name      string `json:"name"` // The class of a job, or a command with its options.
	Cron      string `json:"cron"`
	Timezone  string `json:"timezone"`
	NextRunAt *int64 `json:"next_run_at"` // Nil when the expression has no next run.
}

func scheduleKey(q *handoff.Queue) string { return q.Prefix + "go-scheduler:schedule" }

// PublishSchedule makes the events visible for the time ttl. Each scheduler publishes the same list, and PHP reads it too.
func PublishSchedule(ctx context.Context, q *handoff.Queue, events []ScheduledEvent, ttl time.Duration) error {
	value, err := json.Marshal(events)
	if err != nil {
		return err
	}
	return q.Redis.Set(ctx, scheduleKey(q), value, ttl).Err()
}

// ForgetSchedule removes the events of a scheduler that stops.
func ForgetSchedule(ctx context.Context, q *handoff.Queue) error {
	return q.Redis.Del(ctx, scheduleKey(q)).Err()
}

func schedule(ctx context.Context, q *handoff.Queue) ([]ScheduledEvent, error) {
	value, err := q.Redis.Get(ctx, scheduleKey(q)).Bytes()
	if errors.Is(err, redis.Nil) {
		return []ScheduledEvent{}, nil
	}
	if err != nil {
		return nil, err
	}
	events := []ScheduledEvent{}
	err = json.Unmarshal(value, &events)
	return events, err
}

// nextJobs returns two lists. The waiting jobs of a queue are in the order in which redisqueue takes them, with the counts
// of its `sizes`: expired leases, ready jobs, and due jobs. The delayed jobs start later.
var nextJobs = redis.NewScript(`
local now, limit, waiting, delayed = ARGV[1], tonumber(ARGV[2]), {}, {}
local function add(jobs, id, due)
    if #jobs >= limit then return end
    local ok, job = pcall(cjson.decode, redis.call('hget', KEYS[4], id) or '')
    if not ok or type(job) ~= 'table' then job = {} end
    jobs[#jobs + 1] = {
        type(job.id) == 'string' and job.id or id, type(job.class) == 'string' and job.class or 'Unknown',
        tonumber(job.created_at) or 0, due,
    }
end
for _, id in ipairs(redis.call('zrangebyscore', KEYS[3], '-inf', now, 'limit', 0, limit)) do add(waiting, id, 0) end
for _, id in ipairs(redis.call('lrange', KEYS[1], 0, limit - 1)) do add(waiting, id, 0) end
for _, id in ipairs(redis.call('zrangebyscore', KEYS[2], '-inf', now, 'limit', 0, limit)) do add(waiting, id, 0) end
local later = redis.call('zrangebyscore', KEYS[2], '(' .. now, '+inf', 'withscores', 'limit', 0, limit)
for i = 1, #later, 2 do add(delayed, later[i], math.ceil(tonumber(later[i + 1]) / 1000)) end
return {waiting, delayed}
`)

func next(ctx context.Context, q *handoff.Queue, name, queue string) (waiting []QueuedJob, delayed []DelayedJob, err error) {
	if file := runtimestore.Of(q.Redis); file != nil {
		return nextInFile(ctx, file, name, queue)
	}
	key := "queues:{" + queue + "}"
	lists, err := nextJobs.Run(ctx, q.Redis, []string{key, key + ":delayed", key + ":reserved", key + ":payloads"}, q.Now().UnixMilli(), jobsPerQueue).Slice()
	if err != nil {
		return nil, nil, err
	}
	for _, list := range lists {
		rows, _ := list.([]any)
		for _, row := range rows {
			fields, _ := row.([]any)
			if len(fields) != 4 {
				return nil, nil, fmt.Errorf("unexpected job in the queue %s", name)
			}
			id, _ := fields[0].(string)
			class, _ := fields[1].(string)
			job := QueuedJob{ID: id, Class: class, Queue: name}
			if at, _ := fields[2].(int64); at > 0 {
				job.QueuedAt = &at
			}
			if due, _ := fields[3].(int64); due > 0 {
				delayed = append(delayed, DelayedJob{job, due})
			} else {
				waiting = append(waiting, job)
			}
		}
	}
	return waiting, delayed, nil
}

func nextInFile(ctx context.Context, file *runtimestore.Store, name, queue string) (waiting []QueuedJob, delayed []DelayedJob, err error) {
	jobs, err := file.Next(ctx, queue, jobsPerQueue)
	for _, job := range jobs {
		var e handoff.Envelope
		_ = json.Unmarshal([]byte(job.Payload), &e)
		shown := QueuedJob{ID: e.ID, Class: cmp.Or(e.Class, "Unknown"), Queue: name}
		if e.CreatedAt > 0 {
			shown.QueuedAt = &e.CreatedAt
		}
		if job.DueAt.IsZero() {
			waiting = append(waiting, shown)
		} else {
			delayed = append(delayed, DelayedJob{shown, job.DueAt.Add(time.Second - 1).Unix()}) // Rounded up.
		}
	}
	return waiting, delayed, err
}

// QueueSize counts the jobs of a Go queue. A due delayed job and a job of a worker that died are waiting.
type QueueSize struct {
	Name    string `json:"name"`
	Waiting int64  `json:"waiting"`
	Delayed int64  `json:"delayed"`
	Running int64  `json:"running"`
}

// Status reads the workers, the sizes and next jobs of the inbox and the ready queues, and the schedule.
func Status(ctx context.Context, q *handoff.Queue) (Workers, error) {
	nodes, err := Nodes(ctx, q)
	if err != nil {
		return Workers{}, err
	}
	events, err := schedule(ctx, q)
	if err != nil {
		return Workers{}, err
	}
	status := Workers{Nodes: append([]Node{}, nodes...), QueuedJobs: []QueuedJob{}, DelayedJobs: []DelayedJob{}, Schedule: events}
	driver := runtimestore.NewQueue(q.Redis, 0)
	names := append([]string{"inbox"}, handoff.Queues...)
	for i, queue := range q.Names() {
		sizes, err := driver.Sizes(ctx, queue)
		if err != nil {
			return Workers{}, err
		}
		status.Queues = append(status.Queues, QueueSize{names[i], sizes.Pending, sizes.Delayed, sizes.Reserved})
		waiting, delayed, err := next(ctx, q, names[i], queue)
		if err != nil {
			return Workers{}, err
		}
		status.QueuedJobs = append(status.QueuedJobs, waiting...)
		status.DelayedJobs = append(status.DelayedJobs, delayed...)
	}
	slices.SortStableFunc(status.DelayedJobs, func(a, b DelayedJob) int { return cmp.Compare(a.AvailableAt, b.AvailableAt) })
	return status, nil
}
