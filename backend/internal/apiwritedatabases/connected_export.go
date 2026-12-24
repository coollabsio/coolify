package apiwritedatabases

import (
	"strings"

	"app/internal/apiwrite"
)

// DeleteBlocker is DeleteResource::blocker(): why a database cannot be deleted, or "".
func DeleteBlocker(u *apiwrite.Unit, database *apiwrite.Record, team int64) (string, error) {
	if database.Model.Type != "standalone_sqlite" {
		return "", nil
	}
	call := &apiwrite.Call{Unit: u}
	call.P.TeamID = team
	names, connected, err := connectedApplications(call, &apiwrite.Resource{Record: database})
	if err != nil || !connected {
		return "", err
	}
	return "This database volume is mounted by " + strings.Join(names, ", ") + ". Remove those mounts before deleting the database.", nil
}
