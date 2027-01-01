package nodebuild

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/config"
	"app/internal/gitclone"
	"app/internal/nodefailover"
	"app/internal/nodeimage"
	"app/internal/nodelink"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/workload"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

const (
	pollTime    = 3 * time.Second
	commandTime = 30 * time.Second
	startTime   = 11 * time.Minute // Sentinel pulls the images of BuildKit and of the builder.
	lostTime    = 5 * time.Minute  // A build continues on its server while the connection is away.
	beatTime    = 30 * time.Second
	logLines    = 10_000
	// keepTags is the most that Sentinel accepts. Sentinel counts a tag again for each other tag of the same image, so a small number
	// removes the image of a build that waits for its deployment. The image cleanup of the server removes the old images.
	keepTags = 100

	resultPrefix = "COOLIFY_BUILD_RESULT "
	busyText     = "The builder is busy."
	startingText = "BuildKit is not running"
	socketTime   = time.Minute
)

// MaxTime is the longest run of one build job.
func MaxTime() time.Duration { return config.Get().Nodes.BuildTime + 3*startTime + lostTime }

var errCancelled = errors.New("the build was cancelled")

// Run is DeployDockerfileWorkloadJob and DeployRailpackWorkloadJob. The first run of a build resolves its commit and puts it in the queue.
// The run after a builder is free builds and deploys. A build has one try, because a second one could build another commit state.
func Run(ctx context.Context, s *apiwrite.Service, link nodelink.Link, id int64) error {
	build, err := models.First[models.NodeBuild](s.Context(ctx), "", "id=$1", id)
	if err != nil || build == nil || build.Status != Queued {
		return err
	}
	err = run(ctx, s, link, build)
	switch {
	case err == nil || errors.Is(err, errCancelled):
		return nil
	case ctx.Err() != nil:
		return err // Stopped ends the build.
	}
	if _, ok := errors.AsType[*workload.Refusal](err); !ok {
		log.Printf("nodebuild: build %d failed: %v", id, err)
	}
	return fail(ctx, s, id, reasonFor(err))
}

// Stopped ends a build whose job ended before it.
func Stopped(ctx context.Context, s *apiwrite.Service, id int64) error {
	return fail(ctx, s, id, "The build job stopped before the build ended. Start the build again.")
}

func run(ctx context.Context, s *apiwrite.Service, link nodelink.Link, build *models.NodeBuild) error {
	w, err := models.First[models.NodeWorkload](s.Context(ctx), "", "id=$1", build.NodeWorkloadID)
	if err != nil {
		return err
	}
	if w == nil {
		return refuse("The application of this build no longer exists.")
	}
	var login credential
	if UsesGit(build.SourceType) {
		repository := text(build.GitRepository)
		if login, err = credentialFor(ctx, s, w.TeamID, SourceOf(w), repository); err != nil {
			return err
		}
		if login.hosts != nil {
			login.hosts.saved = gitclone.SavedHostKeys(text(w.GitSSHKnownHosts))
		}
		switch {
		case text(build.CommitSha) == "":
			commit, err := resolveCommit(ctx, s.HTTP, repository, text(build.GitBranch), login)
			if err != nil {
				return err
			}
			if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
				if err := models.Update(u.Ctx, build, apiwrite.M("commit_sha", commit)); err != nil {
					return err
				}
				return saveHostKeys(u, w, login)
			}); err != nil {
				return err
			}
		case login.hosts != nil && build.NodeID == nil:
			// The commit is known, but the host key is not checked yet.
			if _, err := git(ctx, s.HTTP, repository, login, "ls-remote", "--", repository, "HEAD"); err != nil {
				return err
			}
			if err := s.InTx(ctx, func(u *apiwrite.Unit) error { return saveHostKeys(u, w, login) }); err != nil {
				return err
			}
		}
	}
	if build.NodeID == nil {
		return join(ctx, s, build)
	}
	b := &builder{s: s, link: link, id: build.ID, name: "coolify-build-" + build.UUID}
	if err := b.begin(ctx, login); err != nil {
		return err
	}
	digest, err := b.build(ctx)
	if failure, ok := errors.AsType[*nodelink.Failure](err); ok && strings.Contains(failure.Message, busyText) {
		return s.InTx(ctx, func(u *apiwrite.Unit) error {
			if err := note(u, build.ID, "Server "+b.node.Name+" runs its limit of builds. The build waits for a free builder server."); err != nil {
				return err
			}
			return release(u, build.ID)
		})
	}
	if err != nil {
		return b.reason(err)
	}
	return b.publish(ctx, digest)
}

// saveHostKeys keeps the host keys that Git trusted on first use. It does not change keys that a user saved during the build.
func saveHostKeys(u *apiwrite.Unit, w *models.NodeWorkload, login credential) error {
	if login.hosts == nil || slices.Equal(login.hosts.saved, gitclone.SavedHostKeys(text(w.GitSSHKnownHosts))) {
		return nil
	}
	current, err := lockSource(u, w.ID)
	if err != nil || text(current.GitSSHKnownHosts) != text(w.GitSSHKnownHosts) || text(current.GitRepository) != text(w.GitRepository) {
		return err
	}
	return models.Update(u.Ctx, current, apiwrite.M("git_ssh_known_hosts", strings.Join(login.hosts.saved, "\n")))
}

// join puts the build in the queue of its cluster and gives the free builders to the queue. The build runs in the next job.
func join(ctx context.Context, s *apiwrite.Service, build *models.NodeBuild) error {
	if build.NodeClusterID == nil {
		return refuse("The cluster of this build no longer exists.")
	}
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		current, err := models.Lock[models.NodeBuild](u.Ctx, build.ID)
		if err != nil || current == nil || current.Status != Queued || current.BuilderQueuedAt != nil || current.NodeID != nil {
			return err
		}
		return models.Update(u.Ctx, current, apiwrite.M("builder_queued_at", u.Now()))
	})
	if err != nil {
		return err
	}
	if err := startWaiting(ctx, s, *build.NodeClusterID); err != nil {
		return err
	}
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		current, err := models.First[models.NodeBuild](u.Ctx, "", "id=$1", build.ID)
		if err != nil || current == nil {
			return err
		}
		position, total, err := Position(u.Ctx, current)
		if err != nil || position == 0 {
			return err
		}
		return note(u, build.ID, fmt.Sprintf("Waiting for a free builder server (position %d of %d).", position, total))
	})
}

// builder follows one build on its server.
type builder struct {
	s       *apiwrite.Service
	link    nodelink.Link
	id      int64
	name    string // Of the build container.
	node    *models.Node
	request *controlv1.ImageBuildRequest
	secrets []string

	cursor          string // The time of the last stored log line.
	problem, answer string // The last error line and the result line.
	beat            time.Time
}

// begin changes the build to running. Only one job can do that.
func (b *builder) begin(ctx context.Context, login credential) error {
	return b.s.InTx(ctx, func(u *apiwrite.Unit) error {
		build, err := models.Lock[models.NodeBuild](u.Ctx, b.id)
		if err != nil {
			return err
		}
		if build == nil || build.Status != Queued || build.NodeID == nil {
			return errCancelled
		}
		if b.node, err = models.First[models.Node](u.Ctx, "", "id=$1", *build.NodeID); err != nil {
			return err
		}
		if b.node == nil {
			return refuse("The builder server of this build no longer exists.")
		}
		if b.request, b.secrets, err = request(u, build, b.node, login); err != nil {
			return err
		}
		for _, secret := range slices.Clone(b.secrets) {
			if strings.Contains(secret, "\n") { // The log can show it line by line.
				b.secrets = append(b.secrets, slices.DeleteFunc(strings.Split(secret, "\n"), func(line string) bool { return len(strings.TrimSpace(line)) < 8 })...)
			}
		}
		b.beat = time.Now()
		return models.Update(u.Ctx, build, apiwrite.M("status", Running, "started_at", u.Now(), "image", b.request.Image,
			"architecture", optional(workload.Architecture(b.node))))
	})
}

// alive writes the sign of life of the job, and tells when a user cancelled the build.
func (b *builder) alive(ctx context.Context, now bool) error {
	build, err := models.First[models.NodeBuild](b.s.Context(ctx), "", "id=$1", b.id)
	if err != nil {
		return err
	}
	if build == nil || build.Status != Running {
		return errCancelled
	}
	if !now && time.Since(b.beat) < beatTime {
		return nil
	}
	b.beat = time.Now()
	return b.s.InTx(ctx, func(u *apiwrite.Unit) error {
		return models.UpdateQuietly(u.Ctx, build, apiwrite.M("updated_at", u.Now()))
	})
}

func (b *builder) send(ctx context.Context, limit time.Duration, command *controlv1.Command) (*controlv1.CommandResult, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	return nodelink.Send(ctx, b.link, b.node.UUID, command)
}

// reason gives the error for the user, without a secret of the request.
func (b *builder) reason(err error) error {
	failure, isFailure := errors.AsType[*nodelink.Failure](err)
	switch {
	case errors.Is(err, errCancelled):
		return err
	case isFailure:
		return refuse("%s", remote.HideSecrets(failure.Message, b.secrets))
	case errors.Is(err, nodelink.ErrUnsupported):
		return refuse("Upgrade Sentinel on server %s to build applications.", b.node.Name)
	case errors.Is(err, nodelink.ErrOffline), errors.Is(err, nodelink.ErrDisconnected), errors.Is(err, nodelink.ErrOutcomeUnknown):
		return refuse("Sentinel on server %s did not answer during the build. Check the connection, then start the build again.", b.node.Name)
	}
	return err
}

// build runs the build on the server and gives the digest of the image.
func (b *builder) build(ctx context.Context) (string, error) {
	if err := reconcile(ctx, b.s, b.link, b.node, true); err != nil {
		return "", err
	}
	if err := b.alive(ctx, true); err != nil {
		return "", err
	}
	// The container goes in each case. Its log is in Coolify.
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*commandTime)
		defer cancel()
		_, err := b.send(ctx, 3*commandTime, &controlv1.Command{CommandType: protocol.CapabilityWorkloadLifecycle, Payload: &controlv1.Command_WorkloadLifecycle{
			WorkloadLifecycle: &controlv1.WorkloadLifecycleRequest{Name: b.name, Action: controlv1.WorkloadLifecycleAction_WORKLOAD_LIFECYCLE_ACTION_REMOVE}}})
		if err != nil {
			log.Printf("nodebuild: server %d keeps the container of build %d: %v", b.node.ID, b.id, err)
		}
	}()
	for deadline := time.Now().Add(socketTime); ; {
		_, err := b.send(ctx, startTime, &controlv1.Command{CommandType: protocol.CapabilityImageBuild, Payload: &controlv1.Command_ImageBuild{ImageBuild: b.request}})
		if err == nil {
			break
		}
		// Sentinel tells that BuildKit runs before BuildKit opens its socket.
		if failure, ok := errors.AsType[*nodelink.Failure](err); !ok || !strings.Contains(failure.Message, startingText) || time.Now().After(deadline) {
			return "", err
		}
		if err := phpvalue.Sleep(ctx, pollTime); err != nil {
			return "", err
		}
	}
	if err := b.follow(ctx); err != nil {
		return "", err
	}
	digest, err := b.digest()
	if err != nil || !nodeimage.Local(b.request.Image) {
		return digest, err
	}
	if err := b.alive(ctx, true); err != nil {
		return "", err
	}
	_, err = b.send(ctx, startTime, &controlv1.Command{CommandType: protocol.CapabilityImageLoad, Payload: &controlv1.Command_ImageLoad{
		ImageLoad: &controlv1.ImageLoadRequest{BuildId: b.request.BuildId, Image: b.request.Image, KeepTags: keepTags}}})
	return digest, err
}

// follow stores the log until the container ends.
func (b *builder) follow(ctx context.Context) error {
	limit := config.Get().Nodes.BuildTime
	deadline, contact := time.Now().Add(limit), time.Now()
	for {
		ended, err := b.poll(ctx)
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case err == nil:
			contact = time.Now()
		case time.Since(contact) > lostTime:
			return err
		}
		if err == nil && ended {
			return nil
		}
		if err := b.alive(ctx, false); err != nil {
			return err
		}
		if time.Now().After(deadline) {
			return refuse("The build did not finish within %d minutes.", int(limit.Minutes()))
		}
		if err := phpvalue.Sleep(ctx, pollTime); err != nil {
			return err
		}
	}
}

// poll reads the state before the log, so the log of an ended container is complete.
func (b *builder) poll(ctx context.Context) (ended bool, err error) {
	result, err := b.send(ctx, commandTime, &controlv1.Command{CommandType: protocol.CapabilityContainerList, Payload: &controlv1.Command_ContainerList{ContainerList: &controlv1.ContainerListRequest{}}})
	if err != nil {
		return false, err
	}
	containers := result.GetContainerList().GetContainers()
	at := slices.IndexFunc(containers, func(container *controlv1.ContainerObservation) bool { return container.GetName() == b.name })
	if at < 0 {
		return true, nil
	}
	ended = !slices.Contains([]string{"created", "running", "configured", "initialized", "stopping"}, strings.ToLower(containers[at].GetState()))

	request := &controlv1.ContainerLogsRequest{Name: b.name, Lines: logLines}
	if b.cursor != "" {
		at, _ := time.Parse(time.RFC3339Nano, b.cursor)
		seconds := at.Unix() // The lines of this second come again and are skipped.
		request.SinceUnixSeconds = &seconds
	}
	result, err = b.send(ctx, commandTime, &controlv1.Command{CommandType: protocol.CapabilityContainerLogs, Payload: &controlv1.Command_ContainerLogs{ContainerLogs: request}})
	if err != nil {
		return false, err
	}
	return ended, b.store(ctx, result.GetContainerLogs().GetLogs())
}

// store saves the lines that are newer than the last one.
func (b *builder) store(ctx context.Context, logs string) error {
	var last time.Time
	if b.cursor != "" {
		last, _ = time.Parse(time.RFC3339Nano, b.cursor)
	}
	type row struct {
		at   time.Time
		line string
	}
	var rows []row
	newest := last
	for raw := range strings.Lines(logs) {
		stamp, line, _ := strings.Cut(strings.TrimRight(raw, "\r\n"), " ")
		at, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil || !at.After(last) {
			continue
		}
		newest = at
		line = clusternode.Limit(remote.HideSecrets(line, b.secrets), 10_000)
		if answer, ok := strings.CutPrefix(line, resultPrefix); ok {
			b.answer = answer
			continue
		}
		// The builder and BuildKit write "error: <reason>", and Railpack " ERRO <reason>".
		if reason, ok := strings.CutPrefix(line, "error: "); ok {
			b.problem = reason
		} else if reason, ok := strings.CutPrefix(line, " ERRO "); ok {
			b.problem = reason
		}
		rows = append(rows, row{at, line})
	}
	if len(rows) > 0 {
		err := b.s.InTx(ctx, func(u *apiwrite.Unit) error {
			for _, row := range rows {
				if _, err := u.Tx.ExecContext(u.Ctx, "INSERT INTO node_build_log_lines (node_build_id, logged_at, line) VALUES ($1, $2, $3)", b.id, row.at.UTC(), row.line); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if newest.After(last) {
		b.cursor = newest.Format(time.RFC3339Nano)
	}
	return nil
}

var digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func (b *builder) digest() (string, error) {
	var result struct {
		Digest string `json:"digest"`
	}
	if json.Unmarshal([]byte(b.answer), &result) == nil && digestPattern.MatchString(result.Digest) {
		return result.Digest, nil
	}
	if reason := strings.TrimSpace(b.problem); reason != "" {
		return "", refuse("%s", strings.ToUpper(reason[:1])+reason[1:])
	}
	return "", refuse("The build failed. See the build log for the reason.")
}

// publish makes the revision and deploys it. Only now a revision with the image exists, so no other part of Coolify sees an image that
// is not built. A cancel before this point wins.
func (b *builder) publish(ctx context.Context, digest string) error {
	var build *models.NodeBuild
	var revision *models.NodeWorkloadRevision
	err := b.s.InTx(ctx, func(u *apiwrite.Unit) error {
		current, err := models.First[models.NodeBuild](u.Ctx, "", "id=$1", b.id)
		if err != nil {
			return err
		}
		if current == nil {
			return errCancelled
		}
		w, err := models.Lock[models.NodeWorkload](u.Ctx, current.NodeWorkloadID)
		if err != nil {
			return err
		}
		if build, err = models.Lock[models.NodeBuild](u.Ctx, b.id); err != nil {
			return err
		}
		if w == nil || build == nil || build.Status != Running {
			return errCancelled
		}
		if revision, err = workload.Publish(u, w, published(b.request.Image, digest)); err != nil {
			return err
		}
		u.Dispatch(queueJob())
		err = models.Update(u.Ctx, build, apiwrite.M("status", Succeeded, "finished_at", u.Now(), "error", nil, "image_digest", digest, "node_workload_revision_id", revision.ID))
		if err != nil {
			return err
		}
		if err := workload.ContinueStack(u, w.ID); err != nil {
			return err
		}
		return startNext(u, w.ID)
	})
	if err != nil || build.SkipDeploy {
		if err == nil && build.FailoverSourceNodeID != nil {
			return nodefailover.MoveAfterBuild(ctx, b.s, build)
		}
		return err
	}
	err = workload.DeployBuilt(ctx, b.s, build, revision.ID)
	refusal, ok := errors.AsType[*workload.Refusal](err)
	if !ok {
		return err
	}
	return b.s.InTx(ctx, func(u *apiwrite.Unit) error {
		workload.NotifyFailedBuild(u, build)
		return models.Update(u.Ctx, build, apiwrite.M("status", Failed, "error", clusternode.Limit("The image is built, but its deployment did not start: "+refusal.Message, 2000)))
	})
}

// reconcile starts or stops BuildKit on a server. A repeated call changes nothing.
func reconcile(ctx context.Context, s *apiwrite.Service, link nodelink.Link, node *models.Node, enabled bool) error {
	request := &controlv1.BuilderReconcileRequest{Enabled: enabled}
	number := func(value *int64) uint64 {
		if value == nil {
			return 0
		}
		return uint64(max(0, *value))
	}
	if enabled {
		request.MaxUsedSpaceBytes = number(node.BuildCacheBytes)
		if supports(node, protocol.CapabilityImageBuildConcurrent) {
			request.MemoryLimitBytes, request.CpuLimitMillis = number(node.BuildMemoryLimitBytes), uint32(number(node.BuildCPULimitMillis))
		}
	}
	sending, cancel := context.WithTimeout(ctx, startTime)
	defer cancel()
	result, err := nodelink.Send(sending, link, node.UUID, &controlv1.Command{CommandType: protocol.CapabilityBuilderReconcile, Payload: &controlv1.Command_BuilderReconcile{BuilderReconcile: request}})
	values := apiwrite.M("build_error", nil)
	if err != nil {
		values.Set("build_error", clusternode.Limit(err.Error(), 1000))
	} else {
		state := result.GetBuilderReconcile()
		values = apiwrite.M("builder_enabled", state.GetEnabled(), "builder_running", state.GetRunning(), "builder_apparmor_profile", state.GetApparmorProfile(),
			"builder_replace_pending", state.GetReplacePending(), "builder_memory_limit_bytes", int64(state.GetMemoryLimitBytes()), "build_error", nil)
	}
	stored := s.InTx(context.WithoutCancel(ctx), func(u *apiwrite.Unit) error {
		_, err := clusternode.MergeMetadata(u.Ctx, node.ID, values, nil)
		return err
	})
	return errors.Join(err, stored)
}

// StopUnused stops BuildKit, with its cache, on the servers that lost the builder role.
func StopUnused(ctx context.Context, s *apiwrite.Service, link nodelink.Link) error {
	nodes, err := models.List[models.Node](s.Context(ctx), "id", "NOT is_builder AND is_reachable AND is_usable")
	if err != nil {
		return err
	}
	var failed []error
	for _, node := range nodes {
		if on, _ := clusternode.Metadata(node).Get("builder_enabled").(bool); !on {
			continue
		}
		busy, err := models.Exists[models.NodeBuild](s.Context(ctx), "node_id=$1 AND "+active, node.ID)
		if err == nil && !busy {
			err = reconcile(ctx, s, link, node, false)
		}
		if err != nil {
			failed = append(failed, fmt.Errorf("server %d: %w", node.ID, err))
		}
	}
	return errors.Join(failed...)
}
