package nodefailover

import (
	"context"
	"strconv"
	"time"

	"app/internal/phpserialize"
	"app/internal/remote"
	"app/models"
)

type failureEntry struct {
	id     int64
	name   string
	reason string
}

type replacedEntry struct {
	id     int64
	name   string
	target string
}

// valueCache stores PHP arrays the way Laravel's Redis cache does. RedisCache has these methods;
// the adapter covers the cache interfaces that only store strings, such as MemoryCache in tests.
type valueCache interface {
	GetValue(context.Context, string) (*phpserialize.Value, error)
	PutValue(context.Context, string, any, time.Duration) error
	Forget(context.Context, string) error
}

type stringCache struct{ remote.Cache }

func (c stringCache) GetValue(ctx context.Context, key string) (*phpserialize.Value, error) {
	raw, found, err := c.Get(ctx, key)
	if err != nil || !found {
		return nil, err
	}
	return phpserialize.FromCache(raw)
}

func (c stringCache) PutValue(ctx context.Context, key string, value any, ttl time.Duration) error {
	return c.Put(ctx, key, phpserialize.From(value).ForCache(), ttl)
}

func asValueCache(cache remote.Cache) valueCache {
	if typed, ok := cache.(valueCache); ok {
		return typed
	}
	return stringCache{cache}
}

func cacheText(value *phpserialize.Value, key string) string {
	if value == nil {
		return ""
	}
	if item := value.Get(key); item != nil {
		if text, ok := item.Str(); ok {
			return text
		}
	}
	return ""
}

func startedStamp(node *models.Node) int64 {
	if node.FailoverStartedAt == nil {
		return 0
	}
	return node.FailoverStartedAt.Unix()
}

func failureKey(node *models.Node) string {
	return "node-failover-failures:" + strconv.FormatInt(node.ID, 10) + ":" + strconv.FormatInt(startedStamp(node), 10)
}

func replacedKey(node *models.Node) string {
	return "node-failover-replicas:" + strconv.FormatInt(node.ID, 10) + ":" + strconv.FormatInt(startedStamp(node), 10)
}

func getFailures(ctx context.Context, cache remote.Cache, node *models.Node) ([]failureEntry, error) {
	value, err := asValueCache(cache).GetValue(ctx, failureKey(node))
	if err != nil || value == nil || value.Kind() != phpserialize.Array {
		return nil, err
	}
	var list []failureEntry
	for _, item := range value.Items() {
		id, err := strconv.ParseInt(item.Key.String(), 10, 64)
		if err != nil {
			continue
		}
		list = append(list, failureEntry{id: id, name: cacheText(item.Value, "name"), reason: cacheText(item.Value, "reason")})
	}
	return list, nil
}

func putFailures(ctx context.Context, cache remote.Cache, node *models.Node, list []failureEntry) error {
	value := phpserialize.List()
	for _, entry := range list {
		item := phpserialize.List()
		item.Set("name", phpserialize.Text(entry.name))
		item.Set("reason", phpserialize.Text(entry.reason))
		value.Set(strconv.FormatInt(entry.id, 10), item)
	}
	return asValueCache(cache).PutValue(ctx, failureKey(node), value, 24*time.Hour)
}

func getReplaced(ctx context.Context, cache remote.Cache, node *models.Node) ([]replacedEntry, error) {
	value, err := asValueCache(cache).GetValue(ctx, replacedKey(node))
	if err != nil || value == nil || value.Kind() != phpserialize.Array {
		return nil, err
	}
	var list []replacedEntry
	for _, item := range value.Items() {
		id, err := strconv.ParseInt(item.Key.String(), 10, 64)
		if err != nil {
			continue
		}
		list = append(list, replacedEntry{id: id, name: cacheText(item.Value, "name"), target: cacheText(item.Value, "target")})
	}
	return list, nil
}

func putReplaced(ctx context.Context, cache remote.Cache, node *models.Node, list []replacedEntry) error {
	value := phpserialize.List()
	for _, entry := range list {
		item := phpserialize.List()
		item.Set("name", phpserialize.Text(entry.name))
		item.Set("target", phpserialize.Text(entry.target))
		value.Set(strconv.FormatInt(entry.id, 10), item)
	}
	return asValueCache(cache).PutValue(ctx, replacedKey(node), value, 24*time.Hour)
}

func recordFailure(ctx context.Context, cache remote.Cache, node *models.Node, workload *models.NodeWorkload, reason string) error {
	list, err := getFailures(ctx, cache, node)
	if err != nil {
		return err
	}
	if runes := []rune(reason); len(runes) > 500 {
		reason = string(runes[:500])
	}
	found := false
	for i := range list {
		if list[i].id == workload.ID {
			list[i] = failureEntry{workload.ID, workload.Name, reason}
			found = true
			break
		}
	}
	if !found {
		list = append(list, failureEntry{workload.ID, workload.Name, reason})
	}
	return putFailures(ctx, cache, node, list)
}
