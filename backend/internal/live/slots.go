package live

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"

	"app/internal/apiwrite"
	"app/internal/handoff"
)

// MaxSlots is the largest number that an administrator can save for a pool. The environment has no limit.
const MaxSlots = 500

// ErrNoPool tells that no worker of the host reported a pool with this name.
var ErrNoPool = errors.New("no worker of this host has this pool")

// SlotsRules check the fields of the page and the API. Null in slots means the number of the environment.
var SlotsRules = []apiwrite.FieldRules{
	apiwrite.F("pool", "required|string"),
	apiwrite.F("slots", "present|nullable|integer|min:1|max:"+strconv.Itoa(MaxSlots)),
}

// SlotsSaved is the reply to the user.
const SlotsSaved = "The worker uses the new number of slots in a few seconds."

// SlotsFrom reads slots after SlotsRules accepted it.
func SlotsFrom(in apiwrite.Input) *int {
	n, err := strconv.Atoi(in.Text("slots"))
	if err != nil {
		return nil
	}
	return &n
}

// slotsKey holds the saved slots by pool name. The host of a self-hosted worker is the ID of its container, which changes
// with each upgrade, so its value belongs to the instance. A Cloud node has its own values.
func slotsKey(q *handoff.Queue, cloud bool, host string) string {
	key := q.Prefix + "go-workers:slots"
	if cloud {
		key += ":" + host
	}
	return key
}

// SetSlots saves the slots of a pool, or removes the saved value when slots is nil. The worker uses the change with its next
// report, and also after a restart.
func SetSlots(ctx context.Context, q *handoff.Queue, cloud bool, host, pool string, slots *int) error {
	nodes, err := Nodes(ctx, q)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(nodes, func(n Node) bool {
		return n.Host == host && slices.ContainsFunc(n.Pools, func(p NodePool) bool { return p.Name == pool })
	}) {
		return ErrNoPool
	}
	if slots == nil {
		return q.Redis.HDel(ctx, slotsKey(q, cloud, host), pool).Err()
	}
	return q.Redis.HSet(ctx, slotsKey(q, cloud, host), pool, *slots).Err()
}

// JobSlots is how many jobs the running workers of a self-hosted instance run at the same time. It is 0 without a worker.
func JobSlots(ctx context.Context, q *handoff.Queue) (total int, err error) {
	nodes, err := Nodes(ctx, q)
	for _, node := range nodes {
		if node.State != StateRunning {
			continue
		}
		for _, pool := range node.Pools {
			total += pool.Slots
		}
	}
	return total, err
}

// slotsOf is the saved number of slots of a pool, or the one of the environment without a valid saved number.
func slotsOf(pool Pool, saved map[string]string) int {
	if n, err := strconv.Atoi(saved[pool.Name]); err == nil && n >= 1 && n <= MaxSlots {
		return n
	}
	return pool.Slots
}

// slots limits the jobs of a pool. The limit can change while jobs run: a lower one stops no job. Only one goroutine may
// call take.
type slots struct {
	mu          sync.Mutex
	limit, busy int
	changed     chan struct{} // Wakes take. It holds one signal, so no change gets lost.
}

func newSlots(limit int) *slots { return &slots{limit: limit, changed: make(chan struct{}, 1)} }

// take waits for a free slot. It returns false when ctx ended first.
func (s *slots) take(ctx context.Context) bool {
	for ctx.Err() == nil {
		s.mu.Lock()
		free := s.busy < s.limit
		if free {
			s.busy++
		}
		s.mu.Unlock()
		if free {
			return true
		}
		select {
		case <-s.changed:
		case <-ctx.Done():
		}
	}
	return false
}

func (s *slots) release() {
	s.mu.Lock()
	s.busy--
	s.mu.Unlock()
	s.wake()
}

// resize reports whether the limit changed.
func (s *slots) resize(limit int) bool {
	s.mu.Lock()
	changed := s.limit != limit
	s.limit = limit
	s.mu.Unlock()
	if changed {
		s.wake()
	}
	return changed
}

// over reports that more slots are taken than the limit allows, after the limit became lower.
func (s *slots) over() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.busy > s.limit
}

func (s *slots) size() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.limit
}

func (s *slots) wake() {
	select {
	case s.changed <- struct{}{}:
	default:
	}
}
