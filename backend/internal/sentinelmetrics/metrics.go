package sentinelmetrics

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"app/internal/apimetrics"
	"app/internal/apiwrite"
	"app/internal/serverstate"
)

// Refusal is an error of Sentinel with a text for the user.
type Refusal string

func (r Refusal) Error() string { return string(r) }

// Source is a server or a container that Sentinel measures.
type Source struct {
	Env     *serverstate.Env
	Server  *serverstate.Server
	Enabled bool // isMetricsEnabled() of the server.

	Class     string // The PHP class of the model with the metrics.
	UUID      string // The uuid of that model.
	Container string // Only for a container that has another name than the uuid.
	Resource  bool   // The metrics of a container, not of the server.

	prefetched map[string]*string
}

// Series are the points of a chart. PHP answers null without a reply of Sentinel.
type Series = []apimetrics.Point

func (s *Source) endpoint(kind, from string, minutes int) string {
	path := "http://localhost:8888/api"
	if s.Resource {
		name := s.Container
		if name == "" {
			name = s.UUID
		}
		path += "/container/" + name
	}
	address := path + "/" + kind + "/history?from=" + from
	if minutes > 60 {
		address += fmt.Sprintf("&bucket_ms=%d", int(math.Ceil(float64(minutes)/1000))*60_000)
	}
	return address
}

var containerName = apiwrite.PatternOf("CONTAINER_NAME_PATTERN")

// Prefetch reads several kinds of metrics with one connection. The kinds are cpu, memory, disk, load and network.
func (s *Source) Prefetch(ctx context.Context, kinds []string, minutes int) error {
	if s.prefetched == nil {
		s.prefetched = map[string]*string{}
	}
	if !s.Enabled {
		return nil
	}
	if name := s.Container; s.Resource && name != "" && !containerName.Match(name) {
		return Refusal("Invalid container name.")
	}
	from := s.Env.Now().UTC().Add(-time.Duration(minutes) * time.Minute).Format("2006-01-02T15:04:05Z")
	token, err := s.Env.SentinelToken(ctx, s.Server)
	if err != nil {
		return err
	}
	// The token goes to curl on stdin, so it is not a process argument. It has no character that can end the heredoc.
	requests := make([]string, len(kinds))
	for i, kind := range kinds {
		requests[i] = `curl -sS --connect-timeout 2 --max-time 3 -H @- "` + s.endpoint(kind, from, minutes) + "\" <<'COOLIFY_SENTINEL_AUTH'\nAuthorization: Bearer " + token + "\nCOOLIFY_SENTINEL_AUTH"
	}
	script := strings.Join(requests, "\nprintf '\\036'\n")
	response, ok, err := FetchOverSSH(ctx, s.Env, s.Server, "docker exec -i coolify-sentinel sh -s <<'COOLIFY_SENTINEL_SCRIPT'\n"+script+"\nCOOLIFY_SENTINEL_SCRIPT",
		fmt.Sprintf("%s:%s:%s:%s:%d", s.Class, s.UUID, s.Container, strings.Join(kinds, ","), minutes))
	if err != nil || !ok {
		return err
	}
	parts := strings.Split(response, "\x1e")
	if len(parts) != len(kinds) {
		return nil
	}
	for i, kind := range kinds {
		text := strings.TrimSpace(parts[i])
		s.prefetched[kind] = &text
	}
	return nil
}

// rows decodes the reply for one kind. It is nil without a reply.
func (s *Source) rows(kind string) ([]*apiwrite.Map, error) {
	response := s.prefetched[kind]
	if response == nil {
		return nil, nil
	}
	decoded, err := apiwrite.Decode([]byte(*response))
	if strings.Contains(*response, "error") {
		text := "Something is not okay, are you okay?"
		if body, ok := decoded.(*apiwrite.Map); ok && err == nil {
			if message, ok := body.Get("error").(string); ok {
				text = message
			}
		}
		if text == "Unauthorized" {
			text = "Unauthorized, please check your metrics token or restart Sentinel to set a new token."
		}
		return nil, Refusal(text)
	}
	out := []*apiwrite.Map{}
	list, _ := decoded.([]any)
	for _, item := range list {
		if row, ok := item.(*apiwrite.Map); ok {
			out = append(out, row)
		}
	}
	return out, nil
}

func number(value any) float64 {
	switch v := value.(type) {
	case int64:
		return float64(v)
	case float64:
		return v
	}
	return 0
}

func series(rows []*apiwrite.Map, field string, minutes int) Series {
	if rows == nil {
		return nil
	}
	points := make(Series, len(rows))
	for i, row := range rows {
		points[i] = apimetrics.Point{math.Trunc(number(row.Get("time"))), number(row.Get(field))}
	}
	return apimetrics.Reduce(points, minutes)
}

// CPU is getCpuMetrics().
func (s *Source) CPU(minutes int) (Series, error) {
	rows, err := s.rows("cpu")
	return series(rows, "percent", minutes), err
}

// Memory is getMemoryMetrics(): percent for a server, megabytes for a container.
func (s *Source) Memory(minutes int) (Series, error) {
	rows, err := s.rows("memory")
	if !s.Resource {
		return series(rows, "usedPercent", minutes), err
	}
	points := series(rows, "used", minutes)
	for i := range points {
		points[i][1] = math.Round(points[i][1]*100/(1024*1024)) / 100
	}
	return points, err
}

// Load is getLoadMetrics().
func (s *Source) Load(minutes int) (Series, error) {
	rows, err := s.rows("load")
	return series(rows, "load1", minutes), err
}

// Network is getNetworkMetrics().
func (s *Source) Network(minutes int) (rx, tx Series, err error) {
	rows, err := s.rows("network")
	return series(rows, "rxBytesPerSec", minutes), series(rows, "txBytesPerSec", minutes), err
}

// Disk is getDiskMetrics(): the usage of the root file system.
func (s *Source) Disk(minutes int) (Series, error) {
	rows, err := s.rows("disk")
	if slices.ContainsFunc(rows, func(row *apiwrite.Map) bool { return row.Has("mount") }) {
		mount := rootMount(rows)
		rows = slices.DeleteFunc(rows, func(row *apiwrite.Map) bool { return row.Get("mount") != mount })
	}
	return series(rows, "usedPercent", minutes), err
}

// rootMount is rootMountName().
func rootMount(rows []*apiwrite.Map) any {
	var mounts []any
	for _, row := range rows {
		if mount := row.Get("mount"); row.Has("mount") && !slices.Contains(mounts, mount) {
			mounts = append(mounts, mount)
		}
	}
	for _, known := range []any{"/", "/app/db", "/data/coolify", "/data"} {
		if slices.Contains(mounts, known) {
			return known
		}
	}
	if len(mounts) == 1 {
		return mounts[0]
	}
	return nil
}
