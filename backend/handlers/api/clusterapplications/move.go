package clusterapplications

import (
	"errors"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodemove"
	"app/internal/workload"
	"app/models"
)

// Move queues a move of a cluster application or database to another server of its cluster
// (decision 0014). With volumes, Coolify copies the data first and stops the resource only for
// the final copy. A move from an offline server is possible only without volume data.
func Move(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := findAny(c, clusternode.Read)
	if err != nil {
		return nil, err
	}
	if found.PreviewOfID != nil {
		return nil, apiwrite.FailMessage(404, "Cluster application not found.")
	}
	if allowed, err := clusternode.AllowsWorkload(c.Ctx, c.P, clusternode.Write, found.ID); err != nil {
		return nil, err
	} else if !allowed {
		return nil, apiwrite.Denied("")
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	if err := validate(in, []string{"source_server_uuid", "target_server_uuid"},
		apiwrite.F("source_server_uuid", "string|nullable"), apiwrite.F("target_server_uuid", "required|string")); err != nil {
		return nil, err
	}

	// The source server is the first server of the resource, or the named one.
	nodes, err := models.List[models.Node](c.Ctx, "id",
		"id IN (SELECT node_id FROM node_workload_nodes WHERE node_workload_id=$1)", found.ID)
	if err != nil {
		return nil, err
	}
	sourceUUID := strings.TrimSpace(in.Text("source_server_uuid"))
	var source *models.Node
	for _, node := range nodes {
		if sourceUUID == "" || node.UUID == sourceUUID {
			source = node
			break
		}
	}
	if source == nil || source.NodeClusterID == nil {
		return nil, apiwrite.FailMessage(404, "Not found.")
	}

	target, err := models.First[models.Node](c.Ctx, "",
		"uuid=$1 AND team_id=$2 AND node_cluster_id=$3", in.Text("target_server_uuid"), found.TeamID, *source.NodeClusterID)
	if err != nil {
		return nil, err
	}
	if target != nil {
		runs, err := models.Exists[models.NodeWorkload](c.Ctx,
			"id=$1 AND id IN (SELECT node_workload_id FROM node_workload_nodes WHERE node_id=$2)", found.ID, target.ID)
		if err != nil {
			return nil, err
		}
		if runs {
			target = nil
		}
	}
	if target == nil {
		return nil, apiwrite.FailMessage(404, "Not found.")
	}
	allowed, err := clusternode.PlaceResource(c.Ctx, c.P, target.ID)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, apiwrite.Denied("You need write access on the whole team, or on a resource that already runs on this server, to place resources on it.")
	}

	result, err := nodemove.Create(c.Ctx, c.Acting(), nodemove.Request{
		WorkloadID: found.ID, SourceID: &source.ID, TargetID: &target.ID,
		RequesterID: &c.P.UserID, KeepVolumes: true,
	})
	if err != nil {
		var refusal *workload.Refusal
		if errors.As(err, &refusal) {
			return nil, apiwrite.FailMessage(400, refusal.Message)
		}
		return nil, err
	}
	kind := "application"
	if workload.IsDatabase(found) {
		kind = "database"
	}
	message := "Move to " + result.Target.Name + " queued."
	if result.Recovery {
		message = "Recovery move queued. The " + kind + " starts on " + result.Target.Name + ". Its old container on " +
			result.Source.Name + " is removed when that server comes back."
	}
	group := result.Group
	if group == nil {
		group = []string{}
	}
	return apiwrite.JSON(200, apiwrite.M(
		"message", message,
		"move_uuid", result.Operation.UUID,
		"recovery", result.Recovery,
		"moves_too", group,
	))
}
