package sentinelmetrics

import (
	"context"
	"crypto/md5"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"app/internal/apiwrite"
	"app/internal/contain"
	"app/internal/phpvalue"
	"app/internal/remote"
)

// Prefetch reads the summary, the running containers when the caller wants them, and the history of each metric with one
// command for each server, for all servers at the same time. The other methods then use these answers.
func Prefetch(ctx context.Context, hosts []*Host, containers bool, metrics ...string) error {
	errs := make([]error, len(hosts))
	var work sync.WaitGroup
	for i, h := range hosts {
		urls := []string{hostAPI + "/summary"}
		if containers {
			urls = append(urls, hostAPI+"/containers/current")
		}
		for _, metric := range metrics {
			urls = append(urls, h.historyURL(metric))
		}
		work.Go(func() { errs[i] = contain.Panic(func() error { return h.prefetch(ctx, urls) }) })
	}
	work.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (h *Host) cacheKey(url string) string {
	return fmt.Sprintf("metrics:%s:%x", h.Server.UUID, md5.Sum([]byte(url)))
}

// answer decodes a valid answer of Sentinel. It is nil for another text.
func answer(text string) any {
	body, err := apiwrite.Decode([]byte(text))
	if object, ok := body.(*apiwrite.Map); err != nil || ok && object.Has("error") {
		return nil
	}
	return body
}

func (h *Host) prefetch(ctx context.Context, urls []string) error {
	h.batch = map[string]any{}
	var wanted []string
	for _, url := range urls {
		cached, err := h.Env.Cache.GetValue(ctx, h.cacheKey(url))
		if err != nil {
			return err
		}
		if text, ok := cached.Str(); cached != nil && ok {
			h.batch[url] = answer(text)
		} else {
			wanted = append(wanted, url)
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	for _, url := range wanted {
		h.batch[url] = nil
	}
	token, err := h.Env.SentinelToken(ctx, h.Server)
	if err != nil {
		return nil // The server has no usable token, so it has no metrics.
	}
	script := make([]string, len(wanted))
	for i, url := range wanted {
		script[i] = "curl -s --connect-timeout 3 --max-time 10 -H @- \"" + url + "\" <<'COOLIFY_SENTINEL_AUTH'\nAuthorization: Bearer " + token + "\nCOOLIFY_SENTINEL_AUTH"
	}
	// `true` comes last: a failed curl empties only its own answer.
	command := "docker exec -i coolify-sentinel sh -s <<'COOLIFY_SENTINEL_SCRIPT'\n" + strings.Join(script, "\nprintf '\\036'\n") + "\ntrue\nCOOLIFY_SENTINEL_SCRIPT"
	out, err := h.Env.Remote.Run(ctx, h.Server.Server, []string{command}, remote.Opts{Timeout: 20 * time.Second, MaxAttempts: 1})
	if err != nil {
		return ctx.Err()
	}
	answers := strings.Split(out.Text, "\x1e")
	if len(answers) != len(wanted) {
		return nil
	}
	for i, url := range wanted {
		text := phpvalue.Trim(answers[i])
		if body := answer(text); body != nil {
			h.batch[url] = body
			if err := h.Env.Cache.PutValue(ctx, h.cacheKey(url), text, time.Minute); err != nil {
				return err
			}
		}
	}
	return nil
}

// Usage is hostUsage(): the use of CPU and memory in the last hour, from the history. Range must be 1h. It is nil without any point.
func (h *Host) Usage(ctx context.Context) *apiwrite.Map {
	cpu, memory := h.History(ctx, "cpu", "percent"), h.History(ctx, "memory", "usedPercent")
	if len(cpu) == 0 && len(memory) == 0 {
		return nil
	}
	reduce := func(points Series) (average, highest any) {
		if len(points) == 0 {
			return nil, nil
		}
		sum, values := 0.0, []float64{}
		for _, point := range points {
			sum, values = sum+point[1], append(values, point[1])
		}
		return sum / float64(len(points)), slices.Max(values)
	}
	cpuAvg, cpuMax := reduce(cpu)
	memAvg, memMax := reduce(memory)
	return apiwrite.M("windowSeconds", int64(3600), "cpuCount", nil, "cpuAvg", cpuAvg, "cpuMax", cpuMax, "memAvg", memAvg, "memMax", memMax)
}

// Container is the current use of a running container. A missing value is nil.
type Container struct {
	ID                       string
	CPU, Memory, Disk, Speed *float64
}

// Containers is containersCurrent().
func (h *Host) Containers(ctx context.Context) []Container {
	body, err := h.read(ctx, hostAPI+"/containers/current")
	list, _ := body.([]any)
	if err != nil {
		return nil
	}
	var out []Container
	for _, item := range list {
		c, _ := item.(*apiwrite.Map)
		if c == nil || apiwrite.String(c.Child("status").Get("state")) != "running" {
			continue
		}
		value := func(group, field string, whole bool) *float64 {
			raw := c.Child(group).Get(field)
			if raw == nil {
				return nil
			}
			n := apiwrite.Float(raw)
			if whole {
				n = float64(apiwrite.Int(raw))
			}
			return &n
		}
		sum := func(group, a, b string) *float64 {
			if c.Get(group) == nil {
				return nil
			}
			n := apiwrite.Float(c.Child(group).Get(a)) + apiwrite.Float(c.Child(group).Get(b))
			return &n
		}
		out = append(out, Container{apiwrite.String(c.Get("id")), value("cpu", "percent", false), value("memory", "used", true),
			sum("disk", "writableLayer", "volumesTotal"), sum("network", "rxBytesPerSec", "txBytesPerSec")})
	}
	return out
}
