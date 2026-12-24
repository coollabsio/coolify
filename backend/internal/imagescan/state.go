package imagescan

import (
	"context"

	"app/internal/apivulnerabilities"
	"app/internal/apiwrite"
	"app/internal/phpserialize"
	"app/internal/remote"
)

// Stage is the stage of the scan of an owner that runs or waits now.
func Stage(ctx context.Context, values remote.RedisCache, o *apivulnerabilities.Owner) (stage string, running bool, err error) {
	state, err := values.GetValue(ctx, progressKey(o))
	if err != nil || state == nil || state.Kind() != phpserialize.Array {
		return "", false, err
	}
	stage, _ = state.Get("stage").Str()
	return stage, true, nil
}

// LastError is the error of the last scan of an owner. The code is "" without one.
func LastError(ctx context.Context, values remote.RedisCache, o *apivulnerabilities.Owner) (code string, details *apiwrite.Map, err error) {
	details = apiwrite.M()
	stored, err := values.GetValue(ctx, ErrorKey(o))
	if err != nil || stored == nil {
		return "", details, err
	}
	code, _ = stored.Get("code").Str()
	for _, item := range stored.Get("context").Items() {
		if text, isText := item.Value.Str(); isText {
			details.Set(item.Key.String(), text)
		} else if number, isNumber := item.Value.Integer(); isNumber {
			details.Set(item.Key.String(), number)
		}
	}
	return code, details, nil
}

// CheckQueued tells whether the version check of a scan waits or runs.
func CheckQueued(ctx context.Context, values remote.RedisCache, scan int64) (bool, error) {
	state, err := values.GetValue(ctx, queuedCheckKey(scan))
	return state != nil && state.Kind() != phpserialize.Null, err
}
