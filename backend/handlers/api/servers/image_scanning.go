package servers

import (
	"context"
	"strconv"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/remote"
	"app/models"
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

var scanLimits = []struct{ field, event string }{
	{"image_scan_memory_mb", "api.server.image_scanner_memory_changed"},
	{"image_scan_syft_timeout", "api.server.image_scanner_syft_timeout_changed"},
	{"image_scan_grype_timeout", "api.server.image_scanner_grype_timeout_changed"},
	{"image_scan_cpus", "api.server.image_scanner_cpus_changed"},
	{"image_rescan_days", "api.server.image_rescan_days_changed"},
}

// fitting is ScannerCommands::optionsUpTo(): the options that the server has the capacity for, or the smallest one.
func fitting(options []float64, capacity int64) []string {
	var out []string
	for _, option := range options {
		if capacity <= 0 || option <= float64(capacity) {
			out = append(out, strconv.FormatFloat(option, 'f', -1, 64))
		}
	}
	if out == nil {
		out = []string{strconv.FormatFloat(options[0], 'f', -1, 64)}
	}
	return out
}

func UpdateImageScanning(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, server, settings, err := open(c)
	if err != nil {
		return nil, err
	}
	metadata, _ := server.Get("server_metadata").(*apiwrite.Map)
	memory := fitting([]float64{1024, 2048, 4096, 8192}, apiwrite.Int(metadata.Get("memory_bytes"))/(1024*1024))
	cpus := fitting([]float64{0.5, 1, 2, 4}, apiwrite.Int(metadata.Get("cpus")))
	fields, limits := []string{"is_image_scan_enabled"}, []string{}
	for _, limit := range scanLimits {
		limits = append(limits, limit.field)
	}
	fields = append(fields, limits...)
	const timeouts = "in:300,600,1200,1800,3600"
	errs := in.Validate(apiwrite.APIMessages(apiwrite.Messages{
		"image_scan_memory_mb.in": "This server allows: " + strings.Join(memory, ", ") + ". A higher limit is more than the memory of the server.",
		"image_scan_cpus.in":      "This server allows: " + strings.Join(cpus, ", ") + ". A higher limit is more than the CPU count of the server.",
	}),
		apiwrite.F("is_image_scan_enabled", "required_without_all:"+strings.Join(limits, ","), "boolean"),
		apiwrite.F("image_scan_memory_mb", "integer", "in:"+strings.Join(memory, ",")),
		apiwrite.F("image_scan_syft_timeout", "integer", timeouts),
		apiwrite.F("image_scan_grype_timeout", "integer", timeouts),
		apiwrite.F("image_scan_cpus", "numeric", "in:"+strings.Join(cpus, ",")),
		apiwrite.F("image_rescan_days", "integer", "in:1,3,7,14,30,0"),
	).Extra(in, fields...)
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if in.Boolean("is_image_scan_enabled", false) {
		if err := needsDeploy(c, "Turning on image scanning gets the scanner on the server, so it needs a token with the deploy permission."); err != nil {
			return nil, err
		}
	}
	managedElsewhere := apiwrite.FailMessage(409, "This server is managed by another Coolify instance.")
	transferred := apiwrite.TransferredAway(server.Record)
	if len(changed(in, limits)) > 0 {
		if transferred {
			return nil, managedElsewhere
		}
		if err := models.Update(c.Ctx, settings, given(in, limits)); err != nil {
			return nil, err
		}
		for _, limit := range scanLimits {
			if in.Has(limit.field) {
				if err := c.Audit(limit.event, auditContext(c, server)); err != nil {
					return nil, err
				}
			}
		}
	}
	if in.Has("is_image_scan_enabled") {
		enabled := in.Boolean("is_image_scan_enabled", false)
		if enabled && transferred {
			return nil, managedElsewhere
		}
		if err := models.Update(c.Ctx, settings, apiwrite.M("is_image_scan_enabled", enabled)); err != nil {
			return nil, err
		}
		event := "api.server.image_scanning_disabled"
		if enabled {
			event = "api.server.image_scanning_enabled"
			c.Dispatch(handoff.Job{Class: `App\Jobs\PrepareImageScannerJob`, Args: handoff.Args{"server": handoff.Model("Server", server.ID())}})
		}
		if err := c.Audit(event, auditContext(c, server)); err != nil {
			return nil, err
		}
		if err := markScanner(c, server.ID(), enabled); err != nil {
			return nil, err
		}
	}
	return reply(c, server, "image-scanning")
}

// markScanner writes the state that the settings page shows. The reply reads it, so it does not wait for the commit.
func markScanner(c *apiwrite.Call, server int64, enabled bool) error {
	cache := remote.RedisCache{Values: c.Effects.Redis, Prefix: c.Effects.Prefix}
	key := "image-scan-prepare:" + strconv.FormatInt(server, 10)
	if enabled {
		return cache.Put(c.Ctx, key, "pulling", time.Hour)
	}
	for _, suffix := range []string{"", ":failed-step", ":built-at", ":disk-used"} {
		if err := cache.Forget(c.Ctx, key+suffix); err != nil {
			return err
		}
	}
	return nil
}
