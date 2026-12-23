package apiservers

import (
	"context"
	"strconv"
	"strings"
	"time"

	"app/internal/access"
)

// The Laravel Redis store serializes strings but leaves numbers unwrapped.
// Accept only a length-checked string. Other PHP types are never interpreted.
func cacheString(v any) any {
	raw, ok := v.(string)
	if !ok || !strings.HasPrefix(raw, "s:") {
		return nil
	}
	count, body, ok := strings.Cut(raw[2:], ":\"")
	if !ok {
		return nil
	}
	body, ok = strings.CutSuffix(body, "\";")
	if !ok || strconv.Itoa(len(body)) != count {
		return nil
	}
	return body
}

func scannerState(ctx context.Context, effects *access.Effects, id int64, out object) error {
	for _, key := range []string{"scanner_state", "scanner_built_at", "scanner_failed_step", "scanner_disk_used_bytes"} {
		out[key] = nil
	}
	if effects == nil || effects.Redis == nil {
		return nil
	}
	key := effects.Prefix + "image-scan-prepare:" + strconv.FormatInt(id, 10)
	values, err := effects.Redis.MGet(ctx, key, key+":built-at", key+":failed-step", key+":disk-used").Result()
	if err != nil {
		return err
	}
	out["scanner_state"] = cacheString(values[0])
	out["scanner_failed_step"] = cacheString(values[2])
	if raw, ok := cacheString(values[1]).(string); ok {
		stamp, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return err
		}
		out["scanner_built_at"] = stamp.Format("2006-01-02T15:04:05-07:00")
	}
	if raw, ok := values[3].(string); ok {
		if count, err := strconv.ParseInt(raw, 10, 64); err == nil {
			out["scanner_disk_used_bytes"] = count
		}
	}
	return nil
}
