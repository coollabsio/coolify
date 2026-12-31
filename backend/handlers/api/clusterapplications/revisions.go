package clusterapplications

import (
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodebuild"
	"app/internal/workload"
	"app/models"
)

// Revisions lists the latest revisions of a cluster application, newest first, without environment variables or secrets.
func Revisions(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Read, isApplication)
	if err != nil {
		return nil, err
	}
	revisions, err := models.List[models.NodeWorkloadRevision](c.Ctx, "id DESC LIMIT 50", "node_workload_id=$1", found.ID)
	if err != nil {
		return nil, err
	}
	if len(revisions) == 0 {
		return apiwrite.JSON(200, []any{})
	}
	ids := make([]int64, len(revisions))
	for i, revision := range revisions {
		ids[i] = revision.ID
	}
	builds, err := models.RelatedMany[models.NodeBuild](c.Ctx, "id DESC", "node_workload_revision_id", ids)
	if err != nil {
		return nil, err
	}
	deployments, err := models.List[models.NodeOperation](c.Ctx, "id DESC",
		"command_type='workload.deploy.v1' AND node_workload_revision_id=ANY($1)", ids)
	if err != nil {
		return nil, err
	}
	byRevision := map[int64][]*models.NodeOperation{}
	nodeIDs := []int64{}
	for _, operation := range deployments {
		if operation.NodeWorkloadRevisionID == nil {
			continue
		}
		byRevision[*operation.NodeWorkloadRevisionID] = append(byRevision[*operation.NodeWorkloadRevisionID], operation)
		nodeIDs = append(nodeIDs, operation.NodeID)
	}
	nodes, err := models.Related[models.Node](c.Ctx, nodeIDs)
	if err != nil {
		return nil, err
	}
	var currentImage *string
	if len(revisions) > 0 {
		currentImage = revisions[0].Image
	}
	list := []any{}
	for i, revision := range revisions {
		var commitSha any
		if builds := builds[revision.ID]; len(builds) > 0 {
			commitSha = builds[0].CommitSha
		}
		operations := byRevision[revision.ID]
		var last any
		succeeded := false
		for _, operation := range operations {
			if operation.Status == clusternode.Succeeded {
				succeeded = true
			}
		}
		if len(operations) > 0 {
			operation := operations[0]
			var server any
			if node := nodes[operation.NodeID]; node != nil {
				server = node.Name
			}
			last = apiwrite.M("uuid", operation.UUID, "status", operation.Status, "server", server,
				"finished_at", models.JSONTime(operation.CompletedAt))
		}
		canRollBack := !workload.IsDatabase(found) && differentImage(revision.Image, currentImage) && succeeded
		list = append(list, apiwrite.M(
			"uuid", revision.UUID, "image", revision.Image, "commit_sha", commitSha,
			"created_at", models.JSONTime(revision.CreatedAt), "current", i == 0,
			"last_deployment", last, "can_roll_back", canRollBack,
		))
	}
	return apiwrite.JSON(200, list)
}

func differentImage(a, b *string) bool {
	if a == nil || b == nil {
		return a != b
	}
	return *a != *b
}

// Rollback rolls a cluster application back to the image of an earlier revision or deployment.
func Rollback(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Deploy, isApplication)
	if err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	errs := in.Validate(apiwrite.APIMessages(nil),
		apiwrite.F("revision_uuid", "required_without:deployment_uuid", "string"),
		apiwrite.F("deployment_uuid", "required_without:revision_uuid", "string"),
	).Extra(in, "revision_uuid", "deployment_uuid")
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	var deployment *models.NodeOperation
	if in.Filled("deployment_uuid") {
		if deployment, err = models.First[models.NodeOperation](c.Ctx, "",
			"node_workload_id=$1 AND command_type='workload.deploy.v1' AND uuid=$2",
			found.ID, in.Text("deployment_uuid")); err != nil {
			return nil, err
		}
		if deployment == nil {
			return nil, apiwrite.FailMessage(404, "Deployment not found.")
		}
	}
	var revision *models.NodeWorkloadRevision
	if deployment != nil && deployment.NodeWorkloadRevisionID != nil {
		if revision, err = models.First[models.NodeWorkloadRevision](c.Ctx, "", "id=$1", *deployment.NodeWorkloadRevisionID); err != nil {
			return nil, err
		}
	}
	if revision == nil {
		if revision, err = models.First[models.NodeWorkloadRevision](c.Ctx, "",
			"node_workload_id=$1 AND uuid=$2", found.ID, in.Text("revision_uuid")); err != nil {
			return nil, err
		}
	}
	if revision == nil || deployment != nil && in.Filled("revision_uuid") && revision.UUID != in.Text("revision_uuid") {
		return nil, apiwrite.FailMessage(404, "Revision not found.")
	}
	var deploymentID *int64
	if deployment != nil {
		deploymentID = &deployment.ID
	}
	c.SlowReply(slowTime)
	if err := c.Commit(); err != nil {
		return nil, err
	}
	deployed, err := nodebuild.Rollback(c.Ctx, c.Acting(), found.ID, revision.ID, deploymentID, c.P, &c.P.UserID)
	if err != nil {
		return nil, answer(err)
	}
	var deploymentUUID, buildUUID any
	if deployed.Build != nil {
		buildUUID = deployed.Build.UUID
	}
	if deployed.Deployment != nil && !deployed.Deployment.Queued && deployed.Deployment.Operation != nil {
		deploymentUUID = deployed.Deployment.Operation.UUID
	}
	if err := c.Audit("api.deployment.rollback", apiwrite.M(
		"resource_type", "cluster-application", "workload_uuid", found.UUID, "workload_name", found.Name,
		"revision_uuid", revision.UUID, "deployment_uuid", deploymentUUID, "build_uuid", buildUUID,
	)); err != nil {
		return nil, err
	}
	message := "Application " + found.Name + " rollback queued."
	switch {
	case buildUUID != nil:
		message = "No server keeps the image anymore. Application " + found.Name + " builds it again and then deploys."
	case deployed.Deployment != nil && deployed.Deployment.Queued:
		message += " It starts after the running operation."
	}
	return apiwrite.JSON(200, apiwrite.M("message", message, "deployment_uuid", deploymentUUID, "build_uuid", buildUUID))
}
