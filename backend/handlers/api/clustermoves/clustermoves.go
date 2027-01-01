// Package clustermoves serves the REST API of the move of a v4 application, database, or service
// to a cluster, its status, and Move back (decision 0041).
package clustermoves

import (
	"errors"
	"net/http"
	"time"

	"app/internal/apiwrite"
	"app/internal/clustermove"
	"app/internal/clusternode"
	"app/internal/phptime"
	"app/internal/workload"
	"app/models"
)

// checkAbilities is the api.ability middleware of a route: each ability is its own middleware.
func checkAbilities(c *apiwrite.Call, abilities ...string) error {
	for _, ability := range abilities {
		if !c.P.HasAbility(ability) {
			return apiwrite.FailMessage(http.StatusForbidden, "Missing required permissions: "+ability)
		}
	}
	return nil
}

// Application is POST /applications/{uuid}/move-to-cluster.
func Application(c *apiwrite.Call) (*apiwrite.Response, error) {
	if err := checkAbilities(c, "write", "deploy", "delete"); err != nil {
		return nil, err
	}
	res, err := c.Find("application", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	return moveResource(c, res)
}

// Service is POST /services/{uuid}/move-to-cluster.
func Service(c *apiwrite.Call) (*apiwrite.Response, error) {
	if err := checkAbilities(c, "write", "deploy", "delete"); err != nil {
		return nil, err
	}
	res, err := c.Find("service", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	return moveResource(c, res)
}

// Database is POST /databases/{uuid}/move-to-cluster.
func Database(c *apiwrite.Call) (*apiwrite.Response, error) {
	if err := checkAbilities(c, "write", "deploy", "delete"); err != nil {
		return nil, err
	}
	res, err := c.Find("database", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if !clustermove.SupportsSource(res.Record) {
		return nil, apiwrite.FailMessage(http.StatusNotFound, "Database not found.")
	}
	return moveResource(c, res)
}

func moveResource(c *apiwrite.Call, res *apiwrite.Resource) (*apiwrite.Response, error) {
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	errs := in.Validate(apiwrite.APIMessages(nil),
		apiwrite.F("cluster_uuid", "required|string"),
		apiwrite.F("server_uuid", "string|nullable"),
		apiwrite.F("project_uuid", "string|nullable|required_with:environment_uuid"),
		apiwrite.F("environment_uuid", "string|nullable|required_with:project_uuid"),
		apiwrite.F("check_only", "boolean"),
	).Extra(in, "cluster_uuid", "server_uuid", "project_uuid", "environment_uuid", "check_only")
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	team := c.P.TeamID
	cluster, err := models.First[models.NodeCluster](c.Ctx, "", "team_id=$1 AND uuid=$2", team, in.Text("cluster_uuid"))
	if err != nil {
		return nil, err
	}
	if cluster == nil {
		return nil, apiwrite.FailMessage(http.StatusNotFound, "Cluster not found.")
	}
	var node *models.Node
	if in.Filled("server_uuid") {
		node, err = models.First[models.Node](c.Ctx, "", "node_cluster_id=$1 AND uuid=$2", cluster.ID, in.Text("server_uuid"))
		if err != nil {
			return nil, err
		}
		if node == nil {
			return nil, apiwrite.FailMessage(http.StatusNotFound, "Server not found in this cluster.")
		}
	}
	var environment *models.Environment
	if in.Filled("environment_uuid") {
		environment, err = models.First[models.Environment](c.Ctx, "",
			"uuid=$1 AND project_id IN (SELECT id FROM projects WHERE uuid=$2 AND team_id=$3)",
			in.Text("environment_uuid"), in.Text("project_uuid"), team)
	} else {
		environment, err = models.First[models.Environment](c.Ctx, "", "id=$1", res.Raw("environment_id"))
	}
	if err != nil {
		return nil, err
	}
	if environment == nil {
		return nil, apiwrite.FailMessage(http.StatusNotFound, "Environment not found.")
	}
	if err := c.Authorize("update", res); err != nil {
		return nil, err
	}
	if err := c.Authorize("delete", res); err != nil {
		return nil, err
	}
	requester := c.P.UserID
	if in.Boolean("check_only", false) {
		if err := clustermove.Authorize(c.Unit, res.Record, environment, node, c.P); err != nil {
			return nil, moveError(err)
		}
		reasons, err := clustermove.Check(c.Ctx, c.Unit, res.Record, cluster, node, c.P, &requester)
		if err != nil {
			return nil, err
		}
		if reasons == nil {
			reasons = []string{}
		}
		lost, err := clustermove.LostSettingsFor(c.Ctx, c.Unit, res.Record)
		if err != nil {
			return nil, err
		}
		if lost == nil {
			lost = []string{}
		}
		return apiwrite.JSON(http.StatusOK, apiwrite.M(
			"can_move", len(reasons) == 0,
			"reasons", reasons,
			"lost_settings", lost,
		))
	}
	if err := c.Commit(); err != nil {
		return nil, err
	}
	move, err := clustermove.Move(c.Ctx, c.Acting(), res.Record, cluster, environment, node, c.P, &requester)
	if err != nil {
		return nil, moveError(err)
	}
	if err := c.Commit(); err != nil {
		return nil, err
	}
	body, err := moveResponse(c, move)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(http.StatusOK, withMessage("The move started.", body))
}

// moveError maps the errors of the move action to the API responses.
func moveError(err error) error {
	if reasons, ok := errors.AsType[*clustermove.Reasons](err); ok {
		return invalidMove(reasons.Reasons)
	}
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		if refusal.Denied {
			return apiwrite.Denied(refusal.Message)
		}
		return invalidMove([]string{refusal.Message})
	}
	if invalid, ok := errors.AsType[*workload.Invalid](err); ok {
		return invalidMove([]string{invalid.Error()})
	}
	return err
}

func invalidMove(reasons []string) error {
	errs := apiwrite.NewErrors()
	for _, reason := range reasons {
		errs.Add("move", reason)
	}
	return apiwrite.Invalid(errs)
}

// Show is GET /cluster-moves/{uuid}.
func Show(c *apiwrite.Call) (*apiwrite.Response, error) {
	move, err := findMove(c)
	if err != nil || move == nil {
		return nil, err
	}
	body, err := moveResponse(c, move)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(http.StatusOK, body)
}

// MoveBack is POST /cluster-moves/{uuid}/move-back.
func MoveBack(c *apiwrite.Call) (*apiwrite.Response, error) {
	if err := checkAbilities(c, "write", "deploy"); err != nil {
		return nil, err
	}
	move, err := findMove(c)
	if err != nil || move == nil {
		return nil, err
	}
	source, err := clustermove.SourceOfMove(c.Unit, move)
	if err != nil {
		return nil, err
	}
	if source != nil && source.Raw("deleted_at") == nil {
		if kind, ok := clustermove.KindOfClass(source.Model.Class); ok {
			if rec, findErr := c.Find(kind, source.UUID()); findErr == nil && rec != nil {
				if err := c.Authorize("update", rec); err != nil {
					return nil, err
				}
			}
		}
	}
	if err := c.Commit(); err != nil {
		return nil, err
	}
	requester := c.P.UserID
	if err := clustermove.MoveBack(c.Ctx, c.Acting(), move, &requester, c.P); err != nil {
		if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
			if refusal.Denied {
				return nil, apiwrite.Denied(refusal.Message)
			}
			return nil, apiwrite.FailMessage(http.StatusBadRequest, refusal.Message)
		}
		return nil, err
	}
	if err := c.Commit(); err != nil {
		return nil, err
	}
	fresh, err := models.First[models.ClusterMove](c.Ctx, "", "id=$1", move.ID)
	if err != nil {
		return nil, err
	}
	if fresh == nil {
		return nil, apiwrite.FailMessage(http.StatusNotFound, "Move not found.")
	}
	body, err := moveResponse(c, fresh)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(http.StatusOK, withMessage("Moved back. The v4 resource starts again.", body))
}

// findMove gives the move of the token team that the caller may view, or nil.
func findMove(c *apiwrite.Call) (*models.ClusterMove, error) {
	move, err := models.First[models.ClusterMove](c.Ctx, "", "team_id=$1 AND uuid=$2", c.P.TeamID, c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if move == nil {
		return nil, apiwrite.FailMessage(http.StatusNotFound, "Move not found.")
	}
	visible := false
	source, err := clustermove.SourceOfMove(c.Unit, move)
	if err != nil {
		return nil, err
	}
	if source != nil {
		shown, err := c.Sees(source)
		if err != nil {
			return nil, err
		}
		visible = visible || shown
	}
	if move.NodeStackID != nil {
		stack, err := models.First[models.NodeStack](c.Ctx, "", "id=$1", *move.NodeStackID)
		if err != nil {
			return nil, err
		}
		if stack != nil && stack.TeamID == c.P.TeamID {
			allowed, err := clusternode.AllowsStack(c.Ctx, c.P, clusternode.Read, stack.ID)
			if err != nil {
				return nil, err
			}
			visible = visible || allowed
		}
	} else if move.NodeWorkloadID != nil {
		target, err := models.First[models.NodeWorkload](c.Ctx, "", "id=$1", *move.NodeWorkloadID)
		if err != nil {
			return nil, err
		}
		if target != nil && target.TeamID == c.P.TeamID {
			allowed, err := clusternode.AllowsWorkload(c.Ctx, c.P, clusternode.Read, target.ID)
			if err != nil {
				return nil, err
			}
			visible = visible || allowed
		}
	}
	if !visible {
		return nil, apiwrite.FailMessage(http.StatusNotFound, "Move not found.")
	}
	return move, nil
}

// moveResponse is ClusterMovesController::moveResponse().
func moveResponse(c *apiwrite.Call, move *models.ClusterMove) (*apiwrite.Map, error) {
	var workloadUUID, stackUUID any
	if move.NodeWorkloadID != nil {
		target, err := models.First[models.NodeWorkload](c.Ctx, "", "id=$1", *move.NodeWorkloadID)
		if err != nil {
			return nil, err
		}
		if target != nil {
			workloadUUID = target.UUID
		}
	}
	if move.NodeStackID != nil {
		stack, err := models.First[models.NodeStack](c.Ctx, "", "id=$1", *move.NodeStackID)
		if err != nil {
			return nil, err
		}
		if stack != nil {
			stackUUID = stack.UUID
		}
	}
	lost := []string{}
	if move.LostSettings != nil {
		switch list := move.LostSettings.Decode().(type) {
		case []any:
			for _, item := range list {
				lost = append(lost, apiwrite.String(item))
			}
		case []string:
			lost = list
		}
	}
	return apiwrite.M(
		"uuid", move.UUID,
		"status", move.Status,
		"step", move.Step,
		"error", move.Error,
		"source_type", move.SourceType,
		"source_uuid", move.SourceUUID,
		"cluster_resource_uuid", workloadUUID,
		"cluster_stack_uuid", stackUUID,
		"lost_settings", lost,
		"log", move.Log,
		"completed_at", iso(move.CompletedAt),
		"purge_after", iso(move.PurgeAfter),
		"deletes_at", iso(clustermove.DeletesAt(move)),
		"certificates_expire_at", iso(move.CertificatesExpireAt),
	), nil
}

func withMessage(message string, body *apiwrite.Map) *apiwrite.Map {
	out := apiwrite.M("message", message)
	for _, key := range body.Keys() {
		out.Set(key, body.Get(key))
	}
	return out
}

func iso(at *time.Time) any {
	if at == nil {
		return nil
	}
	return phptime.ISO(*at)
}
