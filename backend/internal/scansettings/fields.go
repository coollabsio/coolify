package scansettings

import (
	"app/internal/apiwrite"
	"app/internal/handoff"
)

// field is a field of the form: the column that it changes and its rules.
type field struct {
	Column string
	Rules  []any
	// Kind is the only scope of a field that is not a scan rule.
	Kind string
}

var Fields = map[string]field{
	"gateMode":       {"gate_mode", []any{"in:off,on,strict"}, ""},
	"onScanError":    {"on_scan_error", []any{"in:deploy,block"}, ""},
	"countMedium":    {"count_medium", []any{"boolean"}, ""},
	"appScanEnabled": {"is_image_scan_enabled", []any{"required", "in:1,0"}, "application"},
	"buildsByTeam":   {"image_builds_by_team", []any{"nullable", "in:1,0"}, "application"},
	"scanNewServers": {"scan_images_on_new_servers", []any{"required", "in:1,0"}, "team"},
}

func RefreshTeam(u *apiwrite.Unit, team int64) {
	u.Dispatch(handoff.Job{Class: `App\Jobs\RefreshImageScanSummariesJob`, Args: handoff.Args{"teamId": team, "serverId": nil}})
}
