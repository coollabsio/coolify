package nodeadmin

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodesetup"
	"app/internal/remote"
	"app/models"
)

// Metrics is the series of the "Metrics" page of a Node.
type Metrics struct {
	CPU, Memory, Disk, Load any
	Rx, Tx                  any
}

var rootMounts = []string{"/", "/app/db", "/data/coolify", "/data"}

// LoadMetrics is LoadServerMetrics::run() for a Node.
func LoadMetrics(ctx context.Context, s *apiwrite.Service, node *models.Node, minutes int, now time.Time) (Metrics, error) {
	var token string
	if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		current, err := models.Lock[models.Node](u.Ctx, node.ID)
		if err != nil || current == nil {
			return err
		}
		token, err = nodesetup.EnsureToken(u, current)
		return err
	}); err != nil {
		return Metrics{}, err
	}
	from := now.UTC().Add(-time.Duration(minutes) * time.Minute).Format("2006-01-02T15:04:05Z")
	kinds := []string{"cpu", "memory", "disk", "load", "network"}
	query := "from=" + from
	if minutes > 60 {
		bucket := int(math.Ceil(float64(minutes)/1000)) * 60_000
		query += "&bucket_ms=" + strconv.Itoa(bucket)
	}
	requests := make([]string, len(kinds))
	for i, kind := range kinds {
		url := "http://localhost:8888/api/" + kind + "/history?" + query
		requests[i] = `curl --fail --silent --show-error --max-time 10 -H @- "` + url + "\" <<'COOLIFY_SENTINEL_AUTH'\nAuthorization: Bearer " + token + "\nCOOLIFY_SENTINEL_AUTH"
	}
	script := "sh -s <<'COOLIFY_SENTINEL_SCRIPT'\n" + strings.Join(requests, "\nprintf '\\036'\n") + "\nCOOLIFY_SENTINEL_SCRIPT"
	out, err := s.Remote.Run(ctx, clusternode.SSH(node), []string{script}, remote.Opts{Timeout: 60 * time.Second, DisableMultiplexing: true, MaxAttempts: 1})
	if err != nil {
		return Metrics{}, Refusal("Could not read Sentinel metrics from this node.")
	}
	parts := strings.Split(out.Text, "\x1e")
	if len(parts) != len(kinds) {
		return Metrics{}, Refusal("Could not read Sentinel metrics from this node.")
	}
	rows := make([][]any, len(kinds))
	for i, part := range parts {
		list, err := decodeMetricRows(part)
		if err != nil {
			// CPU and memory keep the page usable. The other metrics arrived in a later Sentinel.
			if i < 2 {
				return Metrics{}, err
			}
			rows[i] = nil
			continue
		}
		rows[i] = list
	}
	cpu, err := series(rows[0], "percent", minutes)
	if err != nil {
		return Metrics{}, err
	}
	memory, err := series(rows[1], "usedPercent", minutes)
	if err != nil {
		return Metrics{}, err
	}
	var disk, load any
	if rows[2] != nil {
		diskRows := rows[2]
		if hasMount(diskRows) {
			mount := rootMountName(diskRows)
			kept := []any{}
			for _, item := range diskRows {
				if row, ok := item.(*apiwrite.Map); ok && apiwrite.String(row.Get("mount")) == mount {
					kept = append(kept, item)
				}
			}
			diskRows = kept
		}
		if value, err := series(diskRows, "usedPercent", minutes); err == nil {
			disk = value
		}
	}
	if rows[3] != nil {
		if value, err := series(rows[3], "load1", minutes); err == nil {
			load = value
		}
	}
	rx, tx := any([]any{}), any([]any{})
	if rows[4] != nil {
		if value, err := series(rows[4], "rxBytesPerSec", minutes); err == nil && value != nil {
			rx = value
		}
		if value, err := series(rows[4], "txBytesPerSec", minutes); err == nil && value != nil {
			tx = value
		}
	}
	return Metrics{CPU: cpu, Memory: memory, Disk: disk, Load: load, Rx: rx, Tx: tx}, nil
}

func decodeMetricRows(text string) ([]any, error) {
	text = strings.TrimSpace(text)
	if strings.Contains(text, "error") {
		message := "Sentinel could not read the metrics."
		if decoded, err := apiwrite.Decode([]byte(text)); err == nil {
			if fields, ok := decoded.(*apiwrite.Map); ok && fields != nil {
				message = cmp.Or(apiwrite.String(fields.Get("error")), message)
			}
		}
		if message == "Unauthorized" {
			message = "Unauthorized, please check your metrics token or restart Sentinel to set a new token."
		}
		return nil, Refusal(message)
	}
	decoded, err := apiwrite.Decode([]byte(text))
	if err != nil {
		return nil, Refusal("Sentinel returned invalid metrics history.")
	}
	list, ok := decoded.([]any)
	if !ok {
		return nil, Refusal("Sentinel returned invalid metrics history.")
	}
	return list, nil
}

func hasMount(rows []any) bool {
	for _, item := range rows {
		if row, ok := item.(*apiwrite.Map); ok && row.Has("mount") {
			return true
		}
	}
	return false
}

func rootMountName(rows []any) string {
	mounts := []string{}
	seen := map[string]bool{}
	for _, item := range rows {
		if row, ok := item.(*apiwrite.Map); ok {
			mount := apiwrite.String(row.Get("mount"))
			if !seen[mount] {
				seen[mount] = true
				mounts = append(mounts, mount)
			}
		}
	}
	for _, candidate := range rootMounts {
		if slices.Contains(mounts, candidate) {
			return candidate
		}
	}
	if len(mounts) == 1 {
		return mounts[0]
	}
	return ""
}

func series(rows []any, field string, minutes int) (any, error) {
	if rows == nil {
		return nil, nil
	}
	points := make([][2]float64, 0, len(rows))
	for _, item := range rows {
		row, _ := item.(*apiwrite.Map)
		if row == nil {
			continue
		}
		points = append(points, [2]float64{float64(apiwrite.Int(row.Get("time"))), apiwrite.Float(row.Get(field))})
	}
	if minutes > 24*60 {
		points = averagePerMinute(points)
	}
	if minutes > 60 && len(points) > 1000 {
		points = downsampleLTTB(points, 1000)
	}
	out := make([]any, len(points))
	for i, point := range points {
		out[i] = []any{int64(point[0]), point[1]}
	}
	return out, nil
}

func averagePerMinute(points [][2]float64) [][2]float64 {
	type bucket struct {
		sum   float64
		count int
	}
	buckets := map[int64]*bucket{}
	keys := []int64{}
	for _, point := range points {
		key := int64(point[0]) / 60_000 * 60_000
		if buckets[key] == nil {
			buckets[key] = &bucket{}
			keys = append(keys, key)
		}
		buckets[key].sum += point[1]
		buckets[key].count++
	}
	slices.Sort(keys)
	out := make([][2]float64, len(keys))
	for i, key := range keys {
		value := buckets[key]
		out[i] = [2]float64{float64(key), value.sum / float64(value.count)}
	}
	return out
}

func downsampleLTTB(data [][2]float64, threshold int) [][2]float64 {
	length := len(data)
	if threshold >= length || threshold <= 2 {
		return data
	}
	sampled := make([][2]float64, 0, threshold)
	sampled = append(sampled, data[0])
	bucketSize := float64(length-2) / float64(threshold-2)
	a := 0
	for i := 0; i < threshold-2; i++ {
		bucketStart := int(math.Floor(float64(i+1)*bucketSize)) + 1
		bucketEnd := min(int(math.Floor(float64(i+2)*bucketSize))+1, length-1)
		nextStart := int(math.Floor(float64(i+2)*bucketSize)) + 1
		nextEnd := min(int(math.Floor(float64(i+3)*bucketSize))+1, length-1)
		avgX, avgY := 0.0, 0.0
		count := nextEnd - nextStart + 1
		if count > 0 {
			for j := nextStart; j <= nextEnd; j++ {
				avgX += data[j][0]
				avgY += data[j][1]
			}
			avgX /= float64(count)
			avgY /= float64(count)
		}
		maxArea, maxIndex := -1.0, bucketStart
		pointAX, pointAY := data[a][0], data[a][1]
		for j := bucketStart; j <= bucketEnd; j++ {
			area := math.Abs((pointAX-avgX)*(data[j][1]-pointAY)-(pointAX-data[j][0])*(avgY-pointAY)) * 0.5
			if area > maxArea {
				maxArea, maxIndex = area, j
			}
		}
		sampled = append(sampled, data[maxIndex])
		a = maxIndex
	}
	sampled = append(sampled, data[length-1])
	return sampled
}
