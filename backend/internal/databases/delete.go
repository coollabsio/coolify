package databases

import (
	"strings"

	"app/internal/apiwrite"
)

// DeleteBlocker is DeleteResource::blocker(): why a database cannot be deleted, or "". See ConnectedApplications for visible.
func DeleteBlocker(u *apiwrite.Unit, database *apiwrite.Record, team int64, visible func(*apiwrite.Record) (bool, error)) (string, error) {
	if database.Model.Type != "standalone_sqlite" {
		return "", nil
	}
	call := &apiwrite.Call{Unit: u}
	call.P.TeamID = team
	names, connected, err := ConnectedApplications(call, &apiwrite.Resource{Record: database}, visible)
	if err != nil || !connected {
		return "", err
	}
	return "This database volume is mounted by " + strings.Join(names, ", ") + ". Remove those mounts before deleting the database.", nil
}
