package nodestack

import (
	"context"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/workload"
	"app/models"
)

// Statuses gives the status of each stack by its ID, for example "running:healthy" or "degraded:unhealthy".
func Statuses(u *apiwrite.Unit, stacks ...int64) (map[int64]string, error) {
	out := map[int64]string{}
	if len(stacks) == 0 {
		return out, nil
	}
	services, err := models.List[models.NodeWorkload](u.Ctx, "id", "node_stack_id=ANY($1)", stacks)
	if err != nil {
		return nil, err
	}
	single, err := workload.Statuses(u, services...)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(services))
	for i, service := range services {
		ids[i] = service.ID
	}
	containers, err := models.List[models.NodeContainer](u.Ctx, "id", "node_workload_id=ANY($1) AND is_managed", ids)
	if err != nil {
		return nil, err
	}
	for _, stack := range stacks {
		own := slices.DeleteFunc(slices.Clone(services), func(w *models.NodeWorkload) bool { return *w.NodeStackID != stack })
		out[stack] = summary(own, containers, single)
	}
	return out, nil
}

func summary(services []*models.NodeWorkload, containers []*models.NodeContainer, single map[int64]string) string {
	running, deployed, restarting := 0, false, false
	health := map[string]bool{}
	for _, service := range services {
		status := single[service.ID]
		deployed = deployed || status != workload.NotDeployed
		restarting = restarting || strings.HasPrefix(status, workload.Restarting) || strings.HasSuffix(status, ":"+workload.Restarting)
		live, ended := false, false
		for _, container := range containers {
			if *container.NodeWorkloadID != service.ID {
				continue
			}
			if container.State == workload.Running {
				live = true
				health[text(container.HealthStatus)] = true
			}
			ended = ended || container.ExitCode != nil && *container.ExitCode == 0
		}
		// A service that runs once is done when it ended without an error.
		if live || ended && service.DesiredState == workload.Running {
			running++
		}
	}
	switch {
	case running == 0 && !deployed:
		return workload.NotDeployed
	case running == 0:
		return workload.Exited
	case restarting:
		return "degraded:restarting"
	case running < len(services) || health["unhealthy"]:
		return "degraded:unhealthy"
	case health["starting"]:
		return "running:starting"
	case health["healthy"]:
		return "running:healthy"
	}
	return "running:unknown"
}

// Stop, Start and Restart do the action for each service that was deployed. Failures of single services are texts "<service>: <reason>".
//
// The caller loads the stack with the team of the user and checks clusternode.AllowsStack with the level Deploy.
func Stop(ctx context.Context, s *apiwrite.Service, id int64, requester *int64) (*workload.Changed, error) {
	return each(ctx, s, id, requester, workload.Stop)
}

// Start starts the stopped containers of the stack.
func Start(ctx context.Context, s *apiwrite.Service, id int64, requester *int64) (*workload.Changed, error) {
	return each(ctx, s, id, requester, workload.Start)
}

// Restart replaces the containers of the stack without a new configuration.
func Restart(ctx context.Context, s *apiwrite.Service, id int64, requester *int64) (*workload.Changed, error) {
	return each(ctx, s, id, requester, workload.Restart)
}

func each(ctx context.Context, s *apiwrite.Service, id int64, requester *int64,
	do func(context.Context, *apiwrite.Service, int64, *int64) (*workload.Changed, error)) (*workload.Changed, error) {
	var services []*models.NodeWorkload
	if err := s.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		stack, err := models.First[models.NodeStack](u.Ctx, "", "id=$1", id)
		if err != nil {
			return err
		}
		if stack == nil {
			return errGone
		}
		if active(stack) {
			return refuse("This stack is deploying. Wait until the deployment finishes.")
		}
		services, err = Services(u.Ctx, id)
		return err
	}); err != nil {
		return nil, err
	}
	all := &workload.Changed{}
	for _, service := range services {
		changed, err := do(ctx, s, service.ID, requester)
		if refusal, ok := refused(err); ok {
			all.Failures = append(all.Failures, *service.StackService+": "+refusal.Message)
			continue
		}
		if err != nil {
			return all, err
		}
		for _, failure := range changed.Failures {
			all.Failures = append(all.Failures, *service.StackService+": "+failure)
		}
		all.Operations = append(all.Operations, changed.Operations...)
	}
	return all, nil
}
