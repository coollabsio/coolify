package nodeadmin

import (
	"context"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodesetup"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
)

// ContainerMetrics are the CPU and memory series of the containers of one replica of a workload.
type ContainerMetrics struct {
	CPU, Memory any
}

var workloadContainerName = apiwrite.PatternOf("CONTAINER_NAME_PATTERN")

// LoadContainerMetrics is Node::getContainerMetrics() for workload containers through Sentinel: the rows of the
// containers are merged by time into one series for CPU and one for memory, which is in megabytes. It is nil when
// metrics are disabled on the Node.
func LoadContainerMetrics(ctx context.Context, s *apiwrite.Service, node *models.Node, containers []string, minutes int, now time.Time) (*ContainerMetrics, error) {
	if minutes < 1 || minutes > 43200 {
		return nil, Refusal("Invalid metrics time range.")
	}
	if !nodesetup.MetricsEnabled(node) {
		return nil, nil
	}
	if len(containers) == 0 {
		return nil, nil
	}
	for _, container := range containers {
		if !workloadContainerName.Match(container) {
			return nil, Refusal("Invalid container name.")
		}
	}
	var token string
	if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		current, err := models.Lock[models.Node](u.Ctx, node.ID)
		if err != nil || current == nil {
			return err
		}
		token, err = nodesetup.EnsureToken(u, current)
		return err
	}); err != nil {
		return nil, err
	}
	from := now.UTC().Add(-time.Duration(minutes) * time.Minute).Format("2006-01-02T15:04:05Z")
	kinds := []string{"cpu", "memory"}
	requests := make([]string, 0, len(kinds)*len(containers))
	for _, kind := range kinds {
		for _, container := range containers {
			url := "http://localhost:8888/api/container/" + container + "/" + kind + "/history?from=" + from
			if minutes > 60 {
				url += "&bucket_ms=" + strconv.Itoa(int(math.Ceil(float64(minutes)/1000))*60_000)
			}
			requests = append(requests, `curl --fail --silent --show-error --max-time 10 -H @- "`+url+"\" <<'COOLIFY_SENTINEL_AUTH'\nAuthorization: Bearer "+token+"\nCOOLIFY_SENTINEL_AUTH")
		}
	}
	script := "sh -s <<'COOLIFY_SENTINEL_SCRIPT'\n" + strings.Join(requests, "\nprintf '\\036'\n") + "\nCOOLIFY_SENTINEL_SCRIPT"
	out, err := s.Remote.Run(ctx, clusternode.SSH(node), []string{script}, remote.Opts{Timeout: 60 * time.Second, DisableMultiplexing: true, MaxAttempts: 1})
	if err != nil {
		return nil, Refusal("Could not read Sentinel metrics from this node.")
	}
	parts := strings.Split(out.Text, "\x1e")
	if len(parts) != len(requests) {
		return nil, Refusal("Could not read Sentinel metrics from this node.")
	}
	rows := map[string][]any{"cpu": {}, "memory": {}}
	for i, part := range parts {
		kind := kinds[i/len(containers)]
		decoded, err := apiwrite.Decode([]byte(strings.TrimSpace(part)))
		list, ok := decoded.([]any)
		if err != nil || !ok {
			return nil, Refusal("Sentinel returned invalid metrics history.")
		}
		rows[kind] = append(rows[kind], list...)
	}
	for _, kind := range kinds {
		sort.SliceStable(rows[kind], func(i, j int) bool {
			left, _ := rows[kind][i].(*apiwrite.Map)
			right, _ := rows[kind][j].(*apiwrite.Map)
			if left == nil || right == nil {
				return false
			}
			return apiwrite.Int(left.Get("time")) < apiwrite.Int(right.Get("time"))
		})
	}
	cpu, err := series(rows["cpu"], "percent", minutes)
	if err != nil {
		return nil, err
	}
	memory, err := series(rows["memory"], "used", minutes)
	if err != nil {
		return nil, err
	}
	return &ContainerMetrics{CPU: cpu, Memory: containerMegabytes(memory)}, nil
}

// containerMegabytes is convertContainerMemoryBytesToMegabytes().
func containerMegabytes(value any) any {
	list, ok := value.([]any)
	if !ok {
		return value
	}
	out := make([]any, len(list))
	for i, item := range list {
		point, ok := item.([]any)
		if !ok || len(point) != 2 {
			out[i] = item
			continue
		}
		out[i] = []any{point[0], phpvalue.Round(apiwrite.Float(point[1])/(1024*1024), 2)}
	}
	return out
}
