package nodeadmin

import (
	"math"
	"strings"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/models"
)

const gib = int64(1) << 30

// SetBuildLimits is SetNodeBuildLimits::handle(): it saves the build slots and the BuildKit limits of a server.
// Sentinel gets the limits before the next build (nodebuild). More slots can start waiting builds now.
func SetBuildLimits(u *apiwrite.Unit, node *models.Node, in apiwrite.Input) (updated *models.Node, changed bool, errs *apiwrite.Errors, err error) {
	errs = in.Validate(nil,
		apiwrite.F("concurrent_builds", "sometimes", "required", "integer", "min:1", "max:16"),
		apiwrite.F("memory_limit_gb", "sometimes", "nullable", "numeric", "min:0.25", "max:4096"),
		apiwrite.F("cpu_limit", "sometimes", "nullable", "numeric", "min:0.1", "max:1024"),
		apiwrite.F("cache_gb", "sometimes", "nullable", "integer", "min:1", "max:65536"),
	)
	if errs.Any() {
		return nil, false, errs, nil
	}

	current, err := models.Lock[models.Node](u.Ctx, node.ID)
	if err != nil {
		return nil, false, nil, err
	}
	if current == nil {
		return nil, false, nil, Refusal("The server no longer exists.")
	}

	changes := apiwrite.M()
	concurrent := current.ConcurrentBuilds
	if in.Has("concurrent_builds") {
		concurrent = apiwrite.Int(in.Get("concurrent_builds"))
		changes.Set("concurrent_builds", concurrent)
	}
	memory := current.BuildMemoryLimitBytes
	if in.Has("memory_limit_gb") {
		if value := in.Get("memory_limit_gb"); filled(value) {
			bytes := int64(math.Round(apiwrite.Float(value) * float64(gib)))
			memory = &bytes
		} else {
			memory = nil
		}
		changes.Set("build_memory_limit_bytes", memory)
	}
	cpu := current.BuildCPULimitMillis
	if in.Has("cpu_limit") {
		if value := in.Get("cpu_limit"); filled(value) {
			millis := int64(math.Round(apiwrite.Float(value) * 1000))
			cpu = &millis
		} else {
			cpu = nil
		}
		changes.Set("build_cpu_limit_millis", cpu)
	}
	cache := current.BuildCacheBytes
	if in.Has("cache_gb") {
		if value := in.Get("cache_gb"); filled(value) {
			bytes := apiwrite.Int(value) * gib
			cache = &bytes
		} else {
			cache = nil
		}
		changes.Set("build_cache_bytes", cache)
	}

	if concurrent == current.ConcurrentBuilds && pointerEqual(memory, current.BuildMemoryLimitBytes) &&
		pointerEqual(cpu, current.BuildCPULimitMillis) && pointerEqual(cache, current.BuildCacheBytes) {
		return current, false, nil, nil
	}
	if err := models.Update(u.Ctx, current, changes); err != nil {
		return nil, false, nil, err
	}
	if current.NodeClusterID != nil {
		u.Dispatch(handoff.Job{Class: `App\Jobs\ProcessNodeBuildQueueJob`})
	}
	return current, true, nil, nil
}

func filled(value any) bool {
	if value == nil {
		return false
	}
	if text, ok := value.(string); ok {
		return strings.TrimSpace(text) != ""
	}
	return true
}

func pointerEqual(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
