package clusterapplications

import (
	"errors"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodescale"
	"app/internal/workload"
	"app/models"
)

func stringsOf(value any) []string {
	out := []string{}
	switch list := value.(type) {
	case []any:
		for _, item := range list {
			out = append(out, apiwrite.String(item))
		}
	case []string:
		out = append(out, list...)
	}
	return out
}

func replicaActionError(err error) error {
	if invalid, ok := errors.AsType[*workload.Invalid](err); ok {
		return apiwrite.Invalid(invalid.Errors)
	}
	return answer(err)
}

// UpdateServiceReplicas is ClusterStacksController::updateServiceReplicas(): PATCH
// /cluster-stacks/{uuid}/services/{service}. A change needs the write and deploy abilities and the
// update and deploy access on the service.
func UpdateServiceReplicas(c *apiwrite.Call) (*apiwrite.Response, error) {
	stack, err := models.FirstOwned[models.NodeStack](c.Ctx, c.P.TeamID, "", "uuid=$2", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if stack == nil {
		return nil, apiwrite.FailMessage(404, "Cluster stack service not found.")
	}
	service := c.Param("service")
	found, err := models.First[models.NodeWorkload](c.Ctx, "", "node_stack_id=$1 AND stack_service=$2", stack.ID, service)
	if err != nil {
		return nil, err
	}
	if found == nil {
		return nil, apiwrite.FailMessage(404, "Cluster stack service not found.")
	}
	if visible, err := clusternode.AllowsWorkload(c.Ctx, c.P, clusternode.Read, found.ID); err != nil {
		return nil, err
	} else if !visible {
		return nil, apiwrite.FailMessage(404, "Cluster stack service not found.")
	}
	if allowed, err := clusternode.AllowsWorkload(c.Ctx, c.P, clusternode.Write, found.ID); err != nil {
		return nil, err
	} else if !allowed {
		return nil, apiwrite.Denied("")
	}
	if allowed, err := clusternode.AllowsWorkload(c.Ctx, c.P, clusternode.Deploy, found.ID); err != nil {
		return nil, err
	} else if !allowed {
		return nil, apiwrite.Denied("")
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	if err := validate(in, []string{"replicas", "selected_server_uuids"},
		apiwrite.F("replicas", "integer|min:1|max:50"),
		apiwrite.F("selected_server_uuids", "array"),
		apiwrite.F("selected_server_uuids.*", "string"),
	); err != nil {
		return nil, err
	}
	replicas := found.Replicas
	if in.Has("replicas") {
		replicas = apiwrite.Int(in.Get("replicas"))
	}
	selected := []string{}
	replaceSelection := in.Has("selected_server_uuids")
	if replaceSelection {
		selected = stringsOf(in.Get("selected_server_uuids"))
	}
	return scaleResponse(c, found, replicas, selected, replaceSelection)
}

// ApplyApplicationReplicas saves the replicas and selected_server_uuids fields of PATCH
// /cluster-applications/{uuid}. It checks the deploy ability when the request names them, commits
// the open transaction, scales, and returns the refreshed workload. The caller authorizes update.
func ApplyApplicationReplicas(c *apiwrite.Call, in apiwrite.Input, found *models.NodeWorkload) (*models.NodeWorkload, error) {
	if !in.Has("replicas") && !in.Has("selected_server_uuids") {
		return found, nil
	}
	if !c.P.HasAbility("deploy") {
		return nil, apiwrite.FailMessage(403, "Missing required permissions: deploy")
	}
	changedReplicas := in.Has("replicas") && apiwrite.Int(in.Get("replicas")) != found.Replicas
	if !changedReplicas && !in.Has("selected_server_uuids") {
		return found, nil
	}
	if allowed, err := clusternode.AllowsWorkload(c.Ctx, c.P, clusternode.Deploy, found.ID); err != nil {
		return nil, err
	} else if !allowed {
		return nil, apiwrite.Denied("")
	}
	replicas := found.Replicas
	if in.Has("replicas") {
		replicas = apiwrite.Int(in.Get("replicas"))
	}
	replaceSelection := in.Has("selected_server_uuids")
	selected := []string{}
	if replaceSelection {
		selected = stringsOf(in.Get("selected_server_uuids"))
	}
	c.SlowReply(slowTime)
	if err := c.Commit(); err != nil {
		return nil, err
	}
	if _, err := nodescale.Scale(c.Ctx, c.Acting(), found.ID, replicas, &c.P.UserID, c.P, selected, replaceSelection, false); err != nil {
		return nil, replicaActionError(err)
	}
	refreshed, err := models.First[models.NodeWorkload](c.Ctx, "", "id=$1", found.ID)
	if err != nil {
		return nil, err
	}
	if refreshed == nil {
		return nil, apiwrite.NotFound("Cluster application")
	}
	return refreshed, nil
}

func scaleResponse(c *apiwrite.Call, found *models.NodeWorkload, replicas int64, selected []string, replaceSelection bool) (*apiwrite.Response, error) {
	c.SlowReply(slowTime)
	if err := c.Commit(); err != nil {
		return nil, err
	}
	if _, err := nodescale.Scale(c.Ctx, c.Acting(), found.ID, replicas, &c.P.UserID, c.P, selected, replaceSelection, false); err != nil {
		return nil, replicaActionError(err)
	}
	refreshed, err := models.First[models.NodeWorkload](c.Ctx, "", "id=$1", found.ID)
	if err != nil {
		return nil, err
	}
	if refreshed == nil {
		return nil, apiwrite.FailMessage(404, "Cluster stack service not found.")
	}
	list, err := present(c, []*models.NodeWorkload{refreshed})
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, list[0])
}
