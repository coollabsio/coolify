package clusterapplications

import (
	"fmt"
	"regexp"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/workload"
	"app/models"
)

const maxLines = 10000

// cutNotice is what workload.Logs adds to logs that are not complete. The API has the field "truncated" for it.
var cutNotice = regexp.MustCompile(`(?:\n\n\[\.\.\. Output truncated (?:by Sentinel|at \d+MB limit) \.\.\.\])+$`)

// Logs gives the last lines of the container on one server. The route needs read:sensitive, and the user write access on the
// application, because logs can have secrets.
func Logs(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Write, "true")
	if err != nil {
		return nil, err
	}
	query, err := c.Query()
	if err != nil {
		return nil, err
	}
	lines, instance := int64(100), int64(1)
	if query.Has("lines") {
		lines = apiwrite.Int(query.Get("lines"))
	}
	if query.Has("instance") {
		instance = max(1, apiwrite.Int(query.Get("instance")))
	}
	type server struct {
		ID int64 `db:"id"`
	}
	servers, err := models.Select[server](c.Ctx, `SELECT n.id FROM node_workload_nodes x JOIN nodes n ON n.id = x.node_id
WHERE x.node_workload_id = $1 AND x.instance = $2 AND ($3 = '' OR n.uuid = $4) ORDER BY n.id`, found.ID, instance, query.Text("server_uuid"), query.Text("server_uuid"))
	if err != nil {
		return nil, err
	}
	if len(servers) == 0 {
		return nil, apiwrite.NotFound("Server")
	}
	if lines < 1 || lines > maxLines {
		return nil, apiwrite.FailMessage(400, fmt.Sprintf("The number of log lines must be between 1 and %d.", maxLines))
	}
	container, err := workload.CurrentContainer(c.Ctx, found, servers[0].ID, instance)
	if err != nil {
		return nil, err
	}
	if container == nil {
		return nil, apiwrite.FailMessage(400, "The application has no container on this server.")
	}
	if err := c.Commit(); err != nil {
		return nil, err
	}
	logs, err := workload.Logs(c.Ctx, c.Acting(), clusternode.Link(), found.ID, container.UUID, workload.LogOptions{Lines: lines, Timestamps: true, Export: true})
	if err != nil {
		return nil, answer(err)
	}
	complete := cutNotice.ReplaceAllString(logs, "")
	return apiwrite.JSON(200, apiwrite.M("logs", complete, "truncated", complete != logs))
}
