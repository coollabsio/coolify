package horizon

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"log"
	"strconv"
	"time"

	"app/internal/handoff"
	"app/internal/live"
	"app/internal/runtimestore"
	"github.com/redis/go-redis/v9"
)

// importEvery is how often Follow looks for jobs. On Coolify Cloud, another node can still run PHP.
const importEvery = 15 * time.Second

// Follow imports the jobs of Horizon until ctx ends.
func Follow(ctx context.Context, d *live.Deps) {
	for ctx.Err() == nil {
		if n, err := Import(ctx, d); err != nil && ctx.Err() == nil {
			log.Print("worker: cannot read the old PHP queues, trying again")
		} else if n > 0 {
			log.Printf("worker: jobs moved from the old PHP queues: %d", n)
		}
		select {
		case <-ctx.Done():
		case <-time.After(importEvery):
		}
	}
}

// Import moves the waiting, delayed and reserved jobs of Horizon to the Go worker, and returns their number. A job that Go
// cannot read goes to failed_jobs with its payload and the reason. A job leaves Horizon only after it is stored in its
// new place, so a crash loses none, and the worker recognizes the copy by the ID. A Horizon that still runs, for example on
// another node, keeps its jobs until it stops.
func Import(ctx context.Context, d *live.Deps) (int, error) {
	total := 0
	if runtimestore.Of(d.Queue.Redis) != nil {
		return 0, nil // PHP never ran here.
	}
	busy, err := isRunning(ctx, d)
	if err != nil || busy {
		return 0, err
	}
	for _, name := range handoff.Queues {
		list := d.Queue.Prefix + "queues:" + name
		for {
			payloads, err := d.Queue.Redis.LRange(ctx, list, 0, 99).Result()
			if err != nil {
				return total, err
			}
			for _, payload := range payloads {
				if err := move(ctx, d, name, payload, 0); err != nil {
					return total, err
				}
				if err := d.Queue.Redis.LRem(ctx, list, 1, payload).Err(); err != nil {
					return total, err
				}
				total++
			}
			if len(payloads) == 0 {
				break
			}
		}
		// The worker of a reserved job is gone. Horizon would find that out after a day.
		sets := []string{list + ":delayed", list + ":reserved"}
		for _, set := range sets {
			jobs, err := d.Queue.Redis.ZRangeWithScores(ctx, set, 0, -1).Result()
			if err != nil {
				return total, err
			}
			for _, job := range jobs {
				payload, _ := job.Member.(string)
				var delay time.Duration
				if set == sets[0] {
					delay = max(0, time.Unix(int64(job.Score), 0).Sub(d.Now()))
				}
				if err := move(ctx, d, name, payload, delay); err != nil {
					return total, err
				}
				if err := d.Queue.Redis.ZRem(ctx, set, payload).Err(); err != nil {
					return total, err
				}
				total++
			}
		}
		if err := d.Queue.Redis.Del(ctx, list+":notify").Err(); err != nil {
			return total, err
		}
	}
	return total, nil
}

// isRunning reports whether a Horizon on any node still works on the queues. It reports itself each second, and Horizon
// counts it as gone after 14.
func isRunning(ctx context.Context, d *live.Deps) (bool, error) {
	n, err := d.Queue.Redis.ZCount(ctx, d.Queue.HorizonPrefix+"masters", strconv.FormatInt(time.Now().Unix()-14, 10), "+inf").Result()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	return n > 0, err
}

func move(ctx context.Context, d *live.Deps, queue, payload string, delay time.Duration) error {
	e, reason := Read(ctx, d.DB, d.Queue, []byte(payload))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.As(reason, new(unavailable)) {
		return reason
	}
	if reason != nil {
		log.Printf("worker: cannot run a job from the old PHP queue %s: %v", queue, reason)
		_, err := d.DB.ExecContext(ctx, `INSERT INTO failed_jobs (uuid, connection, queue, payload, exception, failed_at) VALUES ($1, 'redis', $2, $3, $4, $5) ON CONFLICT DO NOTHING`,
			cmp.Or(e.ID, rand.Text()), queue, payload, "Go cannot run this job of PHP: "+reason.Error(), d.Now().UTC().Format(time.DateTime))
		return err
	}
	if e.FromPHP {
		e.Queue = queue
	}
	if delay > 0 {
		e.Delay = int64((delay + time.Second - 1) / time.Second)
	} else if e.FromPHP {
		e.Delay = 0
	}
	return d.Queue.PushInbox(ctx, e)
}
