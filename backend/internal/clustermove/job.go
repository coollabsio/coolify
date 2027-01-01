package clustermove

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/internal/clustermovedata"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/nodebuild"
	"app/internal/nodestack"
	"app/internal/phpvalue"
	"app/internal/workload"
	"app/models"
)

const (
	healthySeconds = 1800
	pollSeconds    = 5
)

// RunMoveJob is MoveV4ResourceToClusterJob::handle().
func RunMoveJob(ctx context.Context, d *live.Deps, moveID int64) error {
	s := d.Write
	var source *apiwrite.Record
	var server *models.Server
	var targetWorkload *models.NodeWorkload
	var stack *models.NodeStack
	var requester *int64
	var running bool
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		move, err := models.First[models.ClusterMove](u.Ctx, "", "id=$1", moveID)
		if err != nil || move == nil {
			return err
		}
		if move.Status != Running {
			return nil
		}
		running = true
		requester = move.RequestedByID
		source, err = sourceOfMove(u, move)
		if err != nil {
			return err
		}
		if source == nil || source.Raw("deleted_at") != nil {
			return nil
		}
		server, err = destinationServer(u, source)
		if err != nil {
			return err
		}
		if move.NodeStackID != nil {
			stack, err = models.First[models.NodeStack](u.Ctx, "", "id=$1", *move.NodeStackID)
			if err != nil {
				return err
			}
		}
		if move.NodeWorkloadID != nil {
			targetWorkload, err = models.First[models.NodeWorkload](u.Ctx, "", "id=$1", *move.NodeWorkloadID)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil || !running {
		return err
	}
	if source == nil || server == nil || (targetWorkload == nil && stack == nil) {
		return failMove(ctx, s, moveID, nil, "The v4 resource, the cluster resource, or the user of the move no longer exists.")
	}
	stopped := false
	fail := func(err error) error {
		var stoppedSource *apiwrite.Record
		if stopped {
			stoppedSource = source
		}
		return failMove(ctx, s, moveID, stoppedSource, err.Error())
	}
	logLine := func(line string) { _ = AddLog(ctx, s, moveID, line) }
	step := func(name, line string) {
		_, _ = UpdateMoveFields(ctx, s, moveID, apiwrite.M("step", name))
		logLine(line)
	}
	var build *models.NodeBuild
	move, _ := reloadMove(ctx, s, moveID)
	run := func() error {
		if targetWorkload != nil && nodebuild.Builds(targetWorkload) {
			started, err := startMoveBuild(ctx, s, targetWorkload.ID, requester)
			if err != nil {
				return err
			}
			build = started
			if build != nil {
				logLine("Building the image while the v4 resource runs.")
			}
		}
		step("copying", "First copy of the data while the v4 resource runs.")
		pairs, err := DataPairs(ctx, s, move)
		if err != nil {
			return err
		}
		if err := clustermovedata.CopyVolumes(ctx, s, move, server, pairs, logLine); err != nil {
			return err
		}
		if build != nil {
			step("building", "Waiting for the build of the image.")
			build, err = waitForBuild(ctx, s, build.ID)
			if err != nil {
				return err
			}
		}
		step("stopping", "Stopping the v4 resource. The downtime starts.")
		if err := stopV4(ctx, s, d.ServerEnv(), moveID, source); err != nil {
			return err
		}
		stopped = true
		step("final_copy", "Second copy of the data.")
		if pairs, err = DataPairs(ctx, s, move); err != nil {
			return err
		}
		if err := clustermovedata.CopyVolumes(ctx, s, move, server, pairs, logLine); err != nil {
			return err
		}
		step("deploying", "Deploying the cluster resource.")
		if stack != nil {
			if err := deployStack(ctx, s, stack.ID, requester); err != nil {
				return err
			}
			return waitUntilStackDeployed(ctx, s, stack.ID)
		}
		if build != nil && build.NodeWorkloadRevisionID != nil {
			if err := workload.DeployBuilt(ctx, s, build, *build.NodeWorkloadRevisionID); err != nil {
				return err
			}
			return waitUntilHealthy(ctx, s, targetWorkload.ID, build.ID)
		}
		if _, err := workload.Deploy(ctx, s, clusternode.Link(), targetWorkload.ID, requester); err != nil {
			return err
		}
		return waitUntilHealthy(ctx, s, targetWorkload.ID, 0)
	}
	err = func() error {
		defer clustermovedata.DeleteArchives(move)
		return run()
	}()
	if err != nil {
		return fail(err)
	}
	move, err = reloadMove(ctx, s, moveID)
	if err != nil {
		return err
	}
	source, _ = sourceInTx(ctx, s, move)
	if source == nil {
		return failMove(ctx, s, moveID, nil, "The v4 resource no longer exists.")
	}
	if stack != nil && (source.Model.Type == "application" || source.Model.Type == "service") {
		step("domains", "Moving the domains to the services of the stack.")
		if err := moveStackDomains(ctx, s, moveID, source, stack); err != nil {
			logLine("The domains could not move: " + err.Error() + " Set them on the Domains page of the cluster resource.")
		}
	} else if source != nil && source.Model.Type == "application" && targetWorkload != nil {
		step("domains", "Moving the domains to the cluster resource.")
		if err := moveApplicationDomains(ctx, s, moveID, source); err != nil {
			logLine("The domains could not move: " + err.Error() + " Set them on the Domains page of the cluster resource.")
		}
	}
	move, _ = reloadMove(ctx, s, moveID)
	if err := clustermovedata.CopyCertificates(ctx, s, move, server); err != nil {
		logLine("The certificates could not be copied from the v4 proxy: " + err.Error() + " The cluster orders them when DNS points to an ingress server.")
	}
	now := time.Now().UTC()
	if clock := d.Now; clock != nil {
		now = clock().UTC()
	}
	if _, err := UpdateMoveFields(ctx, s, moveID, apiwrite.M(
		"status", Completed, "step", nil, "completed_at", now, "purge_after", now.AddDate(0, 0, KeepDays),
	)); err != nil {
		return err
	}
	logLine(fmt.Sprintf("The move finished. The v4 resource stays stopped for %d days; Move back starts it again.", KeepDays))
	move, _ = reloadMove(ctx, s, moveID)
	if err := clustermovedata.StartForward(ctx, s, move); err != nil {
		logLine("The v4 proxy could not forward the domains: " + err.Error() + " Coolify tries again in 10 minutes.")
	}
	return nil
}

// MoveJobFailed is the failed() hook of MoveV4ResourceToClusterJob.
func MoveJobFailed(ctx context.Context, d *live.Deps, moveID int64, cause error) error {
	s := d.Write
	move, err := reloadMove(ctx, s, moveID)
	if err != nil || move == nil || move.Status != Running {
		return err
	}
	clustermovedata.DeleteArchives(move)
	var stopped *apiwrite.Record
	step := ""
	if move.Step != nil {
		step = *move.Step
	}
	if step == "final_copy" || step == "deploying" {
		stopped, err = sourceInTx(ctx, s, move)
		if err != nil {
			return err
		}
	}
	message := "The move worker stopped."
	if cause != nil {
		message = cause.Error()
	}
	return failMove(ctx, s, moveID, stopped, message)
}

func failMove(ctx context.Context, s *apiwrite.Service, moveID int64, stoppedSource *apiwrite.Record, message string) error {
	_, err := UpdateMoveFields(ctx, s, moveID, apiwrite.M("status", Failed, "error", message))
	if err != nil {
		return err
	}
	_ = AddLog(ctx, s, moveID, "The move failed: "+message)
	_ = AddLog(ctx, s, moveID, "The cluster resource stays, stopped. Delete it before you start the move again.")
	if stoppedSource == nil {
		return nil
	}
	move, err := reloadMove(ctx, s, moveID)
	if err != nil || move == nil {
		return err
	}
	if err := resumeV4Schedules(ctx, s, move, stoppedSource); err != nil {
		_ = AddLog(ctx, s, moveID, "The v4 resource could not start again: "+err.Error())
		return nil
	}
	if err := startV4(ctx, s, stoppedSource); err != nil {
		_ = AddLog(ctx, s, moveID, "The v4 resource could not start again: "+err.Error())
		return nil
	}
	_ = AddLog(ctx, s, moveID, "Started the v4 resource again.")
	return nil
}

func reloadMove(ctx context.Context, s *apiwrite.Service, moveID int64) (*models.ClusterMove, error) {
	var move *models.ClusterMove
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		move, err = models.First[models.ClusterMove](u.Ctx, "", "id=$1", moveID)
		return err
	})
	return move, err
}

func sourceInTx(ctx context.Context, s *apiwrite.Service, move *models.ClusterMove) (source *apiwrite.Record, err error) {
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		source, err = sourceOfMove(u, move)
		return err
	})
	return source, err
}

// UpdateMoveFields changes fields of a move in a short transaction.
func UpdateMoveFields(ctx context.Context, s *apiwrite.Service, moveID int64, values *apiwrite.Map) (*models.ClusterMove, error) {
	return UpdateMove(ctx, s, moveID, values)
}

// startMoveBuild creates a build of the cluster application that does not deploy when it succeeds.
func startMoveBuild(ctx context.Context, s *apiwrite.Service, workloadID int64, requester *int64) (*models.NodeBuild, error) {
	var build *models.NodeBuild
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		w, err := models.Lock[models.NodeWorkload](u.Ctx, workloadID)
		if err != nil || w == nil {
			return cmpOr(err, &workload.Refusal{Message: "The application no longer exists."})
		}
		if !nodebuild.Builds(w) {
			return nil
		}
		branch, commit := w.GitBranch, w.GitCommitSha
		switch {
		case nodebuild.UsesGit(w.SourceType) && (w.GitRepository == nil || *w.GitRepository == "" || branch == nil || *branch == ""):
			return &workload.Refusal{Message: "This application has no Git source to build."}
		case w.SourceType == nodebuild.Inline && (w.Dockerfile == nil || *w.Dockerfile == ""):
			return &workload.Refusal{Message: "This application has no Dockerfile to build."}
		}
		clusterID, err := workload.ClusterOf(u, workloadID)
		if err != nil {
			return err
		}
		if _, err := models.Lock[models.NodeCluster](u.Ctx, clusterID); err != nil {
			return err
		}
		builder, err := models.Exists[models.Node](u.Ctx, "node_cluster_id=$1 AND is_builder AND role IN ('worker','controller-worker')", clusterID)
		if err != nil {
			return err
		}
		if !builder {
			return &workload.Refusal{Message: "No server in this cluster has the builder role. Turn on builds for a server on the Servers tab of the cluster."}
		}
		active, err := models.List[models.NodeBuild](u.Ctx, "id", "node_workload_id=$1 AND status IN ('queued','running')", workloadID)
		if err != nil {
			return err
		}
		if len(active) > 0 {
			return &workload.Refusal{Message: "A build of the application is already running. Wait for the build to end, then start the move again."}
		}
		count, err := models.Count[models.NodeBuild](u.Ctx, "node_cluster_id=$1 AND status='queued' AND started_at IS NULL", clusterID)
		if err != nil {
			return err
		}
		if count >= 50 {
			return &workload.Refusal{Message: "The build queue of this cluster is full. Wait for a build to end, or cancel a waiting build."}
		}
		values := apiwrite.M(
			"node_workload_id", workloadID, "node_cluster_id", clusterID, "status", nodebuild.Queued, "skip_deploy", true,
			"requested_by_user_id", requester, "source_type", w.SourceType,
			"git_repository", w.GitRepository, "git_branch", branch, "commit_sha", commit,
			"base_directory", w.BaseDirectory, "dockerfile_location", w.DockerfileLocation, "dockerfile", w.Dockerfile,
		)
		build, err = models.Create[models.NodeBuild](u.Ctx, values)
		if err != nil {
			return err
		}
		class := `App\Jobs\DeployDockerfileWorkloadJob`
		if build.SourceType == nodebuild.Railpack || build.SourceType == nodebuild.Static {
			class = `App\Jobs\DeployRailpackWorkloadJob`
		}
		u.Dispatch(handoff.Job{Class: class, Args: handoff.Args{"buildId": build.ID}})
		return nil
	})
	return build, err
}

func sleepCtx(ctx context.Context, duration time.Duration) error {
	return phpvalue.Sleep(ctx, duration)
}

func waitForBuild(ctx context.Context, s *apiwrite.Service, buildID int64) (*models.NodeBuild, error) {
	deadline := time.Now().Add(healthySeconds * time.Second)
	for time.Now().Before(deadline) {
		var build *models.NodeBuild
		var err error
		err = s.InTx(ctx, func(u *apiwrite.Unit) error {
			build, err = models.First[models.NodeBuild](u.Ctx, "", "id=$1", buildID)
			return err
		})
		if err != nil {
			return nil, err
		}
		if build == nil {
			return nil, errors.New("The build of the cluster resource no longer exists.")
		}
		if build.Status == nodebuild.Succeeded && build.NodeWorkloadRevisionID != nil {
			return build, nil
		}
		if build.Status == nodebuild.Failed || build.Status == nodebuild.Cancelled {
			reason := ""
			if build.Error != nil {
				reason = *build.Error
			}
			if reason == "" {
				reason = "no reason reported"
			}
			return nil, errors.New("The build of the cluster resource failed: " + reason + ". Open its build log.")
		}
		if err := sleepCtx(ctx, pollSeconds*time.Second); err != nil {
			return nil, err
		}
	}
	return nil, fmt.Errorf("The build of the cluster resource did not finish within %d minutes.", healthySeconds/60)
}

func waitUntilHealthy(ctx context.Context, s *apiwrite.Service, workloadID, buildID int64) error {
	deadline := time.Now().Add(healthySeconds * time.Second)
	for time.Now().Before(deadline) {
		var status string
		var op *models.NodeOperation
		var build *models.NodeBuild
		err := s.InTx(ctx, func(u *apiwrite.Unit) error {
			w, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", workloadID)
			if err != nil || w == nil {
				return cmpOr(err, errors.New("the cluster resource no longer exists"))
			}
			status, err = workload.Status(u, w)
			if err != nil {
				return err
			}
			op, err = models.First[models.NodeOperation](u.Ctx, "id DESC", "node_workload_id=$1 AND command_type='workload.deploy.v1'", workloadID)
			if err != nil {
				return err
			}
			if buildID != 0 {
				build, err = models.First[models.NodeBuild](u.Ctx, "", "id=$1", buildID)
			}
			return err
		})
		if err != nil {
			return err
		}
		if status == "running" || status == "running:healthy" {
			return nil
		}
		if build != nil && (build.Status == nodebuild.Failed || build.Status == nodebuild.Cancelled) {
			return errors.New("The build of the cluster resource failed. Open its build log.")
		}
		if op != nil && (op.Status == clusternode.Failed || op.Status == clusternode.TimedOut || op.Status == clusternode.Cancelled) {
			reason := ""
			if op.Error != nil {
				reason = *op.Error
			}
			if reason == "" {
				reason = "no reason reported"
			}
			return errors.New("The deploy of the cluster resource failed: " + reason + ".")
		}
		if err := sleepCtx(ctx, pollSeconds*time.Second); err != nil {
			return err
		}
	}
	return fmt.Errorf("The cluster resource did not become healthy within %d minutes.", healthySeconds/60)
}

func deployStack(ctx context.Context, s *apiwrite.Service, stackID int64, requester *int64) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		if _, err := models.Lock[models.NodeStack](u.Ctx, stackID); err != nil {
			return err
		}
		_, err := nodestack.Deploy(u, stackID, requester)
		return err
	})
}

func waitUntilStackDeployed(ctx context.Context, s *apiwrite.Service, stackID int64) error {
	deadline := time.Now().Add(healthySeconds * time.Second)
	for time.Now().Before(deadline) {
		var status, failure string
		err := s.InTx(ctx, func(u *apiwrite.Unit) error {
			stack, err := models.First[models.NodeStack](u.Ctx, "", "id=$1", stackID)
			if err != nil || stack == nil {
				return cmpOr(err, errors.New("the cluster stack no longer exists"))
			}
			if stack.DeployStatus != nil {
				status = *stack.DeployStatus
			}
			if stack.DeployError != nil {
				failure = *stack.DeployError
			}
			return nil
		})
		if err != nil {
			return err
		}
		if status == nodestack.Deployed {
			return nil
		}
		if status == nodestack.Failed {
			if failure == "" {
				failure = "no reason reported"
			}
			return errors.New("The deploy of the stack failed: " + failure + ".")
		}
		if err := sleepCtx(ctx, pollSeconds*time.Second); err != nil {
			return err
		}
	}
	return fmt.Errorf("The stack was not deployed within %d minutes.", healthySeconds/60)
}

// PurgeMoved is PurgeMovedV4ResourcesJob::handle().
func PurgeMoved(ctx context.Context, d *live.Deps) error {
	s := d.Write
	var ids []int64
	if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		moves, err := models.List[models.ClusterMove](u.Ctx, "id", "status=$1 AND purge_after IS NOT NULL", Completed)
		if err != nil {
			return err
		}
		for _, move := range moves {
			ids = append(ids, move.ID)
		}
		return nil
	}); err != nil {
		return err
	}
	for _, id := range ids {
		if err := purgeOne(ctx, d, id); err != nil {
			// A failure of one move does not stop the others.
			log.Printf("clustermove: cannot delete the moved v4 resource of move %d: %v", id, err)
		}
	}
	return nil
}

func purgeOne(ctx context.Context, d *live.Deps, moveID int64) error {
	s := d.Write
	move, err := reloadMove(ctx, s, moveID)
	if err != nil || move == nil || move.Status != Completed {
		return err
	}
	deletesAt := DeletesAt(move)
	now := time.Now().UTC()
	if clock := d.Now; clock != nil {
		now = clock().UTC()
	}
	if deletesAt == nil || deletesAt.After(now) {
		if HasActiveForward(move) {
			return notifyWhileForwarding(ctx, s, move, deletesAt, now)
		}
		return nil
	}
	if err := clustermovedata.EndForward(ctx, s, move, "the v4 resource is deleted."); err != nil {
		return err
	}
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		fresh, err := models.Lock[models.ClusterMove](u.Ctx, moveID)
		if err != nil || fresh == nil || fresh.Status != Completed {
			return cmpOr(err, errors.New("the move changed"))
		}
		source, err := sourceOfMove(u, fresh)
		if err != nil {
			return err
		}
		if source != nil && source.Raw("deleted_at") == nil {
			if err := u.Delete(source); err != nil {
				return err
			}
			u.Dispatch(handoff.Job{Class: `App\Jobs\DeleteResourceJob`, Args: handoff.Args{
				"resource":      handoff.Model(handoff.ShortName(source.Model.Class), source.ID()),
				"deleteVolumes": true, "deleteConnectedNetworks": true, "deleteConfigurations": true,
				"dockerCleanup": true, "deleteBackups": false,
			}})
		}
		return models.Update(u.Ctx, fresh, apiwrite.M("status", Purged, "log", withLogLine(fresh, u.Now(), "Deleted the v4 resource and its volumes.")))
	})
}

func notifyWhileForwarding(ctx context.Context, s *apiwrite.Service, move *models.ClusterMove, deletesAt *time.Time, now time.Time) error {
	routes, err := clustermovedata.Routes(ctx, s, move)
	if err != nil {
		return err
	}
	hosts := []string{}
	for _, route := range routes {
		if !slices.Contains(hosts, route.Host) {
			hosts = append(hosts, route.Host)
		}
	}
	postponed := move.DeletePostponedAt == nil && move.PurgeAfter != nil && !move.PurgeAfter.After(now)
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		fresh, err := models.Lock[models.ClusterMove](u.Ctx, move.ID)
		if err != nil || fresh == nil || fresh.Status != Completed {
			return err
		}
		changed := apiwrite.M()
		mark := func(column, kind string, due bool) {
			if !due {
				return
			}
			changed.Set(column, now)
			u.Dispatch(handoff.Job{Class: `App\Notifications\Node\ClusterMoveDnsPending`, Args: handoff.Args{
				"notifiable": handoff.Model("Team", fresh.TeamID), "move": handoff.Model("ClusterMove", fresh.ID), "kind": kind, "hosts": hosts,
			}})
		}
		postponed = fresh.DeletePostponedAt == nil && postponed
		mark("delete_postponed_at", "delete_postponed", postponed)
		mark("delete_warned_at", "delete_soon", fresh.DeleteWarnedAt == nil && !deletesAt.After(now.AddDate(0, 0, DeleteWarningDays)))
		mark("certificate_warned_at", "certificates_expire", fresh.CertificateWarnedAt == nil && fresh.CertificatesExpireAt != nil &&
			!fresh.CertificatesExpireAt.After(now.AddDate(0, 0, CertificateWarningDays)))
		if postponed {
			changed.Set("log", withLogLine(fresh, u.Now(), "The v4 proxy still forwards the domains, so Coolify keeps the v4 resource until DNS points to the cluster, at the latest until "+
				deletesAt.Format("2006-01-02 15:04:05")+". Click Stop forwarding when DNS is changed."))
		}
		if changed.Len() == 0 {
			return nil
		}
		return models.Update(u.Ctx, fresh, changed)
	})
}

func withLogLine(move *models.ClusterMove, now time.Time, line string) string {
	line = now.Format("15:04:05") + " " + line
	if move.Log == nil || *move.Log == "" {
		return line
	}
	return *move.Log + "\n" + line
}
