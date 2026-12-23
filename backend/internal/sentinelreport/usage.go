package sentinelreport

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"app/internal/apiwrite"
	"app/internal/serverstate"
)

var errMalformed = errors.New("malformed usage in the Sentinel report")

// rememberUsage is ServerUsage::rememberDisk(), rememberSummary() and rememberHostUsage().
func rememberUsage(ctx context.Context, env *serverstate.Env, server *serverstate.Server, report *apiwrite.Map) error {
	put := func(kind string, value *apiwrite.Map, ttl time.Duration) error {
		value.Set("at", env.Now().Unix())
		text, err := apiwrite.Encode(value)
		if err != nil {
			return err
		}
		return env.Cache.Put(ctx, "server-usage-"+kind+":"+strconv.FormatInt(server.ID, 10), string(text), ttl)
	}
	var errs []error
	disk, _ := report.Get("filesystem_usage_root").(*apiwrite.Map)
	if percent, ok := number(disk.Get("used_percentage")); ok {
		errs = append(errs, put("disk", apiwrite.M("percent", percent), 24*time.Hour))
	}
	if summary, ok := asMap(report.Get("summary")); ok {
		values, err := parseSummary(summary)
		if err == nil {
			err = put("summary", apiwrite.M("summary", values), server.SentinelWait())
		}
		errs = append(errs, err)
	}
	if usage, ok := asMap(report.Get("host_usage")); ok {
		errs = append(errs, put("host", apiwrite.M("summary", parseHostUsage(usage)), server.SentinelWait()))
	}
	return errors.Join(errs...)
}

// asMap also accepts [], which is an empty PHP array like {}.
func asMap(value any) (*apiwrite.Map, bool) {
	switch v := value.(type) {
	case *apiwrite.Map:
		return v, v != nil
	case []any:
		return apiwrite.M(), true
	}
	return nil, false
}

// number is is_numeric() with the value as a float.
func number(value any) (float64, bool) {
	switch v := value.(type) {
	case int64, int, float64:
		return apiwrite.Float(v), true
	case string:
		if _, err := strconv.ParseFloat(v, 64); err == nil {
			return apiwrite.Float(v), true
		}
	}
	return 0, false
}

// parseSummary is SentinelMetricsClient::parseSummary().
func parseSummary(json *apiwrite.Map) (*apiwrite.Map, error) {
	disk, err := rootMount(json.Get("disk"))
	if err != nil {
		return nil, err
	}
	float := func(group, field string) any {
		values, _ := json.Get(group).(*apiwrite.Map)
		if value := values.Get(field); value != nil {
			return apiwrite.Float(value)
		}
		return nil
	}
	integer := func(group, field string) any {
		values, _ := json.Get(group).(*apiwrite.Map)
		if value := values.Get(field); value != nil {
			return apiwrite.Int(value)
		}
		return nil
	}
	return apiwrite.M(
		"online", true, "cpu", float("cpu", "percent"),
		"memUsed", integer("memory", "used"), "memTotal", integer("memory", "total"),
		"diskUsed", disk[0], "diskTotal", disk[1], "diskPercent", disk[2],
		"load1", float("load", "load1"), "load15", float("load", "load15"),
		"netRx", float("network", "rxBytesPerSec"), "netTx", float("network", "txBytesPerSec"),
	), nil
}

// rootMount gives the used and total bytes and the percentage of the disk that holds the data of Coolify.
func rootMount(value any) ([3]any, error) {
	if value == nil {
		return [3]any{}, nil
	}
	list, ok := items(value)
	if !ok {
		return [3]any{}, errMalformed
	}
	var disks []*apiwrite.Map
	var mounts []string
	named := false
	for _, item := range list {
		disk, ok := item.(*apiwrite.Map)
		if !ok {
			return [3]any{}, errMalformed
		}
		disks = append(disks, disk)
		if disk.Has("mount") {
			named = true
			if mount := apiwrite.String(disk.Get("mount")); !slices.Contains(mounts, mount) {
				mounts = append(mounts, mount)
			}
		}
	}
	var root *apiwrite.Map
	if !named {
		if len(disks) > 0 {
			root = disks[0]
		}
	} else {
		name, found := "", false
		for _, mount := range []string{"/", "/app/db", "/data/coolify", "/data"} {
			if slices.Contains(mounts, mount) {
				name, found = mount, true
				break
			}
		}
		if !found && len(mounts) == 1 {
			name, found = mounts[0], true
		}
		for _, disk := range disks {
			// Without a root mount PHP looks for null, which is a disk without a mount.
			if found && disk.Has("mount") && apiwrite.String(disk.Get("mount")) == name || !found && disk.Get("mount") == nil {
				root = disk
				break
			}
		}
	}
	if root == nil {
		return [3]any{}, nil
	}
	return [3]any{apiwrite.Int(root.Get("used")), apiwrite.Int(root.Get("total")), apiwrite.Float(root.Get("usedPercent"))}, nil
}

// parseHostUsage is SentinelMetricsClient::parseHostUsage().
func parseHostUsage(json *apiwrite.Map) *apiwrite.Map {
	value := func(from *apiwrite.Map, field string) any {
		if n, ok := number(from.Get(field)); ok {
			return n
		}
		return nil
	}
	series := func(group, average, maximum string) (any, any) {
		values, _ := json.Get(group).(*apiwrite.Map)
		if samples, _ := number(values.Get("samples")); samples <= 0 {
			return nil, nil
		}
		return value(values, average), value(values, maximum)
	}
	cpuAvg, cpuMax := series("cpu", "avg_percent", "max_percent")
	memAvg, memMax := series("memory", "avg_used_percent", "max_used_percent")
	var window, count any
	if n, _ := number(json.Get("window_seconds")); n > 0 {
		window = int64(n)
	}
	if n, _ := number(json.Get("cpu_count")); n >= 1 {
		count = int64(n)
	}
	return apiwrite.M("windowSeconds", window, "cpuCount", count, "cpuAvg", cpuAvg, "cpuMax", cpuMax, "memAvg", memAvg, "memMax", memMax)
}
