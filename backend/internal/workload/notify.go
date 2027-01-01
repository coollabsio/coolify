package workload

import (
	"log"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/notify"
	"app/models"
)

// buildGroup starts the notification group of a deployment that a build started. The UUID of the build follows.
const buildGroup = "build:"

// notifyEnd tells the team once how a deployment ended. Only a deployment that a user or a webhook started has a group. An error here
// does not change the deployment.
func notifyEnd(u *apiwrite.Unit, operation *models.NodeOperation) {
	group := text(operation.NotificationGroup)
	if group == "" || strings.HasPrefix(group, StackGroup) || operation.NotifiedAt != nil || operation.NodeWorkloadID == nil || !clusternode.Final(operation.Status) || operation.Status == clusternode.Cancelled {
		return
	}
	notifyTeam(u, func() error {
		workload, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", *operation.NodeWorkloadID)
		if err != nil || workload == nil {
			return err
		}
		if operation.Status == clusternode.Succeeded && operation.CommandType == deployCommand && strings.TrimSpace(text(workload.PostDeploymentCommand)) != "" {
			u.Dispatch(handoff.Job{Class: `App\Jobs\RunNodePostDeploymentCommandJob`, Args: handoff.Args{"notificationGroup": group}})
		}
		if err := models.Update(u.Ctx, operation, apiwrite.M("notified_at", u.Now())); err != nil {
			return err
		}
		var commit *string
		if build, ok := strings.CutPrefix(group, buildGroup); ok {
			found, err := models.First[models.NodeBuild](u.Ctx, "", "uuid=$1", build)
			if err != nil {
				return err
			}
			if found != nil {
				commit = found.CommitSha
			}
		}
		class := "ClusterDeploymentFailed"
		if operation.Status == clusternode.Succeeded {
			class = "ClusterDeploymentSuccess"
		}
		return deploymentNotification(u, class, *operation.NodeWorkloadID, operation.UUID, "/deployment/", commit)
	})
}

// NotifyFailedBuild tells the team about a build that failed before its deployment. The caller just changed the build to failed.
func NotifyFailedBuild(u *apiwrite.Unit, build *models.NodeBuild) {
	if build.SkipDeploy {
		return
	}
	notifyTeam(u, func() error {
		return deploymentNotification(u, "ClusterDeploymentFailed", build.NodeWorkloadID, build.UUID, "/build/", build.CommitSha)
	})
}

func notifyTeam(u *apiwrite.Unit, fn func() error) {
	if err := u.Savepoint(fn); err != nil {
		log.Printf("workload: cannot notify the team about a deployment: %v", err)
	}
}

func deploymentNotification(u *apiwrite.Unit, class string, id int64, uuid, page string, commit *string) error {
	workload, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", id)
	if err != nil || workload == nil {
		return err
	}
	project, environment, err := location(u.Ctx, workload)
	if err != nil || project == nil || environment == nil {
		return err
	}
	settings, err := models.First[models.InstanceSettings](u.Ctx, "", "id=0")
	if err != nil || settings == nil {
		return err
	}
	u.Dispatch(handoff.Job{Class: `App\Notifications\Node\` + class, Args: handoff.Args{
		"notifiable": handoff.Model("Team", workload.TeamID), "resource": handoff.Model("NodeWorkload", workload.ID), "deployment_uuid": uuid,
		"deployment_url": notify.BaseURL(settings) + "/project/" + project.UUID + "/environment/" + environment.UUID + "/cluster-application/" + workload.UUID + page + uuid,
		"commitSha":      plain(commit),
	}})
	return nil
}
