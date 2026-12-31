package clusterapps

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodeadmin"
	"app/internal/nodesetup"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

// placementOption is one replica of an application, as ClusterMetrics::placementOptions() gives it.
type placementOption struct {
	value, label string
	node         *models.Node
}

// placementOptions are the replicas of a workload: one per Node and instance, named with the server and #n when the
// server runs more than one (decision 0042).
func placementOptions(ctx context.Context, w *models.NodeWorkload) ([]placementOption, error) {
	placed, err := workload.Placements(ctx, w)
	if err != nil {
		return nil, err
	}
	counts := map[int64]int{}
	for _, replica := range placed {
		counts[replica.Node.ID]++
	}
	sort.SliceStable(placed, func(i, j int) bool {
		a, b := placed[i], placed[j]
		if a.Node.Name != b.Node.Name {
			return a.Node.Name < b.Node.Name
		}
		if a.Node.ID != b.Node.ID {
			return a.Node.ID < b.Node.ID
		}
		return a.Instance < b.Instance
	})
	out := make([]placementOption, len(placed))
	for i, replica := range placed {
		value, label := replica.Node.UUID, replica.Node.Name
		if replica.Instance > 1 {
			value += ":" + strconv.FormatInt(replica.Instance, 10)
		}
		if counts[replica.Node.ID] > 1 {
			label += " #" + strconv.FormatInt(replica.Instance, 10)
		}
		out[i] = placementOption{value: value, label: label, node: replica.Node}
	}
	return out, nil
}

// metrics is ClusterMetricsSection::props().
func (p *page) metrics() (inertia.Props, error) {
	options, err := placementOptions(p.unit.Ctx, p.workload)
	if err != nil {
		return nil, err
	}
	var selected *placementOption
	if wanted := p.Query("node"); wanted != "" {
		for i := range options {
			if options[i].value == wanted {
				selected = &options[i]
				break
			}
		}
	}
	if selected == nil && len(options) > 0 {
		selected = &options[0]
	}
	state, placement := "unplaced", ""
	var node *models.Node
	if selected != nil {
		node, placement, state = selected.node, selected.value, "running"
		if !nodesetup.MetricsEnabled(node) {
			state = "disabled"
		}
	}
	listed := make([]inertia.Props, len(options))
	for i, option := range options {
		listed[i] = inertia.P("value", option.value, "label", option.label)
	}
	var serverMetrics any
	if node != nil {
		serverMetrics = p.Path("node.metrics", "node_uuid", node.UUID)
	}
	return inertia.P(
		"state", state,
		"placement", placement,
		"placementOptions", listed,
		"urls", inertia.P(
			"page", p.link(metricsRoute),
			"serverMetrics", serverMetrics,
			"data", p.Path("resource.cluster-metrics", "uuid", p.workload.UUID),
		),
	), nil
}

// workloadByUUID loads a workload of one of the teams of the user, with the project of its environment in the same
// team, like ConfigurationResource::fromUuid().
func workloadByUUID(c *webauth.Context, uuid string) (found *models.NodeWorkload, team int64, err error) {
	for _, member := range c.User.OpenTeams() {
		workload, err := models.FirstOwned[models.NodeWorkload](c, member.ID, "", "uuid=$2", uuid)
		if err != nil {
			return nil, 0, err
		}
		if workload == nil || workload.EnvironmentID == nil {
			continue
		}
		environment, err := models.First[models.Environment](c, "", "id=$1", *workload.EnvironmentID)
		if err != nil {
			return nil, 0, err
		}
		if environment == nil {
			continue
		}
		project, err := models.First[models.Project](c, "", "id=$1", environment.ProjectID)
		if err != nil {
			return nil, 0, err
		}
		if project != nil && c.User.TeamByID(project.TeamID) != nil {
			return workload, member.ID, nil
		}
	}
	return nil, 0, &webauth.Abort{Status: http.StatusNotFound, Message: `No query results for model [Illuminate\Database\Eloquent\Model].`}
}

// placementNode is ClusterMetrics::load(): the Node and instance of a placement value. ok is false for a placement
// that the workload does not have.
func placementNode(ctx context.Context, w *models.NodeWorkload, placement string) (node *models.Node, instance int64, ok bool) {
	uuid, text, _ := strings.Cut(placement, ":")
	instance = 1
	if n, err := strconv.ParseInt(text, 10, 64); err == nil && n > 1 {
		instance = n
	}
	placed, err := workload.Placements(ctx, w)
	if err != nil {
		return nil, 1, false
	}
	for _, replica := range placed {
		if replica.Node.UUID == uuid && replica.Instance == instance {
			return replica.Node, instance, true
		}
	}
	return nil, 1, false
}

// ClusterMetricsData is ClusterMetricsSection::data(): the CPU and memory series of one replica of a workload.
func ClusterMetricsData(c *webauth.Context) (*webauth.Response, error) {
	w, team, err := workloadByUUID(c, c.Params["uuid"])
	if err != nil {
		return nil, err
	}
	access, err := c.AccessTo(team)
	if err != nil {
		return nil, err
	}
	if allowed, err := clusternode.AllowsWorkload(c, access, clusternode.Read, w.ID); err != nil {
		return nil, err
	} else if !allowed {
		return nil, webauth.NotFound
	}
	in := c.Form()
	if errs := in.Validate(nil,
		apiwrite.F("placement", "required|string|max:255"),
		apiwrite.F("interval", "required|integer|in:5,10,30,60,720,10080,43200"),
	); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	minutes := int(apiwrite.Int(in.Get("interval")))
	placement := in.Text("placement")
	key := fmt.Sprintf("metrics-poll:%d:cluster:%s:%s:%d", c.User.ID, w.UUID, placement, minutes)
	seconds := int64(5)
	if minutes > 60 {
		seconds = 60
	}
	allowed, wait, err := c.Limit(key, 1, seconds-1)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return c.JSON(http.StatusOK, inertia.P("throttled", true, "retryAfter", max(1, wait)))
	}
	node, instance, ok := placementNode(c, w, placement)
	if !ok {
		return c.JSON(http.StatusOK, []any{})
	}
	metrics, err := nodeadmin.LoadContainerMetrics(c, c.Acting(), node, workload.ContainerNames(w, instance), minutes, c.App.Now().UTC())
	if err != nil {
		text := err.Error()
		if refusal, ok := errors.AsType[nodeadmin.Refusal](err); ok {
			text = string(refusal)
		}
		return c.JSON(http.StatusUnprocessableEntity, inertia.P("message", phpvalue.EscapeHTML(text)))
	}
	if metrics == nil {
		return c.JSON(http.StatusOK, []any{})
	}
	return c.JSON(http.StatusOK, inertia.P("cpu", metrics.CPU, "memory", metrics.Memory))
}
