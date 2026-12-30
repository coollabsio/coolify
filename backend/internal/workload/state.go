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
	placed, err := placements(u.Ctx, "node_workload_id=$1", workload.ID)
	if err != nil {
		return "", err
	}
	containers, err := models.List[models.NodeContainer](u.Ctx, "id", "node_workload_id=$1 AND is_managed AND node_id IN (SELECT node_id FROM node_workload_nodes WHERE node_workload_id=$1)", workload.ID)
	if err != nil {
		return "", err
	}
	if len(containers) == 0 {
		deployed, err := models.Exists[models.NodeOperation](u.Ctx, "node_workload_id=$1 AND command_type=$2 AND status='succeeded'", workload.ID, deployCommand)
		switch {
		case err != nil:
			return "", err
		case !deployed:
			return NotDeployed, nil
		case workload.DesiredState != running:
			return Exited, nil
		}
	}
	revision, err := latestRevision(u.Ctx, workload.ID)
	if err != nil {
		return "", err
	}
	summary := Unknown
	for i, p := range placed {
		node, err := models.First[models.Node](u.Ctx, "", "id=$1", p.Node)
		if err != nil {
			return "", err
		}
		if node == nil {
			continue
		}
		own := slices.DeleteFunc(slices.Clone(containers), func(c *models.NodeContainer) bool {
			return c.NodeID != p.Node || c.Name != containerName(setID(workload.UUID, p.Instance), mainSlot) && c.Name != containerName(setID(workload.UUID, p.Instance), nextSlot)
		})
		state, err := placementState(u.Ctx, node, revision, own, workload.DesiredState == running, u.Now())
		if err != nil {
			return "", err
		}
		if i == 0 || state != Running {
			summary = state
		}
		if state != Running {
			break
		}
	}
	if summary == Running {
		if health := observedHealth(containers); health != "" {
			return summary + ":" + health, nil
		}
	}
	return summary, nil
}

func placementState(ctx context.Context, node *models.Node, revision *models.NodeWorkloadRevision, containers []*models.NodeContainer, shouldRun bool, now time.Time) (string, error) {
	if !nodenetwork.Connected(node) && node.UnreachableNotifiedAt != nil {
		return ServerOffline, nil
	}
	observed, ok := phptime.Parse(apiwrite.String(clusternode.Metadata(node).Get("container_inventory_observed_at")))
	switch {
	case !ok:
		return Unknown, nil
	case observed.Before(now.Add(-inventoryAge)):
		return Stale, nil
	case revision == nil || len(containers) == 0:
		return Missing, nil
	}
	// A revision with the same configuration as the running one needs no deployment, for example after a value went back.
	same, err := models.Pluck[models.NodeWorkloadRevision, int64](ctx, "id", "id", "node_workload_id=$1 AND configuration_hash=$2", revision.NodeWorkloadID, revision.ConfigurationHash)
	if err != nil {
		return "", err
	}
	current := slices.DeleteFunc(slices.Clone(containers), func(c *models.NodeContainer) bool {
		return c.NodeWorkloadRevisionID == nil || !slices.Contains(same, *c.NodeWorkloadRevisionID)
	})
	switch {
	case len(current) == 0:
		return Outdated, nil
	case shouldRun && slices.ContainsFunc(current, func(c *models.NodeContainer) bool { return isRestarting(c, now) }):
		return Restarting, nil
	case slices.ContainsFunc(current, func(c *models.NodeContainer) bool { return c.State == running }):
		return Running, nil
	}
	return Stopped, nil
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
