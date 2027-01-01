package workload

import (
	"context"
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodenetwork"
	"app/internal/phptime"
	"app/models"
)

// The states of a placement, as the pages show them.
const (
	Running       = "running"
	Restarting    = "restarting"
	Stopped       = "stopped"
	Outdated      = "outdated" // The container runs another revision than the latest one.
	Missing       = "missing"
	Unknown       = "unknown"
	Stale         = "stale"
	ServerOffline = "server offline"
	NotDeployed   = "not deployed"
	Exited        = "exited"
)

const (
	inventoryAge  = 3 * time.Minute
	restartWindow = 5 * time.Minute
	flapWindow    = time.Minute
)

// Status is the status of an application on the pages and in the API, for example "running:healthy". The caller loads the workload
// with the team of the user.
func Status(u *apiwrite.Unit, workload *models.NodeWorkload) (string, error) {
	statuses, err := Statuses(u, workload)
	return statuses[workload.ID], err
}

// Statuses gives the Status of each application by its ID. The number of queries does not depend on the length of the list.
func Statuses(u *apiwrite.Unit, workloads ...*models.NodeWorkload) (map[int64]string, error) {
	out := map[int64]string{}
	if len(workloads) == 0 {
		return out, nil
	}
	ids := make([]int64, len(workloads))
	for i, workload := range workloads {
		ids[i] = workload.ID
	}
	all, err := placements(u.Ctx, "node_workload_id=ANY($1)", ids)
	if err != nil {
		return nil, err
	}
	placed := map[int64][]*placement{}
	for _, p := range all {
		placed[p.Workload] = append(placed[p.Workload], p)
	}
	list, err := models.List[models.NodeContainer](u.Ctx, "id", `node_workload_id=ANY($1) AND is_managed AND EXISTS (SELECT 1 FROM node_workload_nodes p
 WHERE p.node_workload_id=node_containers.node_workload_id AND p.node_id=node_containers.node_id)`, ids)
	if err != nil {
		return nil, err
	}
	containers := map[int64][]*models.NodeContainer{}
	for _, c := range list {
		containers[*c.NodeWorkloadID] = append(containers[*c.NodeWorkloadID], c)
	}
	members, err := models.List[models.Node](u.Ctx, "id", "id IN (SELECT node_id FROM node_workload_nodes WHERE node_workload_id=ANY($1))", ids)
	if err != nil {
		return nil, err
	}
	nodes := map[int64]*models.Node{}
	for _, node := range members {
		nodes[node.ID] = node
	}
	succeeded, err := models.Select[int64](u.Ctx, "SELECT DISTINCT node_workload_id FROM node_operations WHERE node_workload_id=ANY($1) AND command_type=$2 AND status='succeeded'", ids, deployCommand)
	if err != nil {
		return nil, err
	}
	deployed := map[int64]bool{}
	for _, id := range succeeded {
		deployed[*id] = true
	}
	revisions, err := currentRevisions(u.Ctx, ids)
	if err != nil {
		return nil, err
	}

	for _, workload := range workloads {
		own := containers[workload.ID]
		if len(own) == 0 && !deployed[workload.ID] {
			out[workload.ID] = NotDeployed
			continue
		}
		if len(own) == 0 && workload.DesiredState != running {
			out[workload.ID] = Exited
			continue
		}
		out[workload.ID] = summary(workload, placed[workload.ID], nodes, revisions[workload.ID], own, u.Now())
	}
	return out, nil
}

// currentRevisions gives the latest revision of each workload, and the older ones with the same configuration. A container of one of
// them needs no deployment, for example after a value went back.
func currentRevisions(ctx context.Context, workloads []int64) (map[int64][]int64, error) {
	list, err := models.Select[struct {
		ID       int64 `db:"id"`
		Workload int64 `db:"node_workload_id"`
	}](ctx, `SELECT same.id, same.node_workload_id FROM node_workload_revisions latest
 JOIN node_workload_revisions same ON same.node_workload_id=latest.node_workload_id AND same.configuration_hash=latest.configuration_hash
 WHERE latest.id IN (SELECT max(id) FROM node_workload_revisions WHERE node_workload_id=ANY($1) GROUP BY node_workload_id)`, workloads)
	out := map[int64][]int64{}
	for _, revision := range list {
		out[revision.Workload] = append(out[revision.Workload], revision.ID)
	}
	return out, err
}

// summary is the state of the first placement that does not run, or "running" with the health.
func summary(workload *models.NodeWorkload, placed []*placement, nodes map[int64]*models.Node, revisions []int64, containers []*models.NodeContainer, now time.Time) string {
	state := Unknown
	for _, p := range placed {
		node := nodes[p.Node]
		if node == nil {
			continue
		}
		own := slices.DeleteFunc(slices.Clone(containers), func(c *models.NodeContainer) bool {
			return c.NodeID != p.Node || c.Name != containerName(setID(workload.UUID, p.Instance), mainSlot) && c.Name != containerName(setID(workload.UUID, p.Instance), nextSlot)
		})
		if state = placementState(node, revisions, own, workload.DesiredState == running, now); state != Running {
			return state
		}
	}
	if health := observedHealth(containers); state == Running && health != "" {
		return state + ":" + health
	}
	return state
}

func placementState(node *models.Node, revisions []int64, containers []*models.NodeContainer, shouldRun bool, now time.Time) string {
	if !nodenetwork.Connected(node) && node.UnreachableNotifiedAt != nil {
		return ServerOffline
	}
	observed, ok := phptime.Parse(apiwrite.String(clusternode.Metadata(node).Get("container_inventory_observed_at")))
	switch {
	case !ok:
		return Unknown
	case observed.Before(now.Add(-inventoryAge)):
		return Stale
	case len(revisions) == 0 || len(containers) == 0:
		return Missing
	}
	current := slices.DeleteFunc(slices.Clone(containers), func(c *models.NodeContainer) bool {
		return c.NodeWorkloadRevisionID == nil || !slices.Contains(revisions, *c.NodeWorkloadRevisionID)
	})
	switch {
	case len(current) == 0:
		return Outdated
	case shouldRun && slices.ContainsFunc(current, func(c *models.NodeContainer) bool { return isRestarting(c, now) }):
		return Restarting
	case slices.ContainsFunc(current, func(c *models.NodeContainer) bool { return c.State == running }):
		return Running
	}
	return Stopped
}

func isRestarting(c *models.NodeContainer, now time.Time) bool {
	return c.State == Restarting || slices.Contains([]string{"running", "initialized", "created", "stopped", "exited"}, c.State) &&
		c.RestartCount != nil && *c.RestartCount > 0 && c.RuntimeStartedAt != nil && c.RuntimeStartedAt.After(now.Add(-restartWindow))
}

func observedHealth(containers []*models.NodeContainer) string {
	found := map[string]bool{}
	for _, c := range containers {
		if c.State != running {
			continue
		}
		if c.RestartCount != nil && *c.RestartCount > 0 && c.RuntimeStartedAt != nil && c.ObservedAt.Sub(*c.RuntimeStartedAt) < flapWindow {
			return Restarting
		}
		found[text(c.HealthStatus)] = true
	}
	for _, health := range []string{"unhealthy", "starting", "healthy"} {
		if found[health] {
			return health
		}
	}
	return ""
}

// StateBadge is the type of the badge of a state.
func StateBadge(state string) string {
	switch state {
	case Running:
		return "success"
	case Restarting, Stopped, Outdated, Missing, Stale, Exited:
		return "warning"
	case ServerOffline:
		return "error"
	}
	return "neutral"
}
