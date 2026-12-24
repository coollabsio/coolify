package dockerconf

import (
	"context"

	"app/internal/apivulnerabilities"
	"app/internal/apiwrite"
	"app/internal/phpserialize"
	"app/internal/remote"
)

// PutPin is ImageStartPin::put(): the next start pulls the scanned build for the image.
func PutPin(ctx context.Context, cache remote.RedisCache, class string, id int64, ref, pull string) error {
	pins, err := cache.GetValue(ctx, pinKey(class, id))
	if err != nil {
		return err
	}
	if pins == nil || pins.Kind() != phpserialize.Array {
		pins = phpserialize.List()
	}
	pins.Set(apivulnerabilities.NormalizeImage(ref), phpserialize.From(apiwrite.M("ref", ref, "pull", pull)))
	return cache.PutValue(ctx, pinKey(class, id), pins, pinTime)
}

// ForgetPins is ImageStartPin::forget().
func ForgetPins(ctx context.Context, cache remote.RedisCache, class string, id int64) error {
	return cache.Forget(ctx, pinKey(class, id))
}
