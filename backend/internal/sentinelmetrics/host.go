package sentinelmetrics

import (
	"context"
	"crypto/md5"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"app/internal/apimetrics"
	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/sentinelreport"
	"app/internal/serverstate"
)

// Host reads the metrics of a server in buckets, which are the same for each server. It ports the requests of
// App\Services\SentinelMetricsClient that read one address each.
type Host struct {
	Env    *serverstate.Env
	Server *serverstate.Server
	Range  string // 1h, 24h, 7d or 30d.
	from   string
	batch  map[string]any // The answers of Prefetch by address. A failed one is nil.
}

const hostAPI = "http://localhost:8888/api"

// BucketMs is bucketMs().
func BucketMs(span string) int64 {
	switch span {
	case "1h":
		return 60_000
	case "7d":
		return 30 * 60_000
	case "30d":
		return 2 * 60 * 60_000
	}
	return 5 * 60_000
}

func (h *Host) historyURL(metric string) string {
	if h.from == "" {
		now := h.Env.Now().UTC().Truncate(time.Minute)
		switch h.Range {
		case "1h":
			now = now.Add(-time.Hour)
		case "7d":
			now = now.AddDate(0, 0, -7)
		case "30d":
			now = now.AddDate(0, 0, -30)
		default:
			now = now.AddDate(0, 0, -1)
		}
		h.from = now.Format("2006-01-02T15:04:05Z")
	}
	return fmt.Sprintf("%s/%s/history?from=%s&bucket_ms=%d", hostAPI, metric, h.from, BucketMs(h.Range))
}

var errHost = errors.New("metrics request failed")

// read is raw(): a valid answer stays in the cache for a minute.
func (h *Host) read(ctx context.Context, url string) (any, error) {
	if body, done := h.batch[url]; done {
		if body == nil {
			return nil, errHost
		}
		return body, nil
	}
	key := fmt.Sprintf("metrics:%s:%x", h.Server.UUID, md5.Sum([]byte(url)))
	cached, err := h.Env.Cache.GetValue(ctx, key)
	if err != nil {
		return nil, err
	}
	if cached != nil {
		text, _ := cached.Str()
		return apiwrite.Decode([]byte(text))
	}
	token, err := h.Env.SentinelToken(ctx, h.Server)
	if err != nil {
		return nil, err
	}
	command := "curl -sS --connect-timeout 2 --max-time 3 -H @- \"" + url + "\" <<'COOLIFY_SENTINEL_AUTH'\nAuthorization: Bearer " + token + "\nCOOLIFY_SENTINEL_AUTH"
	text, _, err := FetchOverSSH(ctx, h.Env, h.Server, "docker exec -i coolify-sentinel sh -s <<'COOLIFY_SENTINEL_SCRIPT'\n"+command+"\nCOOLIFY_SENTINEL_SCRIPT", url)
	if err != nil {
		return nil, err
	}
	body, err := apiwrite.Decode([]byte(text))
	if err != nil || body == nil {
		return nil, errHost
	}
	if object, ok := body.(*apiwrite.Map); ok && object.Has("error") {
		return nil, errHost
	}
	return body, h.Env.Cache.PutValue(ctx, key, text, time.Minute)
}

// Summary is summary(). It is nil without a valid answer.
func (h *Host) Summary(ctx context.Context) *apiwrite.Map {
	body, err := h.read(ctx, hostAPI+"/summary")
	if err != nil {
		return nil
	}
	object, ok := body.(*apiwrite.Map)
	if list, isList := body.([]any); isList && len(list) == 0 {
		object, ok = apiwrite.M(), true
	}
	if !ok {
		return nil
	}
	summary, err := sentinelreport.ParseSummary(object)
	if err != nil {
		return nil
	}
	return summary
}

// History is history(), and networkHistory() for the metric "network" with one of its fields.
func (h *Host) History(ctx context.Context, metric, field string) Series {
	body, err := h.read(ctx, h.historyURL(metric))
	list, _ := body.([]any)
	if err != nil || len(list) == 0 {
		return Series{}
	}
	var rows []*apiwrite.Map
	for _, item := range list {
		if row, ok := item.(*apiwrite.Map); ok {
			rows = append(rows, row)
		}
	}
	if metric == "disk" && slices.ContainsFunc(rows, func(row *apiwrite.Map) bool { return row.Has("mount") }) {
		mount := rootMount(rows)
		rows = slices.DeleteFunc(rows, func(row *apiwrite.Map) bool { return row.Get("mount") != mount })
	}
	width := BucketMs(h.Range)
	sums, counts := map[int64]float64{}, map[int64]float64{}
	for _, row := range rows {
		bucket := int64(apiwrite.Float(row.Get("time"))) / width * width
		sums[bucket] += apiwrite.Float(row.Get(field))
		counts[bucket]++
	}
	points := Series{}
	for _, bucket := range slices.Sorted(maps.Keys(sums)) {
		points = append(points, [2]float64{float64(bucket), phpvalue.Round(sums[bucket]/counts[bucket], 2)})
	}
	return points
}

// Fields are the field of history() for each metric.
var Fields = map[string]string{"cpu": "percent", "memory": "used", "disk": "usedPercent", "load": "load1"}

// Since keeps the points from a time in milliseconds.
func Since(points Series, from int64) Series {
	return slices.DeleteFunc(slices.Clone(points), func(p apimetrics.Point) bool { return p[0] < float64(from) })
}
