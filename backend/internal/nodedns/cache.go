package nodedns

import (
	"context"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/phpserialize"
	"app/models"
)

// valueCache is the part of the Laravel cache that holds arrays, as remote.RedisCache does.
type valueCache interface {
	GetValue(ctx context.Context, key string) (*phpserialize.Value, error)
	PutValue(ctx context.Context, key string, value any, ttl time.Duration) error
}

func asValueCache(u *apiwrite.Unit) valueCache {
	cache, err := u.Cache()
	if err != nil {
		return nil
	}
	vc, _ := cache.(valueCache)
	return vc
}

func problemsKey(workloadID int64) string {
	return "node-workload-dns-problems:" + strconv.FormatInt(workloadID, 10)
}

// loadProblems reads the problems of the hostnames of the workload that the last sync kept in the cache.
func loadProblems(u *apiwrite.Unit, workloadID int64) map[string]string {
	problems := map[string]string{}
	vc := asValueCache(u)
	if vc == nil {
		return problems
	}
	value, err := vc.GetValue(u.Ctx, problemsKey(workloadID))
	if err != nil || value == nil || value.Kind() != phpserialize.Array {
		return problems
	}
	for _, item := range value.Items() {
		if text, ok := item.Value.Str(); ok {
			problems[item.Key.String()] = text
		}
	}
	return problems
}

// saveProblems keeps the problems for 7 days, like NodeWorkloadDnsRecords::sync().
func saveProblems(u *apiwrite.Unit, workloadID int64, problems map[string]string) {
	vc := asValueCache(u)
	if vc == nil {
		return
	}
	value := map[string]any{}
	for name, problem := range problems {
		value[name] = problem
	}
	_ = vc.PutValue(u.Ctx, problemsKey(workloadID), value, ProblemsTTL)
}

func cacheGetString(u *apiwrite.Unit, key string) (string, bool) {
	cache, err := u.Cache()
	if err != nil {
		return "", false
	}
	value, found, err := cache.Get(u.Ctx, key)
	if err != nil || !found {
		return "", false
	}
	return value, true
}

func cachePutString(u *apiwrite.Unit, key, value string, ttl time.Duration) {
	cache, err := u.Cache()
	if err != nil {
		return
	}
	_ = cache.Put(u.Ctx, key, value, ttl)
}

// hasRecentFluxHeartbeat is Node::hasRecentFluxHeartbeat(): the Flux connection of the Node is connected and its last
// heartbeat is not older than 120 seconds.
func hasRecentFluxHeartbeat(u *apiwrite.Unit, node *models.Node) bool {
	vc := asValueCache(u)
	if vc == nil {
		return false
	}
	value, err := vc.GetValue(u.Ctx, "flux:connection:"+node.UUID)
	if err != nil || value == nil || value.Kind() != phpserialize.Array {
		return false
	}
	status, _ := value.Get("status").Str()
	heartbeat, ok := value.Get("last_heartbeat_at").Str()
	if status != "connected" || !ok {
		return false
	}
	at, ok := parseHeartbeat(heartbeat)
	if !ok {
		return false
	}
	return at.After(u.Now().Add(-120 * time.Second))
}

func parseHeartbeat(text string) (time.Time, bool) {
	text = strings.TrimSpace(text)
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
		if at, err := time.Parse(layout, text); err == nil {
			return at, true
		}
	}
	return time.Time{}, false
}

// isOffline is NotifyNodeReachability::isOffline(): the team got the unreachable notification and Sentinel still has
// no recent heartbeat.
func isOffline(u *apiwrite.Unit, node *models.Node) bool {
	return node.UnreachableNotifiedAt != nil && !hasRecentFluxHeartbeat(u, node)
}
