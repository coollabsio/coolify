package nodestack

import (
	"context"
	"log"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/nodelink"
	"app/internal/nodenetwork"
	"app/internal/workload"
	"app/models"
)

func init() {
	apiwrite.RegisterHook("node_stack", "deleted", func(u *apiwrite.Unit, stack *apiwrite.Record) error {
		_, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM taggables WHERE taggable_type=$1 AND taggable_id=$2", stack.Model.Class, stack.ID())
		return err
	})
}

// QueueDelete starts DeleteNodeStackJob. It ends a running deployment of the stack, which starts no more services then.
//
// The caller loads the stack with the team of the user and checks clusternode.AllowsStack with the level Delete.
func QueueDelete(u *apiwrite.Unit, id int64, requester *int64, volumes bool) error {
	stack, err := models.Lock[models.NodeStack](u.Ctx, id)
	if err != nil || stack == nil {
		return err
	}
	const reason = "The stack is being deleted."
	if _, err := u.Tx.ExecContext(u.Ctx, "UPDATE node_stack_deployments SET status='failed', error=$1, finished_at=$2, updated_at=$2 WHERE node_stack_id=$3 AND status='deploying'",
		reason, u.Now(), id); err != nil {
		return err
	}
	if active(stack) {
		if err := models.Update(u.Ctx, stack, apiwrite.M("deploy_status", Failed, "deploy_error", reason, "pending_commit_sha", nil)); err != nil {
			return err
		}
	}
	args := handoff.Args{"stackId": id, "deleteVolumes": volumes}
	if requester != nil {
		args["requestedById"] = *requester
	}
	u.Dispatch(handoff.Job{Class: `App\Jobs\DeleteNodeStackJob`, Args: args, Queue: "high"})
	return nil
}

// Delete is DeleteNodeStackJob. A service that cannot be deleted keeps the stack, so a second try deletes the rest. wait tells that a
// service has an active operation; then nothing was deleted.
func Delete(ctx context.Context, s *apiwrite.Service, link nodelink.Link, id int64, requester *int64, volumes bool) (wait bool, err error) {
	var stack *models.NodeStack
	var services []*models.NodeWorkload
	if err := s.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		if stack, err = models.First[models.NodeStack](u.Ctx, "", "id=$1", id); err != nil || stack == nil {
			return err
		}
		services, err = models.List[models.NodeWorkload](u.Ctx, "id", "node_stack_id=$1", id)
		return err
	}); err != nil || stack == nil {
		return false, err
	}
	for _, service := range services {
		if active, err := workload.HasActiveOperation(ctx, s, service.ID); err != nil || active {
			return active, err
		}
	}
	var failures []string
	for _, service := range services {
		if err := workload.Delete(ctx, s, link, service.ID, requester, false, volumes); err != nil {
			reason := "Coolify could not delete it."
			if refusal, ok := refused(err); ok {
				reason = refusal.Message
			} else {
				log.Printf("nodestack: cannot delete service %s: %v", service.UUID, err)
			}
			failures = append(failures, text(service.StackService)+": "+reason)
		}
	}
	if len(failures) > 0 {
		return false, refuse("%s", strings.Join(failures, " "))
	}
	if err := workload.DeleteStackVolumes(ctx, s, link, stack, volumes); err != nil {
		return false, err
	}
	return false, s.InTx(ctx, func(u *apiwrite.Unit) error {
		if _, err := models.Lock[models.NodeCluster](u.Ctx, stack.NodeClusterID); err != nil {
			return err
		}
		stored, err := models.Lock[models.NodeStack](u.Ctx, id)
		if err != nil || stored == nil {
			return err
		}
		if err := models.Delete(u.Ctx, stored); err != nil {
			return err
		}
		_, err = nodenetwork.Queue(u, stack.NodeClusterID)
		return err
	})
}

// DeleteStopped tells the team that the stack still exists.
func DeleteStopped(ctx context.Context, s *apiwrite.Service, id int64, cause error) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		stack, err := models.First[models.NodeStack](u.Ctx, "", "id=$1", id)
		if err != nil || stack == nil {
			return err
		}
		reason := "The worker stopped before the end."
		if refusal, ok := refused(cause); ok {
			reason = refusal.Message
		} else if cause != nil {
			log.Printf("nodestack: cannot delete stack %s: %v", stack.UUID, cause)
		}
		u.Dispatch(handoff.Job{Class: `App\Notifications\Internal\GeneralNotification`, Args: handoff.Args{
			"notifiable": handoff.Model("Team", stack.TeamID), "success": false,
			"message": "The stack '" + stack.Name + "' could not be deleted. You can delete it again. Error: " + clusternode.Limit(reason, maxError),
		}})
		return nil
	})
}

// HasService tells whether the Compose file of its stack has the service of the workload.
func HasService(ctx context.Context, s *apiwrite.Service, id int64) (has bool, err error) {
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		service, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1 AND stack_service IS NOT NULL", id)
		if err != nil || service == nil || service.NodeStackID == nil {
			return err
		}
		stack, err := models.First[models.NodeStack](u.Ctx, "", "id=$1", *service.NodeStackID)
		if err != nil || stack == nil {
			return err
		}
		file, err := Parse(stack.ComposeRaw)
		if err != nil {
			return err
		}
		has = slices.ContainsFunc(file.running(), func(d definition) bool { return d.name == *service.StackService })
		return nil
	})
	return has, err
}
