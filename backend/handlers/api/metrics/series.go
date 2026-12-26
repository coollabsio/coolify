package metrics

import (
	"encoding/json"
	"fmt"

	"app/internal/phpvalue"
	"app/internal/sentinelmetrics"
)

// Sentinel uses milliseconds and numeric measurements. A missing capture
// means no response, distinct from an empty history.
type sample struct {
	Time                                                                           int64
	Mount                                                                          string
	Percent, Used, UsedPercent, RxBytesPerSec, TxBytesPerSec, Load1, Load5, Load15 float64
}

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
		series := func(value func(sample) float64) []sentinelmetrics.Point {
			points := make([]sentinelmetrics.Point, len(rows))
			for i, r := range rows {
				points[i] = sentinelmetrics.Point{float64(r.Time), value(r)}
			}
			return sentinelmetrics.Reduce(points, w.minutes)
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
			mounts := map[string][]sentinelmetrics.Point{}
			for _, r := range rows {
				mounts[r.Mount] = append(mounts[r.Mount], sentinelmetrics.Point{float64(r.Time), r.UsedPercent})
			}
			for mount, samples := range mounts {
				mounts[mount] = sentinelmetrics.Reduce(samples, w.minutes)
			}
			if len(mounts) == 0 {
				out[kind] = []sentinelmetrics.Point{}
			} else {
				out[kind] = mounts
			}
		case "network":
			out[kind] = map[string][]sentinelmetrics.Point{"rx": series(func(r sample) float64 { return r.RxBytesPerSec }), "tx": series(func(r sample) float64 { return r.TxBytesPerSec })}
		case "load":
			out[kind] = map[string][]sentinelmetrics.Point{"load1": series(func(r sample) float64 { return r.Load1 }), "load5": series(func(r sample) float64 { return r.Load5 }), "load15": series(func(r sample) float64 { return r.Load15 })}
		}
	}
	return out, nil
}
