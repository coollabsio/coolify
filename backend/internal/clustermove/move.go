package clustermove

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clustermovedata"
	"app/internal/clusternode"
	"app/internal/deployqueue"
	"app/internal/dns"
	"app/internal/handoff"
	"app/internal/lifecycle"
	"app/internal/nodebuild"
	"app/internal/nodedns"
	"app/internal/nodenetwork"
	"app/internal/noderuntime"
	"app/internal/nodestack"
	"app/internal/phpvalue"
	"app/internal/serverstate"
	"app/internal/stopping"
	"app/internal/workload"
	"app/models"
)

// SupportsSource tells whether a v4 resource can move to a cluster: an application, a service, or
// one of the eight standalone database types.
func SupportsSource(source *apiwrite.Record) bool {
	if source == nil {
		return false
	}
	return source.Model.Type == "application" || source.Model.Type == "service" || databaseEngine(source.Model.Type) != nil
}

// SourceOfMove loads the v4 resource of a move, also when it is in the trash.
func SourceOfMove(u *apiwrite.Unit, move *models.ClusterMove) (*apiwrite.Record, error) {
	return sourceOfMove(u, move)
}

// Reasons is a move whose check failed. Reasons are the texts for the dialog.
type Reasons struct{ Reasons []string }

func (r *Reasons) Error() string { return strings.Join(r.Reasons, " ") }

// Authorize checks the rights that a move needs: update and delete on the v4 resource, write in
// the target environment, and placeResource on the selected server.
func Authorize(u *apiwrite.Unit, source *apiwrite.Record, environment *models.Environment, targetNode *models.Node, actor clusternode.Actor) error {
	if actor == nil {
		return nil
	}
	var projectID, team int64
	var projectUUID, envUUID string
	if err := u.Tx.QueryRowContext(u.Ctx, `SELECT p.id,p.uuid,p.team_id,e.uuid FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1`,
		environment.ID).Scan(&projectID, &projectUUID, &team, &envUUID); err != nil {
		return err
	}
	sourceTeam, err := teamOfSource(u, source)
	if err != nil {
		return err
	}
	if team != sourceTeam {
		return &workload.Refusal{Message: "The environment does not belong to the team of this resource."}
	}
	denied := &workload.Refusal{Message: "This action is unauthorized.", Denied: true}
	if !actor.Allows(clusternode.Write, projectUUID, envUUID, source.UUID()) {
		return denied
	}
	if !actor.Allows(clusternode.Delete, projectUUID, envUUID, source.UUID()) {
		return denied
	}
	if !actor.Allows(clusternode.Write, projectUUID, envUUID, "") {
		return denied
	}
	if targetNode != nil {
		allowed, err := clusternode.PlaceResource(u.Ctx, actor, targetNode.ID)
		if err != nil {
			return err
		}
		if !allowed {
			return &workload.Refusal{Message: "You cannot place resources on this server.", Denied: true}
		}
	}
	return nil
}

// AuthorizeUnit runs Authorize in its own short transaction.
func AuthorizeUnit(ctx context.Context, s *apiwrite.Service, source *apiwrite.Record, environment *models.Environment, targetNode *models.Node, actor clusternode.Actor) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error { return Authorize(u, source, environment, targetNode, actor) })
}

// Check returns the reasons why the resource cannot move, empty when it can. Nothing changes.
func Check(ctx context.Context, u *apiwrite.Unit, source *apiwrite.Record, cluster *models.NodeCluster, targetNode *models.Node, actor clusternode.Actor, requester *int64) ([]string, error) {
	if targetNode != nil && (targetNode.NodeClusterID == nil || *targetNode.NodeClusterID != cluster.ID) {
		return []string{"The selected server is not in this cluster."}, nil
	}
	latest, err := models.First[models.ClusterMove](u.Ctx, "id DESC", "source_type=$1 AND source_id=$2", source.Model.Class, source.ID())
	if err != nil {
		return nil, err
	}
	if latest != nil && (latest.Status == Running || latest.Status == Completed) {
		return []string{"This resource has a move to a cluster already. Open the cluster resource, or use Move back first."}, nil
	}
	team, err := teamOfSource(u, source)
	if err != nil {
		return nil, err
	}
	if cluster.TeamID != team {
		return []string{"The cluster does not belong to the team of this resource."}, nil
	}
	reasons := []string{}
	if !nodenetwork.AcceptsNewResources(cluster) {
		reasons = append(reasons, "The cluster network is not ready.")
	}
	if stackSupports(source) {
		more, err := stackCheck(ctx, u, source, cluster, targetNode, requester, actor)
		if err != nil {
			return nil, err
		}
		return append(reasons, more...), nil
	}
	if source.Model.Type == "application" {
		more, err := applicationReasons(u, source)
		if err != nil {
			return nil, err
		}
		reasons = append(reasons, more...)
	} else if databaseEngine(source.Model.Type) == nil {
		reasons = append(reasons, "This database type does not run on a cluster.")
	}
	if len(reasons) > 0 {
		return reasons, nil
	}
	architectures, err := moveArchitectures(ctx, u, source, cluster)
	if err != nil {
		if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
			return []string{refusal.Message}, nil
		}
		return nil, err
	}
	var nodeID *int64
	if targetNode != nil {
		nodeID = &targetNode.ID
	}
	node, err := workload.SelectNode(u, cluster, nodeID, actor, architectures)
	if err != nil {
		if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
			return []string{refusal.Message}, nil
		}
		return nil, err
	}
	sources, err := dataSources(u, source)
	if err != nil {
		return nil, err
	}
	if len(sources) > 0 {
		if supported, _ := clusternode.Supports(node, VolumeImport); !supported {
			reasons = append(reasons, "The server "+node.Name+" cannot receive the data of the volumes. Upgrade Sentinel on the server to a version with "+VolumeImport+".")
		}
	}
	if len(sources) > 32 {
		reasons = append(reasons, "A cluster resource can have at most 32 volumes.")
	}
	return reasons, nil
}

func applicationReasons(u *apiwrite.Unit, source *apiwrite.Record) ([]string, error) {
	buildPack := source.Text("build_pack")
	if buildPack == "nixpacks" {
		return []string{"Nixpacks applications cannot move to a cluster. Change the build pack to Railpack or Dockerfile, deploy the application once, and move it then."}, nil
	}
	if apiwrite.Bool(source.Get("is_archive_source")) {
		return []string{"Static archive applications cannot move to a cluster yet."}, nil
	}
	reasons := []string{}
	if buildPack != "dockerimage" && !isDockerfileInline(source) {
		if err := validateGitSource(u, source); err != nil {
			reasons = append(reasons, err.Error())
		}
	}
	if custom := source.Text("custom_docker_run_options"); strings.TrimSpace(custom) != "" {
		if _, err := noderuntime.ParseDockerRunOptions(custom); err != nil {
			reasons = append(reasons, "Custom Docker options: "+err.Error())
		}
	}
	return reasons, nil
}

func validateGitSource(u *apiwrite.Unit, source *apiwrite.Record) error {
	repository, credential, err := v4GitSource(u, source)
	if err != nil {
		return err
	}
	if strings.Contains(repository, "@") {
		if parsed, err := parseRepoURL(repository); err == nil && parsed.User != nil {
			if _, hasPassword := parsed.User.Password(); hasPassword {
				return errors.New("Remove the user name and password from the repository URL.")
			}
		}
	}
	isHTTPS := strings.HasPrefix(strings.ToLower(repository), "https://")
	if credential.PrivateKey == nil && credential.GithubApp == nil && credential.GitlabApp == nil && credential.GiteaApp == nil {
		if !isHTTPS {
			return errors.New("A public repository needs an https:// URL.")
		}
		return nil
	}
	if credential.PrivateKey != nil {
		if _, err := parseRepoURL(repository); err != nil {
			return errors.New("The repository URL is not valid.")
		}
		if isHTTPS {
			return errors.New("A deploy key needs an SSH repository URL.")
		}
		return nil
	}
	if !isHTTPS {
		return errors.New("A Git source needs an https:// repository URL.")
	}
	if _, err := parseRepoURL(repository); err != nil {
		return errors.New("The repository URL is not valid.")
	}
	return nil
}

func parseRepoURL(value string) (*url.URL, error) {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Hostname() == "" {
		return nil, errors.New("The repository URL is not valid.")
	}
	return parsed, nil
}

// moveArchitectures are the CPU architectures that the placement must match.
func moveArchitectures(ctx context.Context, u *apiwrite.Unit, source *apiwrite.Record, cluster *models.NodeCluster) ([]string, error) {
	if source.Model.Type == "application" && source.Text("build_pack") != "dockerimage" {
		return nodebuild.BuilderArchitectures(ctx, cluster.ID)
	}
	image, err := qualifiedV4Image(source)
	if err != nil {
		return nil, err
	}
	if err := u.Commit(); err != nil {
		return nil, err
	}
	found, err := workload.Architectures(ctx, u.Service, []string{image})
	if err != nil {
		return nil, err
	}
	return found[image], nil
}

// Move creates the stopped cluster resource and the move record, and starts the move job.
func Move(ctx context.Context, s *apiwrite.Service, source *apiwrite.Record, cluster *models.NodeCluster, environment *models.Environment, targetNode *models.Node, actor clusternode.Actor, requester *int64) (move *models.ClusterMove, err error) {
	if err := AuthorizeUnit(ctx, s, source, environment, targetNode, actor); err != nil {
		return nil, err
	}
	var reasons []string
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		reasons, err = Check(ctx, u, source, cluster, targetNode, actor, requester)
		return err
	})
	if err != nil {
		return nil, err
	}
	if len(reasons) > 0 {
		return nil, &Reasons{Reasons: reasons}
	}
	var lost []string
	if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		lost, err = lostSettings(u, source)
		return err
	}); err != nil {
		return nil, err
	}
	if lost == nil {
		lost = []string{}
	}
	isStack := stackSupports(source)
	var workloadCreated *models.NodeWorkload
	var stackCreated *models.NodeStack
	// A failed start must not leave a cluster resource without a move.
	defer func() {
		if err != nil {
			discard(context.WithoutCancel(ctx), s, workloadCreated, stackCreated, requester)
		}
	}()
	switch {
	case isStack:
		stackCreated, err = stackCreate(ctx, s, source, environment, cluster, targetNode, requester, actor)
	case source.Model.Type == "application":
		workloadCreated, err = createApplication(ctx, s, source, environment, cluster, targetNode, actor)
	default:
		workloadCreated, err = createDatabase(ctx, s, source, environment, cluster, targetNode, actor)
	}
	if err != nil {
		if reasons, ok := reasonsOf(err); ok {
			return nil, reasons
		}
		return nil, err
	}
	if workloadCreated != nil && source.Model.Type == "application" {
		if err := applyApplicationOptions(ctx, s, source, workloadCreated.ID, actor, requester); err != nil {
			if reasons, ok := reasonsOf(err); ok {
				return nil, reasons
			}
			return nil, err
		}
	}
	if workloadCreated != nil && databaseEngine(source.Model.Type) != nil && apiwrite.Bool(source.Get("enable_ssl")) {
		if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
			enabled := true
			mode := source.Text("ssl_mode")
			var modePtr *string
			if strings.TrimSpace(mode) != "" {
				modePtr = &mode
			}
			err := workload.SaveSSL(u, workloadCreated.ID, workload.SSLChange{Enabled: &enabled, Mode: modePtr})
			if invalid, ok := errors.AsType[*workload.Invalid](err); ok {
				return &workload.Refusal{Message: invalid.Error()}
			}
			return err
		}); err != nil {
			if reasons, ok := reasonsOf(err); ok {
				return nil, reasons
			}
			return nil, err
		}
	}
	moveName := ""
	teamID := int64(0)
	var workloadID, stackID *int64
	if stackCreated != nil {
		moveName, teamID, stackID = stackCreated.Name, stackCreated.TeamID, &stackCreated.ID
	} else if workloadCreated != nil {
		moveName, teamID, workloadID = workloadCreated.Name, workloadCreated.TeamID, &workloadCreated.ID
	}
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		now := u.Now()
		logLine := fmt.Sprintf("%s Created the cluster resource %s.", now.Format("15:04:05"), moveName)
		if isStack {
			logLine = fmt.Sprintf("%s Created the cluster stack %s.", now.Format("15:04:05"), moveName)
		}
		created, err := models.Create[models.ClusterMove](u.Ctx, apiwrite.M(
			"uuid", phpvalue.UUID(), "team_id", teamID, "source_type", source.Model.Class, "source_id", source.ID(),
			"source_uuid", source.UUID(), "source_name", source.Text("name"),
			"node_workload_id", workloadID, "node_stack_id", stackID, "node_cluster_id", cluster.ID,
			"requested_by_id", requester, "status", Running, "step", "copying", "lost_settings", lost, "log", logLine,
		))
		if err != nil {
			return err
		}
		move = created
		u.Dispatch(handoff.Job{Class: `App\Jobs\MoveV4ResourceToClusterJob`, Queue: "high", Args: handoff.Args{"moveId": created.ID}})
		return nil
	})
	return move, err
}

// discard deletes the cluster resource of a move that did not start. It never ran, so no server has a part of it.
func discard(ctx context.Context, s *apiwrite.Service, created *models.NodeWorkload, stack *models.NodeStack, requester *int64) {
	var err error
	if created != nil {
		err = workload.Delete(ctx, s, clusternode.Link(), created.ID, requester, true, true)
	}
	if stack != nil {
		_, err = nodestack.Delete(ctx, s, clusternode.Link(), stack.ID, requester, true)
	}
	if err != nil {
		log.Printf("clustermove: cannot delete the resource of a move that did not start: %v", err)
	}
}

// reasonsOf gives the reasons for the dialog of a creation error.
func reasonsOf(err error) (*Reasons, bool) {
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		return &Reasons{Reasons: []string{refusal.Message}}, true
	}
	if invalid, ok := errors.AsType[*workload.Invalid](err); ok {
		return &Reasons{Reasons: []string{invalid.Error()}}, true
	}
	if invalid, ok := errors.AsType[*noderuntime.Invalid](err); ok {
		return &Reasons{Reasons: []string{invalid.Error()}}, true
	}
	if reasons, ok := errors.AsType[*Reasons](err); ok {
		return reasons, true
	}
	return nil, false
}

// UpdateMove changes fields of a move, in a short transaction, and returns the fresh move.
func UpdateMove(ctx context.Context, s *apiwrite.Service, moveID int64, values *apiwrite.Map) (*models.ClusterMove, error) {
	var move *models.ClusterMove
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		move, err = models.Lock[models.ClusterMove](u.Ctx, moveID)
		if err != nil || move == nil {
			return cmpOr(err, errors.New("the move no longer exists"))
		}
		return models.Update(u.Ctx, move, values)
	})
	return move, err
}

func cmpOr(err error, fallback error) error {
	if err != nil {
		return err
	}
	return fallback
}

// AddLog appends a timestamped line to the move log.
func AddLog(ctx context.Context, s *apiwrite.Service, moveID int64, line string) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		move, err := models.Lock[models.ClusterMove](u.Ctx, moveID)
		if err != nil || move == nil {
			return err
		}
		stamp := u.Now().Format("15:04:05")
		text := strings.TrimSpace(apiwrite.String(moveValue(move, "log")))
		if text != "" {
			text += "\n"
		}
		text += stamp + " " + line
		return models.Update(u.Ctx, move, apiwrite.M("log", text))
	})
}

func moveValue(move *models.ClusterMove, field string) any {
	switch field {
	case "log":
		if move.Log == nil {
			return nil
		}
		return *move.Log
	}
	return nil
}

// MoveBack starts the v4 resource again and stops the cluster resource.
func MoveBack(ctx context.Context, s *apiwrite.Service, move *models.ClusterMove, requester *int64, actor clusternode.Actor) error {
	var source *apiwrite.Record
	var stack *models.NodeStack
	var target *models.NodeWorkload
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		fresh, err := models.First[models.ClusterMove](u.Ctx, "", "id=$1", move.ID)
		if err != nil {
			return err
		}
		if fresh == nil {
			return &workload.Refusal{Message: "This move no longer exists."}
		}
		*move = *fresh
		source, err = sourceOfMove(u, move)
		if err != nil {
			return err
		}
		if move.Status != Completed || source == nil || source.Raw("deleted_at") != nil {
			return &workload.Refusal{Message: "This move cannot go back: it did not finish, or the v4 resource was deleted."}
		}
		env := currentEnvironment(u, source)
		if env == nil {
			return &workload.Refusal{Message: "This move cannot go back: the environment of the v4 resource does not exist."}
		}
		projectUUID, environmentUUID, err := environmentLocation(u, env.ID)
		if err != nil {
			return err
		}
		if actor != nil && !actor.Allows(clusternode.Write, projectUUID, environmentUUID, source.UUID()) {
			return &workload.Refusal{Message: "This action is unauthorized.", Denied: true}
		}
		if move.NodeStackID != nil {
			stack, err = models.First[models.NodeStack](u.Ctx, "", "id=$1", *move.NodeStackID)
			if err != nil {
				return err
			}
			if stack != nil && actor != nil {
				allowed, err := clusternode.AllowsStack(u.Ctx, actor, clusternode.Write, stack.ID)
				if err != nil {
					return err
				}
				if !allowed {
					return &workload.Refusal{Message: "This action is unauthorized.", Denied: true}
				}
			}
		}
		if move.NodeWorkloadID != nil {
			target, err = models.First[models.NodeWorkload](u.Ctx, "", "id=$1", *move.NodeWorkloadID)
			if err != nil {
				return err
			}
			if target != nil && actor != nil {
				allowed, err := clusternode.AllowsWorkload(u.Ctx, actor, clusternode.Write, target.ID)
				if err != nil {
					return err
				}
				if !allowed {
					return &workload.Refusal{Message: "This action is unauthorized.", Denied: true}
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := clustermovedata.EndForward(ctx, s, move, "the resource moved back."); err != nil {
		return err
	}
	if stack != nil {
		err = s.InTx(ctx, func(u *apiwrite.Unit) error {
			services, err := nodestack.Services(u.Ctx, stack.ID)
			if err != nil {
				return err
			}
			for _, service := range services {
				if service.Domains != nil || service.DomainRoutes != nil {
					if err := models.Update(u.Ctx, service, apiwrite.M("domains", nil, "domain_routes", nil)); err != nil {
						return err
					}
				}
			}
			_, err = nodenetwork.Queue(u, stack.NodeClusterID)
			return err
		})
		if err != nil {
			return err
		}
		if _, err := nodestackStop(ctx, s, stack.ID, requester); err != nil {
			return err
		}
	}
	if target != nil {
		err = s.InTx(ctx, func(u *apiwrite.Unit) error {
			if source.Model.Type == "application" && (target.Domains != nil || target.DomainRoutes != nil) {
				if err := models.Update(u.Ctx, target, apiwrite.M("domains", nil, "domain_routes", nil)); err != nil {
					return err
				}
				clusterID, err := workload.ClusterOf(u, target.ID)
				if err != nil {
					return err
				}
				if _, err := nodenetwork.Queue(u, clusterID); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		if target.DesiredState == workload.Running {
			if _, err := workload.Stop(ctx, s, target.ID, requester); err != nil {
				return err
			}
		}
	}
	// Give the v4 domains back and queue their DNS records.
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		restored := false
		if move.V4Domains != nil && (source.Model.Type == "service" || (source.Model.Type == "application" && source.Text("build_pack") == "dockercompose")) {
			raw, err := move.V4Domains.Open(u.Crypt)
			if err != nil {
				return err
			}
			decoded, err := apiwrite.Decode([]byte(raw))
			if err != nil {
				return err
			}
			if err := stackRestoreV4Domains(u, source, decoded); err != nil {
				return err
			}
			restored = true
		}
		queueDNS := restored
		if source.Model.Type == "application" && move.V4FQDN != nil && strings.TrimSpace(*move.V4FQDN) != "" {
			fresh, err := loadSource(u, source.Model.Class, source.ID(), false)
			if err != nil || fresh == nil {
				return err
			}
			if err := fresh.Fill(apiwrite.M("fqdn", *move.V4FQDN)); err != nil {
				return err
			}
			if err := u.Save(fresh); err != nil {
				return err
			}
			queueDNS = true
		}
		if queueDNS {
			fresh, err := sourceOfMove(u, move)
			if err == nil && fresh != nil {
				team, err := teamOfSource(u, fresh)
				if err != nil {
					return err
				}
				if _, err := dns.New(u).Resource(fresh, team, true).QueueAutomatic(nil); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := resumeV4Schedules(ctx, s, move, source); err != nil {
		return err
	}
	if err := startV4(ctx, s, source); err != nil {
		return err
	}
	_, err = UpdateMove(ctx, s, move.ID, apiwrite.M("status", MovedBack, "step", nil, "purge_after", nil))
	if err != nil {
		return err
	}
	return AddLog(ctx, s, move.ID, "Moved back: the v4 resource runs again, and the cluster resource is stopped.")
}

// currentEnvironment loads the environment of a v4 source with its project.
func currentEnvironment(u *apiwrite.Unit, source *apiwrite.Record) *models.Environment {
	env, _ := models.First[models.Environment](u.Ctx, "", "id=$1", source.Raw("environment_id"))
	return env
}

// environmentLocation gives the project and environment UUIDs of an environment.
func environmentLocation(u *apiwrite.Unit, environmentID int64) (projectUUID, environmentUUID string, err error) {
	err = u.Tx.QueryRowContext(u.Ctx, `SELECT p.uuid,e.uuid FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1`, environmentID).
		Scan(&projectUUID, &environmentUUID)
	return
}

func nodestackStop(ctx context.Context, s *apiwrite.Service, stackID int64, requester *int64) (*workload.Changed, error) {
	return nodestack.Stop(ctx, s, stackID, requester)
}

// StopForwarding ends the forward from the v4 proxy manually.
func StopForwarding(ctx context.Context, s *apiwrite.Service, move *models.ClusterMove, name string) error {
	if !HasActiveForward(move) {
		return &workload.Refusal{Message: "The v4 proxy does not forward the domains of this resource."}
	}
	return clustermovedata.EndForward(ctx, s, move, "stopped by "+name+".")
}

// HasActiveForward tells whether the v4 proxy forwards the domains of the move.
func HasActiveForward(move *models.ClusterMove) bool { return move != nil && move.HasActiveForward() }

// CanMoveBack tells whether a move can go back: it completed and the v4 resource still exists.
func CanMoveBack(ctx context.Context, u *apiwrite.Unit, move *models.ClusterMove) (bool, error) {
	if move == nil || move.Status != Completed || move.SourceType == "" {
		return false, nil
	}
	source, err := sourceOfMove(u, move)
	if err != nil {
		return false, err
	}
	return source != nil && source.Raw("deleted_at") == nil, nil
}

// DeletesAt is ClusterMove::deletesAt(): when Coolify deletes the v4 resource.
func DeletesAt(move *models.ClusterMove) *time.Time {
	if move == nil {
		return nil
	}
	return move.DeletesAt()
}

// stopV4 pauses the scheduled work and stops the v4 containers.
func stopV4(ctx context.Context, s *apiwrite.Service, env *serverstate.Env, moveID int64, source *apiwrite.Record) error {
	paused := apiwrite.M("tasks", []any{}, "backups", []any{}, "auto_deploy", nil)
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		move, err := models.Lock[models.ClusterMove](u.Ctx, moveID)
		if err != nil || move == nil {
			return cmpOr(err, errors.New("the move no longer exists"))
		}
		var tasks, backups []any
		switch source.Model.Type {
		case "service":
			taskIDs, err := models.Pluck[models.ScheduledTask, int64](u.Ctx, "id", "id", "service_id=$1 AND enabled", source.ID())
			if err != nil {
				return err
			}
			for _, id := range taskIDs {
				tasks = append(tasks, id)
			}
			if len(taskIDs) > 0 {
				if _, err := u.Tx.ExecContext(u.Ctx, "UPDATE scheduled_tasks SET enabled=false WHERE id=ANY($1)", taskIDs); err != nil {
					return err
				}
			}
			partIDs, err := models.Pluck[models.ServiceDatabase, int64](u.Ctx, "id", "id", "service_id=$1 AND deleted_at IS NULL", source.ID())
			if err != nil {
				return err
			}
			if len(partIDs) > 0 {
				backupIDs, err := models.Pluck[models.ScheduledDatabaseBackup, int64](u.Ctx, "id", "id", "database_type=$1 AND database_id=ANY($2) AND enabled", `App\Models\ServiceDatabase`, partIDs)
				if err != nil {
					return err
				}
				for _, id := range backupIDs {
					backups = append(backups, id)
				}
				if len(backupIDs) > 0 {
					if _, err := u.Tx.ExecContext(u.Ctx, "UPDATE scheduled_database_backups SET enabled=false WHERE id=ANY($1)", backupIDs); err != nil {
						return err
					}
				}
			}
		case "application":
			taskIDs, err := models.Pluck[models.ScheduledTask, int64](u.Ctx, "id", "id", "application_id=$1 AND enabled", source.ID())
			if err != nil {
				return err
			}
			for _, id := range taskIDs {
				tasks = append(tasks, id)
			}
			if len(taskIDs) > 0 {
				if _, err := u.Tx.ExecContext(u.Ctx, "UPDATE scheduled_tasks SET enabled=false WHERE id=ANY($1)", taskIDs); err != nil {
					return err
				}
			}
			autoDeploy, err := models.Exists[models.ApplicationSetting](u.Ctx, "application_id=$1 AND is_auto_deploy_enabled", source.ID())
			if err != nil {
				return err
			}
			if autoDeploy {
				if _, err := u.Tx.ExecContext(u.Ctx, "UPDATE application_settings SET is_auto_deploy_enabled=false WHERE application_id=$1", source.ID()); err != nil {
					return err
				}
				paused.Set("auto_deploy", true)
			}
		default:
			backupIDs, err := models.Pluck[models.ScheduledDatabaseBackup, int64](u.Ctx, "id", "id", "database_type=$1 AND database_id=$2 AND enabled", source.Model.Class, source.ID())
			if err != nil {
				return err
			}
			for _, id := range backupIDs {
				backups = append(backups, id)
			}
			if len(backupIDs) > 0 {
				if _, err := u.Tx.ExecContext(u.Ctx, "UPDATE scheduled_database_backups SET enabled=false WHERE id=ANY($1)", backupIDs); err != nil {
					return err
				}
			}
		}
		paused.Set("tasks", tasks)
		paused.Set("backups", backups)
		return models.Update(u.Ctx, move, apiwrite.M("paused_v4_settings", paused))
	})
	if err != nil {
		return err
	}
	stops := stopping.Deps{Env: env}
	switch source.Model.Type {
	case "application":
		app, err := stopping.LoadApplication(ctx, stops, source.ID())
		if err != nil {
			return err
		}
		if app != nil {
			_, err = stops.Application(ctx, app, stopping.ApplicationOptions{DockerCleanup: true})
			if err != nil {
				return err
			}
		}
	case "service":
		res, err := stopping.LoadResource(ctx, env.DB, "Service", source.ID(), nil)
		if err != nil {
			return err
		}
		if res != nil {
			if _, err := stops.Service(ctx, res, false, true); err != nil {
				return err
			}
		}
	default:
		class := strings.TrimPrefix(source.Model.Class, `App\Models\`)
		res, err := stopping.LoadResource(ctx, env.DB, class, source.ID(), nil)
		if err != nil {
			return err
		}
		if res != nil {
			if _, err := stops.Database(ctx, res, stopping.DatabaseOptions{DockerCleanup: true}); err != nil {
				return err
			}
		}
	}
	return nil
}

// resumeV4Schedules enables the scheduled work that stopV4 paused.
func resumeV4Schedules(ctx context.Context, s *apiwrite.Service, move *models.ClusterMove, source *apiwrite.Record) error {
	if move.PausedV4Settings == nil {
		return nil
	}
	decoded := move.PausedV4Settings.Decode()
	settings := anyMap(decoded)
	tasks := int64List(settings["tasks"])
	backups := int64List(settings["backups"])
	autoDeploy := isTrue(settings["auto_deploy"])
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		if len(tasks) > 0 {
			if _, err := u.Tx.ExecContext(u.Ctx, "UPDATE scheduled_tasks SET enabled=true WHERE id=ANY($1)", tasks); err != nil {
				return err
			}
		}
		if len(backups) > 0 {
			if _, err := u.Tx.ExecContext(u.Ctx, "UPDATE scheduled_database_backups SET enabled=true WHERE id=ANY($1)", backups); err != nil {
				return err
			}
		}
		if autoDeploy && source.Model.Type == "application" {
			if _, err := u.Tx.ExecContext(u.Ctx, "UPDATE application_settings SET is_auto_deploy_enabled=true WHERE application_id=$1", source.ID()); err != nil {
				return err
			}
		}
		moveFresh, err := models.Lock[models.ClusterMove](u.Ctx, move.ID)
		if err == nil && moveFresh != nil {
			err = models.Update(u.Ctx, moveFresh, apiwrite.M("paused_v4_settings", nil))
		}
		return err
	})
}

func int64List(value any) []int64 {
	out := []int64{}
	for _, item := range anyList(value) {
		if n := apiwrite.Int(item); n != 0 {
			out = append(out, n)
		}
	}
	return out
}

// startV4 starts the v4 resource again: a deployment of an application, the start of a database or service.
func startV4(ctx context.Context, s *apiwrite.Service, source *apiwrite.Record) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		fresh, err := loadSource(u, source.Model.Class, source.ID(), false)
		if err != nil || fresh == nil {
			return err
		}
		switch source.Model.Type {
		case "application":
			app, err := models.Of[models.Application](fresh)
			if err != nil {
				return err
			}
			uuid, err := apiwrite.NewPublicID()
			if err != nil {
				return err
			}
			_, err = deployqueue.Queue(u, deployqueue.Request{Application: app, UUID: uuid, RestartOnly: true, SkipLimits: true})
			return err
		case "service":
			service, err := models.Of[models.Service](fresh)
			if err != nil {
				return err
			}
			if err := lifecycle.QueueServiceStart(u, service); err != nil {
				if refusal, ok := errors.AsType[*lifecycle.Refusal](err); ok && refusal.Reason == lifecycle.Already {
					return nil
				}
				return err
			}
			return nil
		default:
			if err := lifecycle.StartDatabase(u, fresh); err != nil {
				if refusal, ok := errors.AsType[*lifecycle.Refusal](err); ok && (refusal.Reason == lifecycle.Already || refusal.Reason == lifecycle.Busy) {
					return nil
				}
				return err
			}
			return nil
		}
	})
}

// moveApplicationDomains moves the domains of a v4 application to the cluster application.
func moveApplicationDomains(ctx context.Context, s *apiwrite.Service, moveID int64, source *apiwrite.Record) error {
	var previous []string
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		team, err := teamOfSource(u, source)
		if err != nil {
			return err
		}
		manager := dns.New(u)
		res := manager.Resource(source, team, true)
		hosts, err := res.Hostnames()
		if err != nil {
			return err
		}
		previous = hosts
		fqdn := source.Text("fqdn")
		move, err := models.Lock[models.ClusterMove](u.Ctx, moveID)
		if err != nil || move == nil {
			return err
		}
		if err := models.Update(u.Ctx, move, apiwrite.M("v4_fqdn", nullableString(fqdn))); err != nil {
			return err
		}
		_, err = u.Tx.ExecContext(u.Ctx, "UPDATE applications SET fqdn=NULL WHERE id=$1", source.ID())
		return err
	})
	if err != nil {
		return err
	}
	if err := releaseV4DNSRecords(ctx, s, moveID, source, previous); err != nil {
		return err
	}
	var targetID int64
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		move, err := models.First[models.ClusterMove](u.Ctx, "", "id=$1", moveID)
		if err != nil || move == nil || move.NodeWorkloadID == nil {
			return err
		}
		targetID = *move.NodeWorkloadID
		server, err := destinationServer(u, source)
		if err != nil {
			return err
		}
		routes, err := applicationRoutes(u, source, server)
		if err != nil {
			return err
		}
		if len(routes) == 0 {
			return nil
		}
		return saveWorkloadRoutes(u, targetID, routes)
	})
	if err != nil {
		return err
	}
	return nil
}

// moveStackDomains moves the domains of each service of a stack.
func moveStackDomains(ctx context.Context, s *apiwrite.Service, moveID int64, source *apiwrite.Record, stack *models.NodeStack) error {
	var routes map[string][]Route
	var previous []string
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		freshStack, err := models.First[models.NodeStack](u.Ctx, "", "id=$1", stack.ID)
		if err != nil || freshStack == nil {
			return cmpOr(err, errors.New("the cluster stack no longer exists"))
		}
		stack = freshStack
		team, err := teamOfSource(u, source)
		if err != nil {
			return err
		}
		manager := dns.New(u)
		hosts, err := manager.Resource(source, team, true).Hostnames()
		if err != nil {
			return err
		}
		previous = hosts
		routes, err = stackRoutesByService(u, source, stack)
		if err != nil {
			return err
		}
		saved, err := stackTakeV4Domains(u, source)
		if err != nil {
			return err
		}
		move, err := models.Lock[models.ClusterMove](u.Ctx, moveID)
		if err != nil || move == nil {
			return err
		}
		return models.Update(u.Ctx, move, apiwrite.M("v4_domains", saved))
	})
	if err != nil {
		return err
	}
	if err := releaseV4DNSRecords(ctx, s, moveID, source, previous); err != nil {
		return err
	}
	if len(routes) == 0 {
		return nil
	}
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		services, err := nodestack.Services(u.Ctx, stack.ID)
		if err != nil {
			return err
		}
		byService := map[string]*models.NodeWorkload{}
		for _, service := range services {
			if service.StackService != nil {
				byService[*service.StackService] = service
			}
		}
		for name, list := range routes {
			target := byService[name]
			if target == nil {
				continue
			}
			if err := saveWorkloadRoutes(u, target.ID, list); err != nil {
				return err
			}
			hosts := make([]string, 0, len(list))
			for _, route := range list {
				hosts = append(hosts, route.Host+route.Path)
			}
			stamp := u.Now().Format("15:04:05")
			move, _ := models.Lock[models.ClusterMove](u.Ctx, moveID)
			if move != nil {
				text := ""
				if move.Log != nil {
					text = *move.Log
				}
				if text != "" {
					text += "\n"
				}
				text += stamp + " Domains of " + name + ": " + strings.Join(hosts, ", ") + "."
				if err := models.Update(u.Ctx, move, apiwrite.M("log", text)); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// saveWorkloadRoutes saves the domains of a cluster workload and queues its cluster network.
func saveWorkloadRoutes(u *apiwrite.Unit, workloadID int64, routes []Route) error {
	w, err := models.Lock[models.NodeWorkload](u.Ctx, workloadID)
	if err != nil || w == nil {
		return err
	}
	domainsList := []any{}
	domainRoutes := []any{}
	seen := map[string]bool{}
	for _, route := range routes {
		if !seen[route.Host] {
			seen[route.Host] = true
			domainsList = append(domainsList, route.Host)
		}
		domainRoutes = append(domainRoutes, apiwrite.M("scheme", route.Scheme, "host", route.Host, "port", route.Port, "path", route.Path, "noindex", route.NoIndex))
	}
	values := apiwrite.M("domains", nil, "domain_routes", nil)
	if len(domainsList) > 0 {
		values.Set("domains", domainsList)
	}
	if len(domainRoutes) > 0 {
		values.Set("domain_routes", domainRoutes)
	}
	if err := models.Update(u.Ctx, w, values); err != nil {
		return err
	}
	clusterID, err := workload.ClusterOf(u, w.ID)
	if err != nil {
		return err
	}
	_, err = nodenetwork.Queue(u, clusterID)
	return err
}

func releaseV4DNSRecords(ctx context.Context, s *apiwrite.Service, moveID int64, source *apiwrite.Record, hostnames []string) error {
	if len(hostnames) == 0 {
		return nil
	}
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		team, err := teamOfSource(u, source)
		if err != nil {
			return err
		}
		fresh, err := loadSource(u, source.Model.Class, source.ID(), false)
		if err != nil || fresh == nil {
			return err
		}
		freshRL := fresh
		for _, hostname := range hostnames {
			deleteRecord := true
			rows, err := u.Tx.QueryContext(u.Ctx, `SELECT t.provider,t.metadata FROM managed_dns_records r
 JOIN integration_tokens t ON t.id=r.integration_token_id WHERE r.team_id=$1 AND r.name=$2`, team, hostname)
			if err != nil {
				return err
			}
			for rows.Next() {
				var provider string
				var metadata []byte
				if err := rows.Scan(&provider, &metadata); err != nil {
					rows.Close()
					return err
				}
				parsed := anyMap(decodeJSON(metadata))
				if parsed["automatic_dns"] == false {
					deleteRecord = false
				}
			}
			rows.Close()
			_, err = dns.New(u).ReleaseHostname(freshRL, hostname, team, deleteRecord)
			if err != nil {
				continue
			}
			if !deleteRecord {
				stamp := u.Now().Format("15:04:05")
				move, _ := models.Lock[models.ClusterMove](u.Ctx, moveID)
				if move != nil {
					text := ""
					if move.Log != nil {
						text = *move.Log
					}
					if text != "" {
						text += "\n"
					}
					text += stamp + " Kept the DNS record of " + hostname + ", because automatic DNS is off. Point it to the ingress servers of the cluster."
					if err := models.Update(u.Ctx, move, apiwrite.M("log", text)); err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
}

// domainDNSStatus returns the DNS status of each domain that moves, for the check dialog.
func domainDNSStatus(ctx context.Context, u *apiwrite.Unit, source *apiwrite.Record, cluster *models.NodeCluster) ([]DomainDNS, []string, []string, bool, error) {
	hosts, err := sourceHostnames(ctx, u, source)
	if err != nil {
		return nil, nil, nil, false, err
	}
	if cluster == nil {
		return []DomainDNS{}, []string{}, []string{}, false, nil
	}
	team, err := teamOfSource(u, source)
	if err != nil {
		return nil, nil, nil, false, err
	}
	domainsList := []DomainDNS{}
	manual := []string{}
	hasOff := false
	for _, hostname := range hosts {
		found := nodedns.DomainDNSStatus(u, team, hostname)
		domainsList = append(domainsList, DomainDNS{Hostname: hostname, Status: found.Status, Label: found.Label,
			BadgeType: found.BadgeType, Provider: found.Provider})
		if found.Status != DNSAutomatic {
			manual = append(manual, hostname)
		}
		if found.Status == DNSAutomaticOff {
			hasOff = true
		}
	}
	if len(domainsList) == 0 {
		return domainsList, manual, []string{}, hasOff, nil
	}
	addresses, err := clusterIngressAddresses(u, cluster)
	if err != nil {
		return nil, nil, nil, false, err
	}
	return domainsList, manual, addresses, hasOff, nil
}

func nullableString(text string) any {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	return text
}
