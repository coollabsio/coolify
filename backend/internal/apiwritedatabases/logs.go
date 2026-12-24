package apiwritedatabases

import (
	"encoding/json"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/containerlogs"
	"app/internal/databaseops"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/stopping"
)

// Logs is logs_by_uuid(). It has no policy check: Find already hides the
// databases that the token cannot see.
func Logs(c *apiwrite.Call) (*apiwrite.Response, error) {
	database, err := c.Find("database", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	id, err := databaseops.ServerID(c.Unit, database.Record)
	if err != nil {
		return nil, err
	}
	server, err := serverstate.Load(c.Ctx, c.Tx, id)
	if err != nil {
		return nil, err
	}
	c.SlowReply(2 * time.Minute)
	if err := c.Commit(); err != nil {
		return nil, err
	}
	container := ""
	if !server.IsSwarm() {
		out, err := c.Remote.Run(c.Ctx, server.Server, stopping.OwnerCommands("database", database.UUID(), nil, nil, "{{json .}}"), remote.Opts{})
		if err != nil {
			return nil, err
		}
		container = firstContainer(out.Text)
	}
	if container == "" {
		return nil, apiwrite.FailMessage(400, "Database is not running.")
	}
	options, err := containerlogs.Parse(c)
	if err != nil {
		return nil, err
	}
	logs, err := containerlogs.Read(c.Ctx, c.DB, c.Remote, server, container, options, database.Record, false)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, apiwrite.M("logs", logs))
}

// firstContainer reads the ID in the first line of docker ps. PHP drops the
// whole list when one line is not JSON.
func firstContainer(output string) string {
	first := ""
	for line := range strings.SplitSeq(output, "\n") {
		if line == "" || line == "0" {
			continue
		}
		var container struct{ ID string }
		if json.Unmarshal([]byte(line), &container) != nil {
			return ""
		}
		if first == "" {
			first = container.ID
		}
	}
	return first
}
