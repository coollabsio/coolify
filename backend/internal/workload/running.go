package workload

import (
	"context"
	"regexp"
	"slices"
	"strconv"

	"app/models"
)

// RunningContainer is one running container of a workload: one per Node and instance, the newest of its slots.
type RunningContainer struct {
	Node      *models.Node
	Container string
	Instance  int64
}

// nodeContainerInstance is NodeContainer::instance(): the instance in coolify-<uuid>-<n>-<slot>, or 1.
func nodeContainerInstance(name string) int64 {
	if match := replicaContainer.FindStringSubmatch(name); match != nil {
		n, _ := strconv.ParseInt(match[1], 10, 64)
		return n
	}
	return 1
}

var replicaContainer = regexp.MustCompile(`\Acoolify-[^-]+-([1-9]\d*)-(?:main|next)\z`)

// RunningContainers is RunNodeWorkloadCommand::runningContainers(): the running containers of a workload on its Nodes,
// sorted by Node and instance. One container per Node and instance, the newest slot.
func RunningContainers(ctx context.Context, workload *models.NodeWorkload) ([]RunningContainer, error) {
	type row struct {
		Node int64  `db:"node_id"`
		Name string `db:"name"`
	}
	rows, err := models.Select[row](ctx, `SELECT c.node_id, c.name FROM node_containers c JOIN nodes n ON n.id=c.node_id
WHERE c.node_workload_id=$1 AND c.state='running' AND c.name LIKE $2 AND n.team_id=$3
ORDER BY c.node_id, c.runtime_created_at DESC NULLS LAST, c.id`, workload.ID, "coolify-"+workload.UUID+"-%", workload.TeamID)
	if err != nil {
		return nil, err
	}
	ids := []int64{}
	for _, row := range rows {
		ids = append(ids, row.Node)
	}
	nodes, err := models.Related[models.Node](ctx, ids)
	if err != nil {
		return nil, err
	}
	out, seen := []RunningContainer{}, map[string]bool{}
	for _, row := range rows {
		node := nodes[row.Node]
		if node == nil || node.TeamID != workload.TeamID {
			continue
		}
		instance := nodeContainerInstance(row.Name)
		key := strconv.FormatInt(row.Node, 10) + ":" + strconv.FormatInt(instance, 10)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, RunningContainer{Node: node, Container: row.Name, Instance: instance})
	}
	return out, nil
}

// RunsIn tells whether the container is a running replica of the workload that still has its place on the Node (decision 0042).
func RunsIn(ctx context.Context, workload *models.NodeWorkload, node int64, container string) (bool, error) {
	running, err := RunningContainers(ctx, workload)
	if err != nil {
		return false, err
	}
	i := slices.IndexFunc(running, func(r RunningContainer) bool { return r.Node.ID == node && r.Container == container })
	if i < 0 {
		return false, nil
	}
	placed, err := Placements(ctx, workload)
	return slices.ContainsFunc(placed, func(p Placed) bool { return p.Node.ID == node && p.Instance == running[i].Instance }), err
}
