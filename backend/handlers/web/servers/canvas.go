package servers

import (
	"strconv"
	"time"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/sentinelmetrics"
	"app/internal/webaction"
	"app/internal/webauth"
)

// CanvasUsage is ServerCanvas::usage(): the latest CPU, memory and disk use in percent, or null without data. The canvas
// asks often, so the answer stays in the cache for 30 seconds.
func (s *Server) CanvasUsage(c *webauth.Context) (any, error) {
	env, err := webaction.Environment(c)
	if err != nil {
		return nil, err
	}
	key := "server-canvas-usage:" + strconv.FormatInt(s.ID, 10)
	cached, err := env.Cache.GetValue(c, key)
	if err != nil || cached != nil {
		return cached, err
	}
	const minutes = 10
	source, err := s.metrics(c)
	if err != nil {
		return nil, err
	}
	if err := source.Prefetch(c, []string{"cpu", "memory", "disk"}, minutes); err != nil {
		return nil, err
	}
	usage := apiwrite.M()
	for _, metric := range []struct {
		name    string
		read    func(int) (sentinelmetrics.Series, error)
		minutes int // the greatest age of the value. Sentinel stores the disk usage only every 5 minutes.
	}{{"cpu", source.CPU, 1}, {"memory", source.Memory, 1}, {"disk", source.Disk, minutes}} {
		var latest any
		if points, err := metric.read(minutes); err == nil && len(points) > 0 {
			last, oldest := points[len(points)-1], c.App.Now().Add(-time.Duration(metric.minutes)*time.Minute)
			if last[0] >= float64(oldest.UnixMilli()) {
				latest = phpvalue.Round(last[1], 1)
			}
		}
		usage.Set(metric.name, latest)
	}
	return usage, env.Cache.PutValue(c, key, usage, 30*time.Second)
}
