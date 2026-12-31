package clusterapps

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodebuild"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

const perPage = 10

func (p *page) deployments() (inertia.Props, error) {
	interval := 10000
	var selected any
	if uuid := p.params["deployment_uuid"]; uuid != "" {
		operation, err := models.First[models.NodeOperation](p.unit.Ctx, "", "uuid=$1 AND node_workload_id=$2 AND command_type='workload.deploy.v1'", uuid, p.workload.ID)
		if err != nil {
			return nil, err
		}
		if operation == nil {
			return nil, webauth.Missing("NodeOperation")
		}
		if active(operation.Status) {
			interval = 2000
		}
		if selected, err = p.deployment(operation); err != nil {
			return nil, err
		}
	}
	if uuid := p.params["build_uuid"]; uuid != "" {
		props, running, err := p.buildLog(uuid)
		if err != nil {
			return nil, err
		}
		if selected = props; running {
			interval = 2000
		}
	}
	deploy, err := p.may(clusternode.Deploy)
	if err != nil {
		return nil, err
	}
	history, err := p.history(deploy)
	if err != nil {
		return nil, err
	}
	servers, err := p.servers()
	if err != nil {
		return nil, err
	}
	option := func(value, label string) inertia.Props { return inertia.P("value", value, "label", label) }
	return inertia.P("pollInterval", interval, "history", history,
		"filterOptions", inertia.P("status", []inertia.Props{option("status:success", "Success"), option("status:failed", "Failed"),
			option("status:active", "In progress"), option("status:other", "Cancelled or uncertain")}, "server", servers),
		"selected", selected, "canDeploy", deploy,
		"urls", inertia.P("rollback", p.link("project.cluster-application.deployments.rollback"), "cancelBuild", p.link("project.cluster-application.builds.cancel"))), nil
}

func (p *page) servers() ([]inertia.Props, error) {
	placed, err := workload.Placements(p.unit.Ctx, p.workload)
	if err != nil {
		return nil, err
	}
	out, seen := []inertia.Props{}, map[int64]bool{}
	for _, replica := range placed {
		if !seen[replica.Node.ID] {
			seen[replica.Node.ID] = true
			out = append(out, inertia.P("value", "server:"+replica.Node.UUID, "label", replica.Node.Name))
		}
	}
	return out, nil
}

// The deployments, the builds that no deployment uses, and what Sentinel did without a deployment. $2 and $4 turn the filters by status and server on. A status filter or a
// search hides the events.
const (
	timeline = ` FROM (
 SELECT 'deployment' AS kind, o.id AS id, o.created_at AS at FROM node_operations o JOIN nodes n ON n.id=o.node_id
 LEFT JOIN node_workload_revisions r ON r.id=o.node_workload_revision_id LEFT JOIN node_builds b ON b.node_workload_revision_id=r.id
 WHERE o.node_workload_id=$1 AND o.command_type='workload.deploy.v1' AND (NOT $2 OR o.status=ANY($3)) AND (NOT $4 OR n.uuid=ANY($5))
 AND ($6='' OR o.uuid LIKE $6 OR r.uuid LIKE $6 OR r.image LIKE $7 OR n.name LIKE $7 OR b.commit_sha LIKE $6 OR b.git_branch LIKE $7)
 UNION ALL
 SELECT 'build' AS kind, b.id AS id, b.created_at AS at FROM node_builds b
 WHERE b.node_workload_id=$1 AND (NOT $2 OR b.status=ANY($3)) AND NOT $4 AND ($6='' OR b.uuid LIKE $6 OR b.commit_sha LIKE $6 OR b.git_branch LIKE $7)
 AND NOT EXISTS (SELECT 1 FROM node_operations o WHERE o.node_workload_revision_id=b.node_workload_revision_id AND o.command_type='workload.deploy.v1')
 UNION ALL
 SELECT 'event' AS kind, e.id AS id, e.observed_at AS at FROM node_workload_events e JOIN nodes n ON n.id=e.node_id
 WHERE e.node_workload_id=$1 AND NOT $2 AND $6='' AND (NOT $4 OR n.uuid=ANY($5))) t`
	newest = `SELECT kind, id` + timeline + ` ORDER BY at DESC, kind DESC, id DESC LIMIT 10 OFFSET $8`
	oldest = `SELECT kind, id` + timeline + ` ORDER BY at, kind, id LIMIT 10 OFFSET $8`
)

var statusFilters = map[string][]string{
	"status:success": {clusternode.Succeeded},
	"status:failed":  {clusternode.Failed, clusternode.TimedOut},
	"status:active":  {clusternode.Queued, clusternode.Dispatched, clusternode.Running, clusternode.Verifying},
	"status:other":   {clusternode.Cancelled, clusternode.Uncertain},
}

var literal = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func (p *page) history(canDeploy bool) (inertia.Props, error) {
	var running []string
	if canDeploy {
		var err error
		if running, err = workload.RunningImages(p.unit.Ctx, p.workload); err != nil {
			return nil, err
		}
	}
	statuses, servers := []string{}, []string{}
	filters := slices.Concat(p.query["filters[]"], p.query["filters"])
	for _, filter := range filters[:min(len(filters), 100)] {
		statuses = append(statuses, statusFilters[filter]...)
		if uuid, ok := strings.CutPrefix(filter, "server:"); ok {
			servers = append(servers, uuid)
		}
	}
	begins, contains := "", ""
	if search := literal.Replace(clusternode.Limit(strings.TrimSpace(p.query.Get("search")), 200)); search != "" {
		begins, contains = search+"%", "%"+search+"%"
	}
	args := []any{p.workload.ID, len(statuses) > 0, statuses, len(servers) > 0, servers, begins, contains}

	counted, err := models.Select[int](p.unit.Ctx, `SELECT count(*)`+timeline, args...)
	if err != nil {
		return nil, err
	}
	total := *counted[0]
	last := max(1, (total+perPage-1)/perPage)
	wanted, _ := strconv.Atoi(p.query.Get("page"))
	current := min(max(1, wanted), last)
	skip := (current - 1) * perPage

	type entry struct {
		Kind string `db:"kind"`
		ID   int64  `db:"id"`
	}
	var entries []*entry
	if args = append(args, skip); p.query.Get("sort") == "oldest" {
		entries, err = models.Select[entry](p.unit.Ctx, oldest, args...)
	} else {
		entries, err = models.Select[entry](p.unit.Ctx, newest, args...)
	}
	if err != nil {
		return nil, err
	}
	var operationIDs, eventIDs, buildIDs, nodeIDs, revisionIDs []int64
	for _, e := range entries {
		switch e.Kind {
		case "event":
			eventIDs = append(eventIDs, e.ID)
		case "build":
			buildIDs = append(buildIDs, e.ID)
		default:
			operationIDs = append(operationIDs, e.ID)
		}
	}
	operations, err := models.Related[models.NodeOperation](p.unit.Ctx, operationIDs)
	if err != nil {
		return nil, err
	}
	events, err := models.Related[models.NodeWorkloadEvent](p.unit.Ctx, eventIDs)
	if err != nil {
		return nil, err
	}
	builds, err := models.Related[models.NodeBuild](p.unit.Ctx, buildIDs)
	if err != nil {
		return nil, err
	}
	note := func(node int64, revision *int64) {
		nodeIDs = append(nodeIDs, node)
		if revision != nil {
			revisionIDs = append(revisionIDs, *revision)
		}
	}
	for _, operation := range operations {
		note(operation.NodeID, operation.NodeWorkloadRevisionID)
	}
	for _, event := range events {
		note(event.NodeID, event.NodeWorkloadRevisionID)
	}
	nodes, err := models.Related[models.Node](p.unit.Ctx, nodeIDs)
	if err != nil {
		return nil, err
	}
	revisions, err := models.Related[models.NodeWorkloadRevision](p.unit.Ctx, revisionIDs)
	if err != nil {
		return nil, err
	}
	revisionOf := func(id *int64) *models.NodeWorkloadRevision {
		if id == nil {
			return nil
		}
		return revisions[*id]
	}
	rows := []inertia.Props{}
	for _, e := range entries {
		if operation := operations[e.ID]; e.Kind == "deployment" && operation != nil {
			revision := revisionOf(operation.NodeWorkloadRevisionID)
			build, err := p.buildOf(revision)
			if err != nil {
				return nil, err
			}
			rows = append(rows, p.deploymentRow(operation, nodes[operation.NodeID], revision, build, canDeploy, running))
		}
		if build := builds[e.ID]; e.Kind == "build" && build != nil {
			row, err := p.buildRow(build)
			if err != nil {
				return nil, err
			}
			rows = append(rows, row)
		}
		if event := events[e.ID]; e.Kind == "event" && event != nil {
			rows = append(rows, p.eventRow(event, nodes[event.NodeID], revisionOf(event.NodeWorkloadRevisionID)))
		}
	}
	from := skip + 1
	if total == 0 {
		from = 0
	}
	return inertia.P("rows", rows, "total", total, "currentPage", current, "lastPage", last, "from", from, "to", min(skip+len(rows), total)), nil
}

func (p *page) deploymentRow(operation *models.NodeOperation, node *models.Node, revision *models.NodeWorkloadRevision, build *models.NodeBuild, canDeploy bool, running []string) inertia.Props {
	source := "Automatic"
	if operation.RequestedByID != nil {
		source = "Manual"
	}
	duration := "-"
	switch operation.Status {
	case clusternode.Queued, clusternode.Dispatched:
		duration = "Waiting"
	default:
		if shown, ok := p.took(operation).(string); ok {
			duration = shown
		}
	}
	short, image, title := revisionTexts(revision)
	if title != nil {
		request, _ := operation.Request.Decode().(*apiwrite.Map)
		if digest := apiwrite.String(request.Get("image_digest")); digest != "" && !strings.Contains(title.(string), "@") {
			title = title.(string) + "@" + digest
		}
	}
	var commit any
	if build != nil {
		image, commit = sourceLabel(build), phpvalue.OrNil(nodebuild.CommitURL(build))
		if sha := shortCommit(build); sha != nil {
			short = sha
		}
	}
	created := moment(operation.CreatedAt)
	label, badge := statusTexts(operation.Status)
	var rollback any
	if canDeploy && operation.CommandType == "workload.deploy.v1" && operation.Status == clusternode.Succeeded && revision != nil &&
		!workload.IsDatabase(p.workload) && len(running) > 0 && !slices.Contains(running, workload.DeployedImage(revision, operation)) {
		rollback = operation.UUID
	}
	return inertia.P("kind", "deployment", "uuid", operation.UUID, "href", p.link(deploymentRoute, "deployment_uuid", operation.UUID), "status", label,
		"statusType", badge, "source", source, "revision", short, "commitUrl", commit, "image", image, "imageTitle", title, "createdAt", phptime.DateTime(created),
		"duration", duration, "node", nodeName(node), "age", phptime.Short(created, p.unit.Now()), "rollbackDeploymentUuid", rollback)
}

func (p *page) eventRow(event *models.NodeWorkloadEvent, node *models.Node, revision *models.NodeWorkloadRevision) inertia.Props {
	badge := "warning"
	switch event.Status {
	case "healthy":
		badge = "success"
	case "failed":
		badge = "error"
	}
	text := phpvalue.OrEmpty(event.Reason)
	if text == "" {
		text = phpvalue.UCFirst(event.Status)
	}
	short, image, _ := revisionTexts(revision)
	return inertia.P("kind", "event", "uuid", event.EventID, "href", nil, "status", text, "statusType", badge, "source", "Sentinel", "revision", short,
		"commitUrl", nil, "image", image, "imageTitle", phpvalue.Nullable(event.Reason), "createdAt", phptime.DateTime(event.ObservedAt), "duration", "-",
		"node", nodeName(node), "age", phptime.Short(event.ObservedAt, p.unit.Now()), "rollbackDeploymentUuid", nil)
}

func revisionTexts(revision *models.NodeWorkloadRevision) (short, image, title any) {
	if revision == nil {
		return nil, nil, nil
	}
	image = phpvalue.Nullable(revision.Image)
	return revision.UUID[:min(7, len(revision.UUID))], image, image
}

func nodeName(node *models.Node) any {
	if node == nil {
		return nil
	}
	return node.Name
}

func moment(at *time.Time) time.Time {
	if at == nil {
		return time.Time{}
	}
	return *at
}

// took is the time from the request to the end, or until now. It is nil for a deployment without a known end.
func (p *page) took(operation *models.NodeOperation) any {
	switch {
	case operation.CompletedAt != nil:
		return phptime.Duration(moment(operation.CreatedAt), *operation.CompletedAt)
	case active(operation.Status):
		return phptime.Duration(moment(operation.CreatedAt), p.unit.Now())
	}
	return nil
}

func active(status string) bool { return slices.Contains(statusFilters["status:active"], status) }

func statusTexts(status string) (label, badge string) {
	switch status {
	case clusternode.Queued, clusternode.Dispatched:
		return "Queued", "warning"
	case clusternode.Running, clusternode.Verifying:
		return "In progress", "warning"
	case clusternode.Succeeded:
		return "Success", "success"
	case clusternode.Failed:
		return "Failed", "error"
	case clusternode.TimedOut:
		return "Timed out", "error"
	case clusternode.Cancelled:
		return "Cancelled", "neutral"
	}
	return "Uncertain", "warning"
}
