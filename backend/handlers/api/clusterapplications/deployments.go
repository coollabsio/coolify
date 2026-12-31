package clusterapplications

import (
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/deployqueue"
	"app/internal/nodelink"
	"app/internal/phpvalue"
	"app/models"
)

// newest is how many rows the lists give.
const newest = "id DESC LIMIT 50"

// Deployments lists the latest deployments of a cluster application, newest first. A build that never reached a server has no deployment:
// Builds lists it.
func Deployments(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Read)
	if err != nil {
		return nil, err
	}
	operations, err := models.List[models.NodeOperation](c.Ctx, newest, "node_workload_id=$1 AND command_type='workload.deploy.v1'", found.ID)
	if err != nil {
		return nil, err
	}
	var nodeIDs, revisionIDs []int64
	for _, operation := range operations {
		nodeIDs = append(nodeIDs, operation.NodeID)
		if operation.NodeWorkloadRevisionID != nil {
			revisionIDs = append(revisionIDs, *operation.NodeWorkloadRevisionID)
		}
	}
	nodes, err := models.Related[models.Node](c.Ctx, nodeIDs)
	if err != nil {
		return nil, err
	}
	revisions, err := models.Related[models.NodeWorkloadRevision](c.Ctx, revisionIDs)
	if err != nil {
		return nil, err
	}
	builds, err := models.RelatedMany[models.NodeBuild](c.Ctx, "id DESC", "node_workload_revision_id", revisionIDs)
	if err != nil {
		return nil, err
	}
	list := []any{}
	for _, operation := range operations {
		var revisionUUID, image, buildUUID, commit any
		if id := operation.NodeWorkloadRevisionID; id != nil && revisions[*id] != nil {
			revisionUUID, image = revisions[*id].UUID, revisions[*id].Image
			if made := builds[*id]; len(made) > 0 {
				buildUUID, commit = made[0].UUID, made[0].CommitSha
			}
		}
		list = append(list, apiwrite.M("uuid", operation.UUID, "status", operation.Status, "error", operation.Error, "server", serverName(nodes, &operation.NodeID),
			"revision_uuid", revisionUUID, "image", image, "build_uuid", buildUUID, "commit_sha", commit,
			"created_at", models.JSONTime(operation.CreatedAt), "finished_at", models.JSONTime(operation.CompletedAt)))
	}
	return apiwrite.JSON(200, list)
}

// Builds lists the latest builds of a cluster application, newest first, without their logs.
func Builds(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Read)
	if err != nil {
		return nil, err
	}
	builds, err := models.List[models.NodeBuild](c.Ctx, newest, "node_workload_id=$1", found.ID)
	if err != nil {
		return nil, err
	}
	list := []any{}
	for _, build := range builds {
		row, err := buildRow(c, build)
		if err != nil {
			return nil, err
		}
		list = append(list, row)
	}
	return apiwrite.JSON(200, list)
}

// Build gives one build. Its log needs the ability read:sensitive, as the log of a deployment on a server.
func Build(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Read)
	if err != nil {
		return nil, err
	}
	build, err := models.First[models.NodeBuild](c.Ctx, "", "uuid=$1 AND node_workload_id=$2", c.Param("build_uuid"), found.ID)
	if err != nil {
		return nil, err
	}
	if build == nil {
		return nil, apiwrite.NotFound("Build")
	}
	row, err := buildRow(c, build)
	if err != nil {
		return nil, err
	}
	if sensitive, err := canReadSecrets(c, found.ID); err != nil {
		return nil, err
	} else if sensitive {
		stored, err := models.List[models.NodeBuildLogLine](c.Ctx, "id", "node_build_id=$1", build.ID)
		if err != nil {
			return nil, err
		}
		lines := []any{}
		for _, line := range stored {
			lines = append(lines, apiwrite.M("timestamp", models.JSONTime(&line.LoggedAt), "output", line.Line))
		}
		row.Set("logs", lines)
	}
	return apiwrite.JSON(200, row)
}

func buildRow(c *apiwrite.Call, build *models.NodeBuild) (*apiwrite.Map, error) {
	var server, deployment any
	if build.NodeID != nil {
		node, err := models.Find[models.Node](c.Ctx, *build.NodeID)
		if err != nil {
			return nil, err
		}
		if node != nil {
			server = node.Name
		}
	}
	if build.NodeWorkloadRevisionID != nil {
		operation, err := models.First[models.NodeOperation](c.Ctx, "id DESC",
			"node_workload_id=$1 AND command_type='workload.deploy.v1' AND node_workload_revision_id=$2", build.NodeWorkloadID, *build.NodeWorkloadRevisionID)
		if err != nil {
			return nil, err
		}
		if operation != nil {
			deployment = operation.UUID
		}
	}
	return apiwrite.M("uuid", build.UUID, "status", build.Status, "is_waiting", build.IsWaiting, "error", build.Error, "server", server,
		"git_branch", build.GitBranch, "commit_sha", build.CommitSha, "image", build.Image, "is_webhook", build.IsWebhook, "deployment_uuid", deployment,
		"created_at", models.JSONTime(build.CreatedAt), "started_at", models.JSONTime(build.StartedAt), "finished_at", models.JSONTime(build.FinishedAt)), nil
}

func serverName(nodes map[int64]*models.Node, id *int64) any {
	if id == nil || nodes[*id] == nil {
		return nil
	}
	return nodes[*id].Name
}

// Deployment is GET /deployments/{uuid} for a deployment or a build of a cluster application, in the fields and states of a deployment on
// a server. So a client that follows a deployment works with both.
func Deployment(c *apiwrite.Call) (*apiwrite.Response, error) {
	missing := apiwrite.NotFound("Deployment")
	if ok, err := nodelink.InUse(c.Ctx); err != nil {
		return nil, err
	} else if !ok {
		return nil, missing
	}
	operation, err := models.FirstOwned[models.NodeOperation](c.Ctx, c.P.TeamID, "",
		"uuid=$2 AND command_type='workload.deploy.v1' AND node_workload_id IS NOT NULL", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	var build *models.NodeBuild
	var workloadID int64
	if operation != nil {
		workloadID = *operation.NodeWorkloadID
		if operation.NodeWorkloadRevisionID != nil {
			build, err = models.First[models.NodeBuild](c.Ctx, "id DESC", "node_workload_revision_id=$1 AND node_workload_id=$2", *operation.NodeWorkloadRevisionID, workloadID)
		}
	} else if build, err = models.FirstOwned[models.NodeBuild](c.Ctx, c.P.TeamID, "", "uuid=$2", c.Param("uuid")); build != nil {
		workloadID = build.NodeWorkloadID
	}
	if err != nil {
		return nil, err
	}
	workload, err := models.FirstOwned[models.NodeWorkload](c.Ctx, c.P.TeamID, "", "id=$2", workloadID)
	if err != nil {
		return nil, err
	}
	if workload == nil {
		return nil, missing
	}
	if visible, err := clusternode.AllowsWorkload(c.Ctx, c.P, clusternode.Read, workload.ID); err != nil {
		return nil, err
	} else if !visible {
		return nil, missing
	}
	uuid, status, reason, node, commit := "", "", (*string)(nil), (*int64)(nil), "HEAD"
	created, started, finished := (any)(nil), (any)(nil), (any)(nil)
	if build != nil {
		commit = phpvalue.OrEmpty(build.CommitSha)
	}
	if operation != nil {
		uuid, status, reason, node = operation.UUID, operation.Status, operation.Error, &operation.NodeID
		created, started, finished = models.JSONTime(operation.CreatedAt), models.JSONTime(operation.StartedAt), models.JSONTime(operation.CompletedAt)
	} else {
		uuid, status, reason, node = build.UUID, build.Status, build.Error, build.NodeID
		created, started, finished = models.JSONTime(build.CreatedAt), models.JSONTime(build.StartedAt), models.JSONTime(build.FinishedAt)
	}
	nodes := map[int64]*models.Node{}
	if node != nil {
		if nodes, err = models.Related[models.Node](c.Ctx, []int64{*node}); err != nil {
			return nil, err
		}
	}
	kind := "cluster-application"
	if workload.DatabaseType != nil {
		kind = "cluster-database"
	}
	return apiwrite.JSON(200, apiwrite.M("deployment_uuid", uuid, "status", serverStatus(status), "error", reason, "resource_type", kind,
		"resource_uuid", workload.UUID, "application_name", workload.Name, "server_name", serverName(nodes, node), "commit", commit,
		"created_at", created, "deploy_started_at", started, "finished_at", finished))
}

// serverStatus is the state of a build or an operation in the words of a deployment on a server.
func serverStatus(status string) string {
	switch status {
	case clusternode.Queued, clusternode.Dispatched:
		return deployqueue.Queued
	case clusternode.Running, clusternode.Verifying, clusternode.Uncertain:
		return deployqueue.InProgress
	case clusternode.Succeeded:
		return deployqueue.Finished
	case clusternode.Cancelled:
		return deployqueue.Cancelled
	}
	return deployqueue.Failed
}
