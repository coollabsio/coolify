package apimetrics

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"

	"app/internal/phpvalue"
)

// Sentinel uses milliseconds and numeric measurements. A missing capture
// means no response, distinct from an empty history.
type sample struct {
	Time                                                                           int64
	Mount                                                                          string
	Percent, Used, UsedPercent, RxBytesPerSec, TxBytesPerSec, Load1, Load5, Load15 float64
}
type point [2]float64

func formatMetrics(w window, server bool, captured map[string]json.RawMessage) (map[string]any, error) {
	out := make(map[string]any, len(w.types))
	for _, kind := range w.types {
		if _, done := out[kind]; done {
			continue
		}
		raw := captured[kind]
		if raw == nil {
			out[kind] = nil
			continue
		}
		var rows []sample
		if err := json.Unmarshal(raw, &rows); err != nil {
			return nil, fmt.Errorf("invalid Sentinel %s history", kind)
		}
		series := func(value func(sample) float64) []point {
			points := make([]point, len(rows))
			for i, r := range rows {
				points[i] = point{float64(r.Time), value(r)}
			}
			return reduce(points, w.minutes)
		}
		switch kind {
		case "cpu":
			out[kind] = series(func(r sample) float64 { return r.Percent })
		case "memory":
			if server {
				out[kind] = series(func(r sample) float64 { return r.UsedPercent })
			} else {
				points := series(func(r sample) float64 { return r.Used })
				for i, p := range points {
					points[i][1] = phpvalue.Round(p[1]/(1024*1024), 2)
				}
				out[kind] = points
			}
		case "disk":
			mounts := map[string][]point{}
			for _, r := range rows {
				mounts[r.Mount] = append(mounts[r.Mount], point{float64(r.Time), r.UsedPercent})
			}
			for mount, samples := range mounts {
				mounts[mount] = reduce(samples, w.minutes)
			}
			if len(mounts) == 0 {
				out[kind] = []point{}
			} else {
				out[kind] = mounts
			}
		case "network":
			out[kind] = map[string][]point{"rx": series(func(r sample) float64 { return r.RxBytesPerSec }), "tx": series(func(r sample) float64 { return r.TxBytesPerSec })}
		case "load":
			out[kind] = map[string][]point{"load1": series(func(r sample) float64 { return r.Load1 }), "load5": series(func(r sample) float64 { return r.Load5 }), "load15": series(func(r sample) float64 { return r.Load15 })}
		}
	}
	return out, nil
}

func reduce(points []point, minutes int) []point {
	if minutes > 1440 {
		type bucket struct{ sum, count float64 }
		buckets := map[int64]bucket{}
		times := make([]int64, 0)
		for _, p := range points {
			t := int64(p[0]) / 60000 * 60000
			b, exists := buckets[t]
			if !exists {
				times = append(times, t)
			}
			buckets[t] = bucket{b.sum + p[1], b.count + 1}
		}
		slices.Sort(times)
		points = points[:0]
		for _, t := range times {
			b := buckets[t]
			points = append(points, point{float64(t), b.sum / b.count})
		}
	}
	const limit = 1000
	if minutes <= 60 || len(points) <= limit {
		return points
	}
	// Preserve the PHP downsampleLTTB inclusive bucket boundaries and tie order.
	result := make([]point, 1, limit)
	result[0] = points[0]
	width := float64(len(points)-2) / (limit - 2)
	boundary := func(i int) int { return int(float64(i)*width) + 1 }
	last := len(points) - 1
	for i := 0; i < limit-2; i++ {
		start, end := boundary(i+1), min(boundary(i+2), last)
		var avg point
		nextStart, nextEnd := boundary(i+2), min(boundary(i+3), last)
		if nextStart <= nextEnd {
			for _, p := range points[nextStart : nextEnd+1] {
				avg[0] += p[0]
				avg[1] += p[1]
			}
			count := float64(nextEnd - nextStart + 1)
			avg[0] /= count
			avg[1] /= count
		}
		prev := result[len(result)-1]
		largest := -1.0
		var selected point
		for _, p := range points[start : end+1] {
			area := math.Abs((prev[0]-avg[0])*(p[1]-prev[1]) - (prev[0]-p[0])*(avg[1]-prev[1]))
			if area > largest {
				largest = area
				selected = p
			}
		}
		result = append(result, selected)
	}
	return append(result, points[last])
}
