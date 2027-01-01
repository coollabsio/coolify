package cleanup

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/live"
	"app/internal/phpvalue"
	"app/models"
	"github.com/redis/go-redis/v9"
)

var (
	horizonData  = []string{"recent_jobs", "failed_jobs", "completed_jobs", "job_classes", "queues", "processes", "supervisors", "metrics", "workload"}
	timestamp    = regexp.MustCompile(`\d{10}`)
	queueKey     = regexp.MustCompile(`queues?[:\-]`)
	numberSuffix = regexp.MustCompile(`[:\-]\d+$`)
	stateSuffix  = regexp.MustCompile(`[:\-](pending|reserved|delayed|processing)$`)
	overlapKey   = regexp.MustCompile(`(?i)overlap`)
)

// Redis is cleanup:redis --clear-locks with phpredis. The command compares the type of a key with the wrong numbers of
// phpredis: it takes a string for a list and a list for a set. So it never removes duplicates from a queue, and it
// deletes a redundant string or list also when that is not empty. Go does the same.
func Redis(ctx context.Context, d *live.Deps) error {
	_, err := RedisWith(ctx, d, RedisOptions{ClearLocks: true})
	return err
}

// RedisOptions are the options of cleanup:redis. A dry run only counts. Restart tells that no worker runs, so each lock
// belongs to a job that a crash ended. Its schedule would skip all runs until the lock expires.
type RedisOptions struct{ DryRun, SkipOverlapping, ClearLocks, Restart bool }

// RedisWith returns the number of deleted keys and of jobs that it marks as failed.
func RedisWith(ctx context.Context, d *live.Deps, o RedisOptions) (deleted int, err error) {
	store := &horizon{Client: d.Queue.Redis, prefix: d.Queue.HorizonPrefix, dryRun: o.DryRun}
	keys, err := store.keys(ctx)
	if err != nil {
		return 0, err
	}
	for _, key := range keys {
		if err := store.deleteOld(ctx, key, d.Now()); err != nil {
			return store.deleted, err
		}
	}
	if !o.SkipOverlapping {
		if err := store.deleteRedundantQueues(ctx); err != nil {
			return store.deleted, err
		}
	}
	if o.ClearLocks {
		locks := &horizon{Client: d.Queue.Redis, dryRun: o.DryRun}
		err = locks.deleteStale(ctx, d.Queue.Prefix, o.Restart)
		store.deleted += locks.deleted
	}
	if err == nil && (o.ClearLocks || o.Restart) {
		err = store.failStuckJobs(ctx, d.Now(), o.Restart)
	}
	if err == nil && o.Restart && !o.DryRun {
		err = releaseClusterLocks(ctx, d)
	}
	return store.deleted, err
}

// releaseClusterLocks ends the locks of the network runs and Sentinel upgrades of each cluster. A restart ends every
// process, but these locks live up to six hours, and until then no network revision applies and no upgrade starts.
func releaseClusterLocks(ctx context.Context, d *live.Deps) error {
	clusters, err := models.Pluck[models.NodeCluster, int64](d.Write.Context(ctx), "id", "id", "true")
	if err != nil {
		return err
	}
	for _, id := range clusters {
		number := strconv.FormatInt(id, 10)
		for _, key := range []string{"node-cluster-network:" + number, `laravel_unique_job:App\Jobs\UpgradeClusterSentinelJob:` + number} {
			if err := d.Queue.Redis.Del(ctx, d.CachePrefix+key).Err(); err != nil {
				return err
			}
		}
	}
	return nil
}

// horizon is the Redis connection of Horizon. Its keys have no prefix here.
type horizon struct {
	Client  redis.UniversalClient
	prefix  string
	dryRun  bool
	deleted int
}

func (h *horizon) keys(ctx context.Context) ([]string, error) {
	keys, err := h.Client.Keys(ctx, h.prefix+"*").Result()
	for i, key := range keys {
		if h.prefix != "" {
			keys[i] = strings.ReplaceAll(key, h.prefix, "")
		}
	}
	return keys, err
}

func (h *horizon) delete(ctx context.Context, key string) error {
	h.deleted++
	if h.dryRun {
		return nil
	}
	return h.Client.Del(ctx, h.prefix+key).Err()
}

// deleteOld deletes finished jobs, the lists and metrics of Horizon, and data that is older than seven days.
func (h *horizon) deleteOld(ctx context.Context, key string, now time.Time) error {
	kind, err := h.Client.Type(ctx, h.prefix+key).Result()
	if err != nil {
		return err
	}
	old := slices.ContainsFunc(horizonData, func(name string) bool { return strings.Contains(key, name) })
	if kind == "hash" {
		status, err := h.Client.HGet(ctx, h.prefix+key, "status").Result()
		if err != nil && err != redis.Nil {
			return err
		}
		old = status == "completed" || status == "failed"
	} else if number := timestamp.FindString(key); !old && number != "" {
		created, _ := strconv.ParseInt(number, 10, 64)
		old = created < now.UTC().AddDate(0, 0, -7).Unix()
	}
	if !old {
		return nil
	}
	return h.delete(ctx, key)
}

// deleteRedundantQueues keeps the first key of the queues whose names differ only in a number or a state.
func (h *horizon) deleteRedundantQueues(ctx context.Context) error {
	keys, err := h.keys(ctx)
	if err != nil {
		return err
	}
	groups := map[string][]string{}
	for _, key := range keys {
		if queueKey.MatchString(key) {
			name := stateSuffix.ReplaceAllString(numberSuffix.ReplaceAllString(key, ""), "")
			groups[name] = append(groups[name], key)
		}
	}
	for _, group := range groups {
		slices.SortStableFunc(group, func(a, b string) int {
			first, second := timestamp.FindString(a), timestamp.FindString(b)
			switch {
			case first == "" && second == "":
				return strings.Compare(a, b)
			case first == "": // The queue itself.
				return -1
			case second == "":
				return 1
			}
			return strings.Compare(second, first) // The newest one.
		})
		for _, key := range group[1:] {
			kind, err := h.Client.Type(ctx, h.prefix+key).Result()
			if err != nil {
				return err
			}
			// Redis has no empty sorted set, and the command never looks at a set.
			if kind != "string" && kind != "list" {
				continue
			}
			if err := h.delete(ctx, key); err != nil {
				return err
			}
		}
	}
	return nil
}

// deleteStale deletes locks without an end, or all locks.
func (h *horizon) deleteStale(ctx context.Context, prefix string, all bool) error {
	keys, err := h.Client.Keys(ctx, prefix+"*").Result()
	if err != nil {
		return err
	}
	for _, key := range keys {
		if !overlapKey.MatchString(key) {
			continue
		}
		if left, err := h.Client.TTL(ctx, key).Result(); err != nil {
			return err
		} else if left != -1 && !all {
			continue
		}
		if err := h.delete(ctx, key); err != nil {
			return err
		}
	}
	return nil
}

// failStuckJobs is cleanupStuckJobs(): it marks the Horizon jobs of stopped workers as failed. After a restart that is each
// job that runs. Otherwise, deployments and database backups can take hours, and other jobs have 12 hours.
func (h *horizon) failStuckJobs(ctx context.Context, now time.Time, restart bool) error {
	keys, err := h.keys(ctx)
	if err != nil {
		return err
	}
	for _, key := range keys {
		kind, err := h.Client.Type(ctx, h.prefix+key).Result()
		if err != nil {
			return err
		}
		if kind != "hash" {
			continue
		}
		job, err := h.Client.HGetAll(ctx, h.prefix+key).Result()
		if err != nil {
			return err
		}
		if job["status"] != "processing" && job["status"] != "reserved" {
			continue
		}
		var payload any
		if json.Unmarshal([]byte(job["payload"]), &payload) != nil || payload == nil {
			continue
		}
		started := phpvalue.ScanInt(job["reserved_at"])
		if started == 0 {
			started = phpvalue.ScanInt(job["created_at"])
		}
		if started == 0 {
			continue
		}
		reason := "System restart - all workers terminated"
		if !restart {
			fields, _ := payload.(map[string]any)
			class, _ := fields["displayName"].(string)
			if strings.Contains(class, "ApplicationDeploymentJob") || strings.Contains(class, "DatabaseBackupJob") || now.Unix()-started <= 12*60*60 {
				continue
			}
			reason = "Processing for more than 12 hours"
		}
		h.deleted++
		if h.dryRun {
			continue
		}
		if err := h.Client.HSet(ctx, h.prefix+key, "status", "failed", "failed_at", now.Unix(), "exception", "Job cleaned up by cleanup:redis - "+reason).Err(); err != nil {
			return err
		}
	}
	return nil
}
