package live

import (
	"context"
	"fmt"

	"app/internal/handoff"
	"github.com/redis/go-redis/v9"
	"go.laravel.com/queue/redisqueue"
)

// Workers is what the Settings > Workers page, GET /api/v1/workers and the MCP tool show.
type Workers struct {
	Nodes      []Node      `json:"nodes"`
	Queues     []QueueSize `json:"queues"`
	QueuedJobs []QueuedJob `json:"queued_jobs"`
}

// QueuedPerQueue limits the queued jobs, because the page reads them every second.
const QueuedPerQueue = 50

// QueuedJob is a job that no worker runs now. It has no arguments, because they can hold secrets. All times are Unix seconds.
type QueuedJob struct {
	ID          string `json:"id"`
	Class       string `json:"class"`
	Queue       string `json:"queue"`
	QueuedAt    *int64 `json:"queued_at"`    // Nil when the job cannot be read.
	AvailableAt *int64 `json:"available_at"` // When a delayed job can start. Nil when it waits for a worker.
}

// queuedJobs returns the next jobs of a queue in the order in which redisqueue takes them, with the counts of its `sizes`:
// expired leases, ready jobs, due jobs, and then the delayed ones. App\Services\GoWorkers has the same script.
var queuedJobs = redis.NewScript(`
local now, limit, jobs = ARGV[1], tonumber(ARGV[2]), {}
local function add(id, due)
    if #jobs >= limit then return end
    local ok, job = pcall(cjson.decode, redis.call('hget', KEYS[4], id) or '')
    if not ok or type(job) ~= 'table' then job = {} end
    jobs[#jobs + 1] = {
        type(job.id) == 'string' and job.id or id, type(job.class) == 'string' and job.class or 'Unknown',
        tonumber(job.created_at) or 0, due,
    }
end
for _, id in ipairs(redis.call('zrangebyscore', KEYS[3], '-inf', now, 'limit', 0, limit)) do add(id, 0) end
for _, id in ipairs(redis.call('lrange', KEYS[1], 0, limit - 1)) do add(id, 0) end
for _, id in ipairs(redis.call('zrangebyscore', KEYS[2], '-inf', now, 'limit', 0, limit)) do add(id, 0) end
local later = redis.call('zrangebyscore', KEYS[2], '(' .. now, '+inf', 'withscores', 'limit', 0, limit)
for i = 1, #later, 2 do add(later[i], math.ceil(tonumber(later[i + 1]) / 1000)) end
return jobs
`)

func queued(ctx context.Context, q *handoff.Queue, name, queue string) ([]QueuedJob, error) {
	key := "queues:{" + queue + "}"
	rows, err := queuedJobs.Run(ctx, q.Redis, []string{key, key + ":delayed", key + ":reserved", key + ":payloads"}, q.Now().UnixMilli(), QueuedPerQueue).Slice()
	if err != nil {
		return nil, err
	}
	positive := func(value any) *int64 {
		if n, _ := value.(int64); n > 0 {
			return &n
		}
		return nil
	}
	var jobs []QueuedJob
	for _, row := range rows {
		fields, _ := row.([]any)
		if len(fields) != 4 {
			return nil, fmt.Errorf("unexpected job in the queue %s", name)
		}
		id, _ := fields[0].(string)
		class, _ := fields[1].(string)
		jobs = append(jobs, QueuedJob{id, class, name, positive(fields[2]), positive(fields[3])})
	}
	return jobs, nil
}

// QueueSize counts the jobs of a Go queue. A due delayed job and a job of a worker that died are waiting.
type QueueSize struct {
	Name    string `json:"name"`
	Waiting int64  `json:"waiting"`
	Delayed int64  `json:"delayed"`
	Running int64  `json:"running"`
}

// Status reads the workers, and the sizes and next jobs of the inbox and the ready queues.
func Status(ctx context.Context, q *handoff.Queue) (Workers, error) {
	nodes, err := Nodes(ctx, q)
	if err != nil {
		return Workers{}, err
	}
	status, driver := Workers{Nodes: append([]Node{}, nodes...), QueuedJobs: []QueuedJob{}}, redisqueue.New(q.Redis, 0)
	names := append([]string{"inbox"}, handoff.Queues...)
	for i, queue := range q.Names() {
		sizes, err := driver.Sizes(ctx, queue)
		if err != nil {
			return Workers{}, err
		}
		status.Queues = append(status.Queues, QueueSize{names[i], sizes.Pending, sizes.Delayed, sizes.Reserved})
		jobs, err := queued(ctx, q, names[i], queue)
		if err != nil {
			return Workers{}, err
		}
		status.QueuedJobs = append(status.QueuedJobs, jobs...)
	}
	return status, nil
}
