package live

import (
	_ "embed"
	"encoding/json"
	"errors"
	"log"
	"os"
	"slices"
	"strconv"
	"strings"

	"app/internal/activity"
	"app/internal/config"
	"app/internal/handoff"
)

// Pool is a number of slots that work only on their own queues, like a supervisor of Horizon. A job of an earlier queue
// starts before a job of a later one.
type Pool struct {
	Name   string
	Queues []string
	Slots  int
}

// PoolsFromEnv returns the pools of this node. Cloud has one pool for each queue, so a busy queue cannot delay the others.
// The numbers of config/horizon.php are the defaults, and WORKER_<QUEUE>_PROCESSES changes one, for example
// WORKER_DEPLOYMENTS_PROCESSES.
//
// Self-hosted instances have one pool of WORKER_MAX_PROCESSES slots that works on all queues, so no job stays behind.
func PoolsFromEnv(cloud bool) ([]Pool, error) {
	if !cloud {
		slots, err := Positive(config.WorkerKey("MAX_PROCESSES"), 4)
		if err != nil {
			return nil, err
		}
		return []Pool{{Name: "default", Queues: handoff.Queues, Slots: slots}}, nil
	}
	var pools []Pool
	for _, name := range handoff.Queues {
		slots, err := Positive(config.WorkerKey(strings.ToUpper(name)+"_PROCESSES"), queues.CloudPools[name])
		if err != nil {
			return nil, err
		}
		pools = append(pools, Pool{Name: name, Queues: []string{name}, Slots: slots})
	}
	return pools, nil
}

// Positive reads a whole number above zero from the environment.
//
// An invalid number is an error: a worker that silently runs with another number of slots than the one that was set is found
// only when a queue is late. In a HORIZON_ variable it gives the fallback, as in Horizon, so that an upgrade does not stop
// the worker.
func Positive(key string, fallback int) (int, error) {
	raw := os.Getenv(key)
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		if strings.HasPrefix(key, "HORIZON_") {
			log.Printf("live: %s is not a positive number, so the worker uses %d", key, fallback)
			return fallback, nil
		}
		return 0, errors.New(key + " must be a positive number")
	}
	return n, nil
}

// queues.json has the pools of Horizon on Cloud, and the queue of each class of GoHandoff::ALLOWED on both kinds of
// installation. tests/Feature/LaravelGoQueuesTest.php writes it from PHP and fails when PHP changes.
//
//go:embed queues.json
var queuesJSON []byte

type queueTable struct {
	CloudPools map[string]int `json:"cloud_pools"`
	Classes    map[string]struct {
		SelfHosted string `json:"self_hosted"`
		Cloud      string `json:"cloud"`
		// The names of the parameters of the constructor or the action.
		Arguments []string `json:"arguments"`
	} `json:"classes"`
}

var queues = func() (table queueTable) {
	if err := json.Unmarshal(queuesJSON, &table); err != nil {
		panic("live: invalid queues.json")
	}
	return table
}()

// Arguments returns the parameters of a PHP class in their order. It reports false for a class that Go never starts.
func Arguments(class string) ([]string, bool) {
	entry, found := queues.Classes[class]
	return entry.Arguments, found
}

// queueOf is the queue on which PHP runs the job. A name that no pool serves would leave the job without a worker, so it
// counts as no name.
func (w *Worker) queueOf(d *delivery) string {
	pair := queues.Classes[d.Class]
	byClass := pair.SelfHosted
	if w.Instance.Cloud {
		byClass = pair.Cloud
	}
	for _, name := range []string{d.Envelope.Queue, queueArgument(d), byClass} {
		if slices.Contains(handoff.Queues, name) {
			return name
		}
	}
	return "default"
}

// queueArgument is the queue that CoolifyTask gets as an argument of its constructor.
func queueArgument(d *delivery) string {
	var args struct{ Queue string }
	if d.Class != activity.Class || json.Unmarshal(d.args, &args) != nil {
		return ""
	}
	return args.Queue
}
