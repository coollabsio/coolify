package nodes

import (
	"fmt"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/models"
)

var activityStatusFilters = []struct{ value, label string }{
	{"succeeded", "Succeeded"}, {"failed", "Failed"}, {"active", "Active"},
}

var backgroundCommands = []string{
	"container.list.v1", "discovery.corrosion.endpoints.reconcile.v1", "discovery.corrosion.inspect.v1", "network.firewall.inspect.v1",
	"network.wireguard.inspect.v1", "system.info.v1", "system.ping.v1",
}

var commandLabels = map[string]string{
	"container.list.v1": "Refresh containers", "discovery.corrosion.endpoints.reconcile.v1": "Configure internal DNS",
	"discovery.corrosion.inspect.v1": "Inspect internal DNS", "discovery.corrosion.reconcile.v1": "Configure internal DNS",
	"builder.reconcile.v1": "Configure the image builder", "image.build.v1": "Start a build", "image.copy.v1": "Copy image",
	"image.prune.v1": "Clean up images", "ingress.reconcile.v1": "Apply routes and internal names", "network.cluster.leave.v1": "Leave cluster",
	"network.firewall.inspect.v1": "Inspect firewall", "network.firewall.reconcile.v1": "Apply firewall rules", "network.wireguard.inspect.v1": "Inspect private network",
	"network.wireguard.key.ensure.v1": "Prepare private network key", "network.wireguard.reconcile.v1": "Configure private network",
	"sentinel.upgrade.v1": "Upgrade Sentinel", "system.info.v1": "Refresh server details", "system.ping.v1": "Ping Sentinel",
	"trust.bundle.update.v1": "Update trust bundle", "workload.deploy.v1": "Deploy", "workload.move.v1": "Move", "workload.resources.v1": "Update resources",
}

var succeededPhrases = map[string]string{
	"Deploy": "Deployed", "Move": "Moved", "Remove container": "Container removed", "Restart": "Restarted", "Start": "Started", "Stop": "Stopped", "Resources updated": "Resources updated",
}

// Activity is NodeActivityPage::props() for Node/Activity.
func Activity(c *webauth.Context) (*webauth.Response, error) {
	node, err := pageNode(c)
	if err != nil {
		return nil, err
	}
	return renderPage(c, node, "Node/Activity", "Activity | "+phpvalue.Shorten(node.Name, 24)+" | Coolify", inertia.P(
		"canUpdate", admin(c, node.TeamID),
		"activity", inertia.Lazy(func() (any, error) { return activityPage(c, node, 1, nil, nil) }),
		"urls", inertia.P(
			"list", c.Path("node.activity.list", "node_uuid", node.UUID),
			"retry", c.Path("node.activity.retry", "node_uuid", node.UUID),
		),
	))
}

// ActivityList is NodeActivityPage::list().
func ActivityList(c *webauth.Context) (*webauth.Response, error) {
	node, err := actionNode(c)
	if err != nil {
		return nil, err
	}
	in := c.Form()
	rules := []apiwrite.FieldRules{
		apiwrite.F("page", "integer", "min:1"),
		apiwrite.F("statuses", "array"),
		apiwrite.F("statuses.*", "string", "in:succeeded,failed,active"),
		apiwrite.F("applications", "array", "max:500"),
		apiwrite.F("applications.*", "string", "max:255"),
	}
	if errs := in.Validate(nil, rules...); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	page := 1
	if in.Has("page") {
		page = int(apiwrite.Int(in.Get("page")))
	}
	statuses := stringList(in.Get("statuses"))
	applications := stringList(in.Get("applications"))
	data, err := activityPage(c, node, page, statuses, applications)
	if err != nil {
		return nil, err
	}
	return c.JSON(200, data)
}

func stringList(value any) []string {
	list, _ := value.([]any)
	out := make([]string, 0, len(list))
	for _, item := range list {
		if text, ok := item.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

func activityPage(c *webauth.Context, node *models.Node, pageNumber int, statuses, applications []string) (inertia.Props, error) {
	where := `(node_id=$1 OR (command_type='image.copy.v1' AND request->>'source_node_uuid'=$2 AND node_id IN (SELECT id FROM nodes WHERE team_id=$3)))`
	args := []any{node.ID, node.UUID, node.TeamID}
	where += " AND (command_type NOT IN (" + placeholders(4, len(backgroundCommands)) + ") OR status IN ('failed','timed_out','uncertain'))"
	for _, command := range backgroundCommands {
		args = append(args, command)
	}
	if len(statuses) > 0 {
		statusesList := []string{}
		for _, status := range statuses {
			switch status {
			case "succeeded":
				statusesList = append(statusesList, "succeeded")
			case "failed":
				statusesList = append(statusesList, "failed", "timed_out", "uncertain")
			case "active":
				statusesList = append(statusesList, "queued", "dispatched", "running", "verifying")
			}
		}
		where += " AND status IN (" + placeholders(len(args)+1, len(statusesList)) + ")"
		for _, status := range statusesList {
			args = append(args, status)
		}
	}
	if len(applications) > 0 {
		where += " AND node_workload_id IN (SELECT id FROM node_workloads WHERE team_id=$" + strconv.Itoa(len(args)+1) + " AND uuid=ANY($" + strconv.Itoa(len(args)+2) + "))"
		args = append(args, node.TeamID, applications)
	}
	totalRows, err := models.Select[int](c, "SELECT count(*) FROM node_operations WHERE "+where, args...)
	if err != nil {
		return nil, err
	}
	total := 0
	if len(totalRows) > 0 {
		total = *totalRows[0]
	}
	const perPage = 25
	lastPage := max(1, (total+perPage-1)/perPage)
	current := pageNumber
	if current < 1 {
		current = 1
	}
	if current > lastPage {
		current = lastPage
	}
	skip := (current - 1) * perPage
	queryArgs := append(append([]any{}, args...), perPage, skip)
	query := "SELECT * FROM node_operations WHERE " + where + " ORDER BY id DESC LIMIT $" + strconv.Itoa(len(args)+1) + " OFFSET $" + strconv.Itoa(len(args)+2)
	operations, err := models.Select[models.NodeOperation](c, query, queryArgs...)
	if err != nil {
		return nil, err
	}

	workloadIDs := []int64{}
	nodeIDs := []int64{}
	moveUUIDs := []string{}
	userIDs := []int64{}
	for _, op := range operations {
		if op.NodeWorkloadID != nil {
			workloadIDs = append(workloadIDs, *op.NodeWorkloadID)
		}
		nodeIDs = append(nodeIDs, op.NodeID)
		request := operationRequest(op)
		if value := apiwrite.String(request.Get("target_node_uuid")); value != "" {
			moveUUIDs = append(moveUUIDs, value)
		}
		if value := apiwrite.String(request.Get("source_node_uuid")); value != "" {
			moveUUIDs = append(moveUUIDs, value)
		}
		if op.RequestedByID != nil {
			userIDs = append(userIDs, *op.RequestedByID)
		}
	}
	workloads := map[int64]*workloadInfo{}
	if len(workloadIDs) > 0 {
		list, err := models.Select[workloadInfo](c, `SELECT w.id, w.uuid, w.name, w.team_id, COALESCE(p.uuid,'') AS project_uuid, COALESCE(e.uuid,'') AS environment_uuid
 FROM node_workloads w LEFT JOIN environments e ON e.id=w.environment_id LEFT JOIN projects p ON p.id=e.project_id WHERE w.id=ANY($1)`, workloadIDs)
		if err != nil {
			return nil, err
		}
		for _, item := range list {
			workloads[item.ID] = item
		}
	}
	names := map[string]string{}
	if len(moveUUIDs) > 0 {
		nodes, err := models.ListOwned[models.Node](c, node.TeamID, "id", "uuid=ANY($2)", moveUUIDs)
		if err != nil {
			return nil, err
		}
		for _, member := range nodes {
			names[member.UUID] = member.Name
		}
	}
	operationNodes := map[int64]string{}
	if len(nodeIDs) > 0 {
		nodes, err := models.List[models.Node](c, "id", "id=ANY($1)", nodeIDs)
		if err != nil {
			return nil, err
		}
		for _, member := range nodes {
			operationNodes[member.ID] = member.Name
		}
	}
	users := map[int64]string{}
	if len(userIDs) > 0 {
		list, err := models.List[models.User](c, "id", "id=ANY($1)", userIDs)
		if err != nil {
			return nil, err
		}
		for _, user := range list {
			name := user.Name
			if name == "" {
				name = user.Email
			}
			users[user.ID] = name
		}
	}

	rows := make([]inertia.Props, 0, len(operations))
	for _, op := range operations {
		request := operationRequest(op)
		var workload *workloadInfo
		if op.NodeWorkloadID != nil {
			if found := workloads[*op.NodeWorkloadID]; found != nil && found.TeamID == node.TeamID {
				workload = found
			}
		}
		var project, environment string
		var workloadName any
		if workload != nil {
			project, environment = workload.ProjectUUID, workload.EnvironmentUUID
			workloadName = workload.Name
		}
		action := operationActionLabel(op, request, names, operationNodes[op.NodeID], node.ID)
		var logUUID any
		if isDeployment(op.CommandType) {
			logUUID = op.UUID
		}
		if op.CommandType == "image.copy.v1" {
			size := apiwrite.Int(operationResult(op).Get("size_bytes"))
			sent := apiwrite.Int(operationResult(op).Get("bytes_sent"))
			sourceName := names[apiwrite.String(request.Get("source_node_uuid"))]
			if sourceName == "" {
				sourceName = "another server"
			}
			if op.NodeID == node.ID {
				action = "Copy image from " + sourceName
			} else {
				target := operationNodes[op.NodeID]
				if target == "" {
					target = "another server"
				}
				action = "Send image to " + target
			}
			if size > 0 {
				action += " (" + phpvalue.FormatBytes(float64(sent)) + " of " + phpvalue.FormatBytes(float64(size)) + ")"
			}
			logUUID = copyLogUUID(c, op, request)
		}
		var actionHref, applicationHref any
		if logUUID != nil && workload != nil && project != "" && environment != "" {
			actionHref = c.Path("project.cluster-application.deployment.show", "project_uuid", project, "environment_uuid", environment, "workload_uuid", workload.UUID, "deployment_uuid", fmt.Sprint(logUUID))
		}
		if workload != nil && project != "" && environment != "" {
			applicationHref = c.Path("project.cluster-application.show", "project_uuid", project, "environment_uuid", environment, "workload_uuid", workload.UUID)
		}
		label, badgeType := operationStatusProps(op.Status)
		var errorValue any
		if op.Error != nil && *op.Error != "" {
			errorValue = *op.Error
		}
		canRecover := op.Status == "uncertain" && (op.CommandType == "workload.deploy.v1" || op.CommandType == "workload.lifecycle.v1")
		requestedBy := "Coolify"
		if op.RequestedByID != nil && users[*op.RequestedByID] != "" {
			requestedBy = users[*op.RequestedByID]
		} else if op.RequestedByID == nil && op.CommandType == "workload.move.v1" {
			requestedBy = "Automatic failover"
		}
		var createdAt, created any
		if op.CreatedAt != nil {
			createdAt = phptime.ISO(*op.CreatedAt)
			created = phptime.Ago(*op.CreatedAt, c.App.Now())
		}
		rows = append(rows, inertia.P(
			"uuid", op.UUID,
			"action", action,
			"actionHref", actionHref,
			"application", workloadName,
			"applicationHref", applicationHref,
			"status", label,
			"statusType", badgeType,
			"error", errorValue,
			"canRecover", canRecover,
			"requestedBy", requestedBy,
			"createdAt", createdAt,
			"created", created,
		))
	}

	applicationOptions := []inertia.Props{}
	apps, err := models.Select[struct {
		UUID string `db:"uuid"`
		Name string `db:"name"`
	}](c, `SELECT uuid, name FROM node_workloads WHERE team_id=$1 AND id IN (SELECT node_workload_id FROM node_operations WHERE node_id=$2 AND node_workload_id IS NOT NULL) ORDER BY name`, node.TeamID, node.ID)
	if err != nil {
		return nil, err
	}
	for _, app := range apps {
		applicationOptions = append(applicationOptions, inertia.P("value", app.UUID, "label", app.Name))
	}
	statusOptions := []inertia.Props{}
	for _, status := range activityStatusFilters {
		statusOptions = append(statusOptions, inertia.P("value", status.value, "label", status.label))
	}
	from, to := 0, 0
	if total > 0 {
		from = skip + 1
		to = min(skip+len(rows), total)
	}
	return inertia.P(
		"rows", rows,
		"applicationOptions", applicationOptions,
		"statusOptions", statusOptions,
		"hasActiveFilter", len(statuses) > 0 || len(applications) > 0,
		"pagination", inertia.P("total", total, "currentPage", current, "lastPage", lastPage, "from", from, "to", to),
	), nil
}

type workloadInfo struct {
	ID              int64  `db:"id"`
	UUID            string `db:"uuid"`
	Name            string `db:"name"`
	TeamID          int64  `db:"team_id"`
	ProjectUUID     string `db:"project_uuid"`
	EnvironmentUUID string `db:"environment_uuid"`
}

func placeholders(start, count int) string {
	parts := make([]string, count)
	for i := range count {
		parts[i] = "$" + strconv.Itoa(start+i)
	}
	return strings.Join(parts, ",")
}

func operationRequest(op *models.NodeOperation) *apiwrite.Map {
	if request, ok := op.Request.Decode().(*apiwrite.Map); ok && request != nil {
		return request
	}
	return apiwrite.M()
}

func operationResult(op *models.NodeOperation) *apiwrite.Map {
	if op.Result == nil {
		return apiwrite.M()
	}
	if result, ok := op.Result.Decode().(*apiwrite.Map); ok && result != nil {
		return result
	}
	return apiwrite.M()
}

func isDeployment(command string) bool {
	return command == "workload.deploy.v1" || command == "workload.move.v1"
}

func operationActionLabel(op *models.NodeOperation, request *apiwrite.Map, names map[string]string, nodeName string, current int64) string {
	if op.CommandType == "workload.lifecycle.v1" {
		switch apiwrite.String(request.Get("action")) {
		case "start":
			return "Start"
		case "stop":
			return "Stop"
		case "restart":
			return "Restart"
		case "remove":
			return "Remove container"
		default:
			return "Update container"
		}
	}
	if op.CommandType == "workload.move.v1" {
		if target := names[apiwrite.String(request.Get("target_node_uuid"))]; target != "" {
			return "Move to " + target
		}
		return "Move"
	}
	if label := commandLabels[op.CommandType]; label != "" {
		return label
	}
	base := op.CommandType
	if at := strings.LastIndex(base, ".v"); at >= 0 {
		base = base[:at]
	}
	base = strings.ReplaceAll(strings.ReplaceAll(base, ".", " "), "_", " ")
	if base != "" {
		base = strings.ToUpper(base[:1]) + base[1:]
	}
	return base
}

func operationStatusProps(status string) (string, string) {
	switch status {
	case "queued", "dispatched":
		return "Queued", "warning"
	case "running", "verifying":
		return "In progress", "warning"
	case "succeeded":
		return "Success", "success"
	case "failed":
		return "Failed", "error"
	case "timed_out":
		return "Timed out", "error"
	case "uncertain":
		return "Uncertain", "warning"
	case "cancelled":
		return "Cancelled", "neutral"
	}
	return status, "warning"
}

func copyLogUUID(c *webauth.Context, op *models.NodeOperation, request *apiwrite.Map) any {
	deployUUID := apiwrite.String(request.Get("for_operation_uuid"))
	if deployUUID == "" {
		return nil
	}
	if op.NodeWorkloadID == nil {
		return deployUUID
	}
	uuid, err := models.Value[models.NodeOperation, string](c, "uuid", `node_workload_id=$1 AND command_type='workload.move.v1' AND result->>'deployment_operation_uuid'=$2`, *op.NodeWorkloadID, deployUUID)
	if err != nil || uuid == "" {
		return deployUUID
	}
	return uuid
}

// ActivityRetry is NodeActivityPage::retry().
func ActivityRetry(c *webauth.Context) (*webauth.Response, error) {
	node, err := actionNode(c)
	if err != nil {
		return nil, err
	}
	if err := requireAdmin(c, node); err != nil {
		return nil, err
	}
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("operation", "required", "string", "max:255")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	uuid := in.Text("operation")
	var class string
	err = c.Write(func(u *apiwrite.Unit) error {
		operation, err := models.First[models.NodeOperation](u.Ctx, "", `node_id=$1 AND uuid=$2 AND command_type IN ('workload.deploy.v1','workload.lifecycle.v1') AND status='uncertain'`, node.ID, uuid)
		if err != nil {
			return err
		}
		if operation == nil {
			return webauth.Missing("NodeOperation")
		}
		switch operation.CommandType {
		case "workload.deploy.v1":
			class = `App\Jobs\DeployNodeWorkloadJob`
		case "workload.lifecycle.v1":
			class = `App\Jobs\ManageNodeWorkloadJob`
		}
		u.Dispatch(handoff.Job{Class: class, Args: handoff.Args{"operationId": operation.ID}})
		return nil
	})
	if err != nil {
		return nodeActionError(c, err)
	}
	return actionAnswer(c, true, successToast("Operation recovery queued."))
}
