package clusternode

import (
	"context"

	"app/models"
)

// Access levels, as in App\Enums\AccessLevel.
const (
	Read          = "read"
	Deploy        = "deploy"
	Write         = "write"
	Delete        = "delete"
	ReadSensitive = "read:sensitive"
)

// Actor is a signed-in user (webauth.Access) or an API token (access.Principal) in the team of the record. The caller loads records
// only of that team. An empty project, environment and resource ask for the whole team.
type Actor interface {
	Allows(level, project, environment, resource string) bool
}

// View is the read rule of Nodes and clusters. Only a team admin can change them.
func View(actor Actor) bool { return actor.Allows(Read, "", "", "") }

// workloadLocations gives the names that access grants use. A resource without an environment belongs to the whole team.
const workloadLocations = `SELECT COALESCE(p.uuid, '') AS project, COALESCE(e.uuid, '') AS environment, COALESCE(CASE
    WHEN w.preview_of_id IS NOT NULL THEN o.uuid WHEN w.node_stack_id IS NOT NULL THEN s.uuid ELSE w.uuid END, '') AS resource
FROM node_workloads w
LEFT JOIN node_workloads o ON o.id = w.preview_of_id
LEFT JOIN node_stacks s ON s.id = w.node_stack_id
LEFT JOIN environments e ON e.id = CASE
    WHEN w.preview_of_id IS NOT NULL THEN o.environment_id WHEN w.node_stack_id IS NOT NULL THEN s.environment_id ELSE w.environment_id END
LEFT JOIN projects p ON p.id = e.project_id`

type location struct {
	Project     string `db:"project"`
	Environment string `db:"environment"`
	Resource    string `db:"resource"`
}

// AllowsWorkload checks a level on an application or database of a cluster. A preview follows its parent, and a service its stack.
func AllowsWorkload(ctx context.Context, actor Actor, level string, workload int64) (bool, error) {
	list, err := models.Select[location](ctx, workloadLocations+` WHERE w.id=$1`, workload)
	if err != nil || len(list) == 0 {
		return false, err
	}
	return list[0].allows(actor, level), nil
}

// AllowsStack checks a level on a Docker Compose stack of a cluster.
func AllowsStack(ctx context.Context, actor Actor, level string, stack int64) (bool, error) {
	list, err := models.Select[location](ctx, `SELECT COALESCE(p.uuid, '') AS project, COALESCE(e.uuid, '') AS environment, s.uuid AS resource
FROM node_stacks s LEFT JOIN environments e ON e.id = s.environment_id LEFT JOIN projects p ON p.id = e.project_id WHERE s.id=$1`, stack)
	if err != nil || len(list) == 0 {
		return false, err
	}
	return list[0].allows(actor, level), nil
}

func (l *location) allows(actor Actor, level string) bool {
	if l.Resource == "" {
		return false // A preview without its parent.
	}
	if l.Project == "" {
		return actor.Allows(level, "", "", "")
	}
	return actor.Allows(level, l.Project, l.Environment, l.Resource)
}

// PlaceResource checks whether the actor can put a resource on the Node: write on the whole team, or on a resource that runs there.
func PlaceResource(ctx context.Context, actor Actor, node int64) (bool, error) {
	if actor.Allows(Write, "", "", "") {
		return true, nil
	}
	list, err := models.Select[location](ctx, workloadLocations+` WHERE w.id IN (SELECT node_workload_id FROM node_workload_nodes WHERE node_id=$1)`, node)
	if err != nil {
		return false, err
	}
	for _, at := range list {
		if at.Project != "" && at.allows(actor, Write) {
			return true, nil
		}
	}
	return false, nil
}
