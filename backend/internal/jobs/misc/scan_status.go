package misc

import (
	"context"
	"encoding/json"

	"app/internal/apivulnerabilities"
	"app/internal/apiwrite"
	"app/internal/live"
)

func init() {
	live.Register("RefreshImageScanSummariesJob", refreshImageScanSummariesJob, live.Options{Tries: 1})
}

func refreshImageScanSummariesJob(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		TeamID   int64  `json:"teamId"`
		ServerID *int64 `json:"serverId"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error { return apivulnerabilities.RefreshTeam(u, args.TeamID, args.ServerID) })
}
