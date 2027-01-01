package live

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strconv"
	"time"

	"app/internal/handoff"
	"app/internal/runtimestore"
)

// Each worker process describes itself in Redis, so that all nodes, PHP and the admin page can see it. The keys are on
// the queue connection, below REDIS_PREFIX:
//
//	go-workers:nodes         sorted set of process IDs, with the time of the last report as the score
//	go-workers:node:<id>     Node as JSON, which expires when the process stops without a goodbye. Only this key tells
//	                         whether the node is alive, because the clocks of the nodes can differ
//	go-workers:paused:<host> exists while the workers of this host must not start a job
//	go-workers:slots         hash with the saved slots by pool name, on Cloud with ":<host>", see slotsKey
//	go-workers:since         when the Go workers started after a time without any, see sinceKey
const (
	reportEvery   = time.Second // The Workers page shows a job as soon as its node reports it.
	reportTimeout = 5 * time.Second
	reportFor     = 45 * time.Second
	pausedFor     = 7 * 24 * time.Hour
	sinceFor      = time.Hour
)

// States of a node.
const (
	StateRunning  = "running"
	StatePaused   = "paused"   // It finishes its jobs and starts no other.
	StateStopping = "stopping" // As paused, and the process ends after its jobs.
)

// Node is one worker process. It has no arguments of jobs, because they can hold secrets. All times are Unix seconds.
type Node struct {
	ID        string     `json:"id"`   // Random for each process.
	Host      string     `json:"host"` // os.Hostname(), as in horizon_job_worker.
	Version   string     `json:"version"`
	State     string     `json:"state"`
	Scheduler bool       `json:"scheduler"`
	StartedAt int64      `json:"started_at"`
	SeenAt    int64      `json:"seen_at"`
	Pools     []NodePool `json:"pools"`
	Jobs      []NodeJob  `json:"jobs"`
}

type NodePool struct {
	Name         string   `json:"name"`
	Queues       []string `json:"queues"`
	Slots        int      `json:"slots"`
	DefaultSlots int      `json:"default_slots"` // From the environment, for a pool without saved slots.
	Busy         int      `json:"busy"`
}

type NodeJob struct {
	ID        string `json:"id"`
	Class     string `json:"class"`
	Queue     string `json:"queue"`
	Attempt   int    `json:"attempt"`
	StartedAt int64  `json:"started_at"`
}

func nodesKey(q *handoff.Queue) string              { return q.Prefix + "go-workers:nodes" }
func nodeKey(q *handoff.Queue, id string) string    { return q.Prefix + "go-workers:node:" + id }
func pauseKey(q *handoff.Queue, host string) string { return q.Prefix + "go-workers:paused:" + host }

// sinceKey holds the time at which the first Go worker started. It expires when no Go worker reported for an hour, for
// example because the installation went back to the PHP image. PHP does not read the Go queues, so a job from before that
// time can be weeks old, and must not stop a database now.
func sinceKey(q *handoff.Queue) string { return q.Prefix + "go-workers:since" }

// join reads or sets that time for all nodes. It returns false when ctx ended first.
func (w *Worker) join(ctx context.Context) bool {
	for ctx.Err() == nil {
		err := w.Queue.Redis.SetNX(ctx, sinceKey(w.Queue), w.Now().Unix(), sinceFor).Err()
		if err == nil {
			w.since, err = w.Queue.Redis.Get(ctx, sinceKey(w.Queue)).Int64()
		}
		if err == nil {
			return true
		}
		if ctx.Err() == nil {
			log.Print("live: cannot read the Go queue")
		}
		pause(ctx, w.every(time.Second))
	}
	return false
}

// leftover reports whether the job was due more than an hour before the Go workers started. A job that Go took from
// Horizon did not wait in the Go queues. The stored time is in the future after a correction of the clock of the host.
func (w *Worker) leftover(d *delivery) bool {
	since := min(w.since, w.Now().Unix())
	return since > 0 && !d.FromPHP && d.CreatedAt+d.Delay < since-int64(sinceFor.Seconds())
}

// Nodes returns the workers that reported in the last 45 seconds, by host and start.
func Nodes(ctx context.Context, q *handoff.Queue) ([]Node, error) {
	ids, err := q.Redis.ZRange(ctx, nodesKey(q), 0, -1).Result()
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = nodeKey(q, id)
	}
	values, err := q.Redis.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, err
	}
	var nodes []Node
	for _, value := range values {
		var node Node
		if raw, ok := value.(string); ok && json.Unmarshal([]byte(raw), &node) == nil {
			nodes = append(nodes, node)
		}
	}
	slices.SortFunc(nodes, func(a, b Node) int {
		return cmp.Or(cmp.Compare(a.Host, b.Host), cmp.Compare(a.StartedAt, b.StartedAt), cmp.Compare(a.ID, b.ID))
	})
	return nodes, nil
}

// Pause makes the workers of a host finish their jobs and start no other, until Continue or a restart.
func Pause(ctx context.Context, q *handoff.Queue, host string) error {
	return q.Redis.Set(ctx, pauseKey(q, host), strconv.FormatInt(time.Now().Unix(), 10), pausedFor).Err()
}

func Continue(ctx context.Context, q *handoff.Queue, host string) error {
	return q.Redis.Del(ctx, pauseKey(q, host)).Err()
}

// ErrNoNode tells that no worker of the host reported.
var ErrNoNode = errors.New("no worker runs on this host")

// SetPaused is Pause or Continue for a host that an administrator names. Any node can do it for each other node.
func SetPaused(ctx context.Context, q *handoff.Queue, host string, paused bool) error {
	nodes, err := Nodes(ctx, q)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(nodes, func(n Node) bool { return n.Host == host }) {
		return ErrNoNode
	}
	if paused {
		return Pause(ctx, q, host)
	}
	return Continue(ctx, q, host)
}

// node describes this process now.
func (w *Worker) node() Node {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := Node{
		ID: w.id, Host: w.host, Version: w.Instance.Version, State: StateRunning, Scheduler: w.Scheduler,
		StartedAt: w.startedAt.Unix(), SeenAt: w.Now().Unix(), Pools: []NodePool{}, Jobs: []NodeJob{},
	}
	switch {
	case w.stopping.Load():
		n.State = StateStopping
	case w.paused.Load():
		n.State = StatePaused
	}
	for _, job := range w.jobs {
		n.Jobs = append(n.Jobs, job)
	}
	slices.SortFunc(n.Jobs, func(a, b NodeJob) int {
		return cmp.Or(cmp.Compare(a.StartedAt, b.StartedAt), cmp.Compare(a.ID, b.ID))
	})
	for _, pool := range w.Pools {
		busy := 0
		for _, job := range n.Jobs {
			if slices.Contains(pool.Queues, job.Queue) {
				busy++
			}
		}
		size := pool.Slots
		if s := w.slots[pool.Name]; s != nil {
			size = s.size()
		}
		n.Pools = append(n.Pools, NodePool{pool.Name, pool.Queues, size, pool.Slots, busy})
	}
	return n
}

// Redis decides by its own clock which nodes are gone.
var reportNode = runtimestore.NewScript(`
redis.call('set', KEYS[1], ARGV[1], 'ex', ARGV[2])
redis.call('zadd', KEYS[2], ARGV[3], ARGV[4])
for _, id in ipairs(redis.call('zrange', KEYS[2], 0, -1)) do
    if redis.call('exists', ARGV[5] .. id) == 0 then redis.call('zrem', KEYS[2], id) end
end
redis.call('expire', KEYS[4], ARGV[6])
return {redis.call('exists', KEYS[3]), redis.call('hgetall', KEYS[5])}
`, func(tx *runtimestore.Tx, keys, args []string) any {
	tx.Set(keys[0], args[0], runtimestore.Seconds(args[1]))
	tx.Put(keys[1], args[3], args[2])
	for _, id := range tx.Members(keys[1]) {
		if tx.Exists(args[4]+id) == 0 {
			tx.Remove(keys[1], id)
		}
	}
	tx.Expire(keys[3], runtimestore.Seconds(args[5]))
	slots := []any{}
	for _, pool := range tx.Members(keys[4]) {
		slots = append(slots, pool, tx.Field(keys[4], pool))
	}
	return []any{tx.Exists(keys[2]), slots}
})

// report writes the node, and reads whether it is paused and its saved slots. Without Redis the node keeps its state, its
// slots and its jobs.
func (w *Worker) report(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, reportTimeout)
	defer cancel()
	n := w.node()
	value, err := json.Marshal(n)
	if err != nil {
		return
	}
	reply, err := reportNode.Run(ctx, w.Queue.Redis, []string{nodeKey(w.Queue, w.id), nodesKey(w.Queue), pauseKey(w.Queue, w.host), sinceKey(w.Queue), slotsKey(w.Queue, w.Instance.Cloud, w.host)},
		value, int(reportFor.Seconds()), n.SeenAt, w.id, nodeKey(w.Queue, ""), int(sinceFor.Seconds())).Slice()
	if err != nil || len(reply) != 2 {
		log.Print("live: cannot report this node")
		return
	}
	w.paused.Store(reply[0] == int64(1))
	saved := map[string]string{}
	pairs, _ := reply[1].([]any)
	for pair := range slices.Chunk(pairs, 2) {
		name, _ := pair[0].(string)
		saved[name], _ = pair[1].(string)
	}
	for _, pool := range w.Pools {
		if s := w.slots[pool.Name]; s != nil && s.resize(slotsOf(pool, saved)) {
			log.Printf("Go worker uses %d slots in the pool %s", s.size(), pool.Name)
		}
	}
}

// announce reports until ctx ends, and then removes the node.
func (w *Worker) announce(ctx context.Context) {
	for ctx.Err() == nil {
		w.report(ctx)
		pause(ctx, w.every(reportEvery))
	}
	ctx, cancel := settling(ctx)
	defer cancel()
	w.Queue.Redis.Del(ctx, nodeKey(w.Queue, w.id))
	w.Queue.Redis.ZRem(ctx, nodesKey(w.Queue), w.id)
}

// track lists the job in the report while it runs. After a break of the network, a second attempt can start in this
// process before the first one ends, so each attempt has its own entry.
func (w *Worker) track(d *delivery) (done func()) {
	key := d.ID + ":" + strconv.Itoa(d.Attempts())
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.jobs == nil {
		w.jobs = map[string]NodeJob{}
	}
	w.jobs[key] = NodeJob{ID: d.ID, Class: d.Class, Queue: w.queueOf(d), Attempt: d.Attempts(), StartedAt: time.Now().Unix()}
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		delete(w.jobs, key)
	}
}
