package live

import (
	"context"

	"app/internal/handoff"
	"go.laravel.com/queue/redisqueue"
)

// Workers is what the Settings > Workers page, GET /api/v1/workers and the MCP tool show.
type Workers struct {
	Nodes  []Node      `json:"nodes"`
	Queues []QueueSize `json:"queues"`
}

// QueueSize counts the jobs of a Go queue. A due delayed job and a job of a worker that died are waiting.
type QueueSize struct {
	Name    string `json:"name"`
	Waiting int64  `json:"waiting"`
	Delayed int64  `json:"delayed"`
	Running int64  `json:"running"`
}

// Status reads the workers and the sizes of the inbox and the ready queues.
func Status(ctx context.Context, q *handoff.Queue) (Workers, error) {
	nodes, err := Nodes(ctx, q)
	if err != nil {
		return Workers{}, err
	}
	status, driver := Workers{Nodes: append([]Node{}, nodes...)}, redisqueue.New(q.Redis, 0)
	names := append([]string{"inbox"}, handoff.Queues...)
	for i, queue := range q.Names() {
		sizes, err := driver.Sizes(ctx, queue)
		if err != nil {
			return Workers{}, err
		}
		status.Queues = append(status.Queues, QueueSize{names[i], sizes.Pending, sizes.Delayed, sizes.Reserved})
	}
	return status, nil
}
