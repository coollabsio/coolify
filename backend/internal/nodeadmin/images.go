package nodeadmin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/config"
	"app/internal/handoff"
	"app/internal/nodelink"
	"app/internal/nodesetup"
	"app/internal/phpvalue"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

// ImageCleanupCommand is CleanupNodeImages::COMMAND_TYPE (decision 0027).
const ImageCleanupCommand = "image.prune.v1"

const (
	// keptEarlierRevisions are the rollback revisions before the deployed one.
	keptEarlierRevisions = 2
	// imageCleanupCooldown is CleanupNodeImages::THRESHOLD_COOLDOWN_MINUTES.
	imageCleanupCooldown = 60 * time.Minute
	// imageCleanupTimeout is the timeout of SendFluxCommand::run(..., timeout: 630).
	imageCleanupTimeout = 630 * time.Second
)

var imageReference = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,511}$`)

var imageBusyCommands = []string{"workload.deploy.v1", "workload.move.v1", "workload.lifecycle.v1"}

func supportsCapability(node *models.Node, capability string) bool {
	supported, known := clusternode.Supports(node, capability)
	return known && supported
}

// ImageCleanupJob is CleanupNodeImagesJob::dispatch($operation->id).
func ImageCleanupJob(operation int64) handoff.Job {
	return handoff.Job{Class: `App\Jobs\CleanupNodeImagesJob`, Args: handoff.Args{"operationId": operation}}
}

// QueueImageCleanup creates the cleanup operation, or returns the active one, in the transaction of u. The caller
// dispatches CleanupNodeImagesJob when created is true. It is CleanupNodeImages::queue().
func QueueImageCleanup(u *apiwrite.Unit, node *models.Node, requestedBy *int64, trigger string) (operation *models.NodeOperation, created bool, err error) {
	if !supportsCapability(node, ImageCleanupCommand) {
		return nil, false, Refusal(fmt.Sprintf("Server %s does not support %s. Upgrade Sentinel and try again.", node.Name, ImageCleanupCommand))
	}
	current, err := models.Lock[models.Node](u.Ctx, node.ID)
	if err != nil {
		return nil, false, err
	}
	if current == nil {
		return nil, false, Refusal("The server no longer exists.")
	}
	active, err := models.First[models.NodeOperation](u.Ctx, "id DESC",
		"node_id=$1 AND command_type=$2 AND status IN ('queued','dispatched','running','verifying','uncertain')", current.ID, ImageCleanupCommand)
	if err != nil {
		return nil, false, err
	}
	if active != nil {
		return active, false, nil
	}
	operation, created, err = clusternode.CreateOperation(u.Ctx, clusternode.Operation{
		Node: current.ID, Requester: requestedBy, Command: ImageCleanupCommand,
		Key: "image-prune:" + phpvalue.UUID(), Request: apiwrite.M("trigger", trigger),
	})
	return operation, created, err
}

// StartImageCleanup queues a cleanup and dispatches its job. It is CleanupNodeImages::start().
func StartImageCleanup(ctx context.Context, s *apiwrite.Service, node *models.Node, requestedBy *int64, trigger string) (operation *models.NodeOperation, created bool, err error) {
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		operation, created, err = QueueImageCleanup(u, node, requestedBy, trigger)
		if err != nil {
			return err
		}
		if created {
			u.Dispatch(ImageCleanupJob(operation.ID))
		}
		return nil
	})
	return operation, created, err
}

// DiskUsagePercent is CleanupNodeImages::diskUsagePercent(): the used root disk in percent, or false when the
// metadata of the last system.info has no disk values.
func DiskUsagePercent(node *models.Node) (float64, bool) {
	metadata := clusternode.Metadata(node)
	total, okTotal := metadataNumber(metadata.Get("disk_total_bytes"))
	available, okAvailable := metadataNumber(metadata.Get("disk_available_bytes"))
	if !okTotal || !okAvailable || total <= 0 {
		return 0, false
	}
	return phpvalue.Round(100*(1-available/total), 1), true
}

func metadataNumber(value any) (float64, bool) {
	switch v := value.(type) {
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case float64:
		return v, true
	case json.Number:
		n, err := v.Float64()
		return n, err == nil
	case string:
		n, err := parseNumber(v)
		return n, err == nil
	}
	return 0, false
}

func parseNumber(text string) (float64, error) {
	text = strings.TrimSpace(text)
	var n float64
	err := json.Unmarshal([]byte(text), &n)
	return n, err
}

// StartImageCleanupWhenAboveThreshold starts a cleanup when the reported disk use is at or above the threshold of
// the server. It starts at most one cleanup in 60 minutes, also when the previous one freed too little.
func StartImageCleanupWhenAboveThreshold(ctx context.Context, s *apiwrite.Service, nodeID int64) (*models.NodeOperation, error) {
	var node *models.Node
	if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		node, err = models.First[models.Node](u.Ctx, "", "id=$1", nodeID)
		return err
	}); err != nil || node == nil {
		return nil, err
	}
	usage, known := DiskUsagePercent(node)
	threshold := node.ImageCleanupThreshold
	if !known || threshold < 1 || usage < float64(threshold) || !supportsCapability(node, ImageCleanupCommand) {
		return nil, nil
	}
	cache, err := s.Cache()
	if err != nil {
		return nil, err
	}
	added, err := cache.Add(ctx, fmt.Sprintf("node-image-cleanup:threshold:%d", node.ID), "1", imageCleanupCooldown)
	if err != nil || !added {
		return nil, err
	}
	operation, _, err := StartImageCleanup(ctx, s, node, nil, "threshold")
	return operation, err
}

// Busy is CleanupNodeImages::nodeIsBusy(): a build or a deploy, move, or lifecycle action runs on the server.
func Busy(ctx context.Context, nodeID int64) (bool, error) {
	build, err := models.Exists[models.NodeBuild](ctx, "node_id=$1 AND status IN ('queued','running') AND started_at IS NOT NULL", nodeID)
	if err != nil || build {
		return build, err
	}
	return models.Exists[models.NodeOperation](ctx,
		"node_id=$1 AND command_type IN ($2,$3,$4) AND status IN ('queued','dispatched','running','verifying','uncertain')",
		nodeID, imageBusyCommands[0], imageBusyCommands[1], imageBusyCommands[2])
}

// ImageCleanupKeepList is CleanupNodeImages::keepList(): the images that Sentinel keeps. It returns an error when a
// query fails, and the caller must not send a cleanup then.
func ImageCleanupKeepList(ctx context.Context, node *models.Node) ([]string, error) {
	workloadIDs, err := models.PluckOwned[models.NodeWorkload, int64](ctx, node.TeamID, "id", "id",
		`(EXISTS (SELECT 1 FROM node_workload_nodes p WHERE p.node_workload_id=node_workloads.id AND p.node_id=$2)
		OR id IN (SELECT node_workload_id FROM node_operations WHERE node_id=$2 AND node_workload_id IS NOT NULL))`, node.ID)
	if err != nil {
		return nil, err
	}

	inSet := map[int64][]int64{}
	if supportsCapability(node, "workload.reconcile.v1") {
		type setEntry struct {
			WorkloadID int64 `db:"node_workload_id"`
			RevisionID int64 `db:"node_workload_revision_id"`
		}
		entries, err := models.Select[setEntry](ctx, "SELECT node_workload_id, node_workload_revision_id FROM node_workload_set_entries WHERE node_id=$1 ORDER BY id", node.ID)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			seen := false
			for _, id := range inSet[entry.WorkloadID] {
				if id == entry.RevisionID {
					seen = true
					break
				}
			}
			if !seen {
				inSet[entry.WorkloadID] = append(inSet[entry.WorkloadID], entry.RevisionID)
			}
		}
	}

	keep := []string{}
	push := func(image *string) {
		if image != nil {
			keep = append(keep, *image)
		}
	}
	for _, workloadID := range workloadIDs {
		deployedOperation, err := models.First[models.NodeOperation](ctx, "id DESC",
			`node_id=$1 AND node_workload_id=$2 AND command_type IN ('workload.deploy.v1','workload.move.v1')
			AND status='succeeded' AND node_workload_revision_id IS NOT NULL`, node.ID, workloadID)
		if err != nil {
			return nil, err
		}
		condition := "node_workload_id=$1 AND image IS NOT NULL"
		args := []any{workloadID}
		if excluded := inSet[workloadID]; len(excluded) > 0 {
			marks := make([]string, len(excluded))
			for i, id := range excluded {
				args = append(args, id)
				marks[i] = fmt.Sprintf("$%d", len(args))
			}
			condition += " AND id NOT IN (" + strings.Join(marks, ",") + ")"
		}
		newest, err := models.First[models.NodeWorkloadRevision](ctx, "id DESC", condition, args...)
		if err != nil {
			return nil, err
		}
		if newest != nil {
			push(newest.Image)
		}
		if deployedOperation != nil && deployedOperation.NodeWorkloadRevisionID != nil {
			earlierArgs := append(append([]any{}, args...), *deployedOperation.NodeWorkloadRevisionID)
			earlier, err := models.List[models.NodeWorkloadRevision](ctx, "id DESC LIMIT 3",
				condition+fmt.Sprintf(" AND id <= $%d", len(earlierArgs)), earlierArgs...)
			if err != nil {
				return nil, err
			}
			for _, revision := range earlier {
				push(revision.Image)
			}
		}
	}

	builds, err := models.List[models.NodeBuild](ctx, "id DESC",
		"node_id=$1 AND status='succeeded' AND image LIKE 'localhost/%'", node.ID)
	if err != nil {
		return nil, err
	}
	counts := map[int64]int{}
	for _, build := range builds {
		if counts[build.NodeWorkloadID] >= keptEarlierRevisions+1 {
			continue
		}
		counts[build.NodeWorkloadID]++
		push(build.Image)
	}

	keep = append(keep, builderImage())
	sentinelImage, err := sentinelHostImage(ctx, node)
	if err != nil {
		return nil, err
	}
	keep = append(keep, sentinelImage)

	seen := map[string]bool{}
	out := []string{}
	for _, image := range keep {
		if !imageReference.MatchString(image) || seen[image] {
			continue
		}
		seen[image] = true
		out = append(out, image)
	}
	return out, nil
}

func builderImage() string { return config.Get().Nodes.BuilderImage }

func sentinelHostImage(ctx context.Context, node *models.Node) (string, error) {
	metadata := clusternode.Metadata(node)
	value := metadata.Get("sentinel_host_image")
	if !metadata.Has("sentinel_host_image") || value == nil {
		operation, err := models.First[models.NodeOperation](ctx, "id DESC",
			"node_id=$1 AND command_type=$2 AND status='succeeded'", node.ID, CommandType)
		if err != nil {
			return "", err
		}
		if operation != nil {
			value = object(&operation.Request).Get("image")
		}
	}
	if image, ok := value.(string); ok && image != "" {
		return image, nil
	}
	return nodesetup.SentinelImage(), nil
}

// RunImageCleanup runs a queued cleanup to a final state. It returns nil while the server is busy, so the job tries
// again. It is CleanupNodeImages::handle().
func RunImageCleanup(ctx context.Context, s *apiwrite.Service, link nodelink.Link, operation *models.NodeOperation) (*models.NodeOperation, error) {
	ctx = s.Context(ctx)
	if operation == nil || operation.CommandType != ImageCleanupCommand || clusternode.Final(operation.Status) {
		return operation, nil
	}
	node, err := loadNodeForCleanup(ctx, s, operation.NodeID)
	if err != nil || node == nil {
		return nil, err
	}
	if operation.Status == clusternode.Queued {
		busy, err := Busy(ctx, node.ID)
		if err != nil {
			return nil, err
		}
		if busy {
			err := s.InTx(ctx, func(u *apiwrite.Unit) error {
				current, err := models.Lock[models.NodeOperation](u.Ctx, operation.ID)
				if err != nil || current == nil || clusternode.Final(current.Status) {
					return err
				}
				return models.UpdateQuietly(u.Ctx, current, apiwrite.M("updated_at", u.Now()))
			})
			return nil, err
		}
	}

	claimed, ok, err := claimImageCleanup(ctx, s, operation)
	if err != nil {
		return nil, err
	}
	if !ok {
		return claimed, nil
	}
	operation = claimed

	var keep, runningBuilds []string
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		builds, err := models.Pluck[models.NodeBuild, string](u.Ctx, "uuid", "id", "node_id=$1 AND status IN ('queued','running')", node.ID)
		if err != nil {
			return err
		}
		for _, uuid := range builds {
			runningBuilds = append(runningBuilds, "coolify-build-"+uuid)
		}
		keep, err = ImageCleanupKeepList(u.Ctx, node)
		return err
	})
	if err != nil {
		return failImageCleanup(ctx, s, operation.ID, err.Error())
	}

	commandCtx, cancel := context.WithTimeout(ctx, imageCleanupTimeout)
	defer cancel()
	result, err := nodelink.Send(commandCtx, link, node.UUID, &controlv1.Command{
		CommandId: operation.UUID, CommandType: protocol.CapabilityImagePrune,
		Payload: &controlv1.Command_ImagePrune{ImagePrune: &controlv1.ImagePruneRequest{Keep: keep, RunningBuildContainers: runningBuilds}},
	})
	if err != nil {
		return failImageCleanup(ctx, s, operation.ID, err.Error())
	}
	pruned := result.GetImagePrune()
	if err := validateImagePruneResult(result, operation.UUID, pruned); err != nil {
		return failImageCleanup(ctx, s, operation.ID, err.Error())
	}

	request := object(&operation.Request)
	values := apiwrite.M(
		"trigger", request.Get("trigger"),
		"freed_bytes", int64(pruned.GetFreedBytes()),
		"removed_images", limitStrings(pruned.GetRemovedImages(), 200),
		"removed_images_count", int64(len(pruned.GetRemovedImages())),
		"removed_containers", limitStrings(pruned.GetRemovedContainers(), 200),
		"kept_images", int64(pruned.GetKeptImages()),
		"keep_list_count", int64(len(keep)),
		"skipped", limitStrings(pruned.GetSkipped(), 50),
		"disk_available_bytes", nil,
	)
	if pruned.DiskAvailableBytes != nil {
		values.Set("disk_available_bytes", int64(*pruned.DiskAvailableBytes))
	}
	var finished *models.NodeOperation
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		if pruned.DiskAvailableBytes != nil {
			if _, err := clusternode.MergeMetadata(u.Ctx, node.ID, apiwrite.M("disk_available_bytes", int64(*pruned.DiskAvailableBytes)), nil); err != nil {
				return err
			}
		}
		var err error
		finished, err = clusternode.Transition(u, operation.ID, clusternode.Succeeded, apiwrite.M("result", values))
		return err
	})
	if err != nil {
		return failImageCleanup(ctx, s, operation.ID, err.Error())
	}
	return finished, nil
}

func loadNodeForCleanup(ctx context.Context, s *apiwrite.Service, nodeID int64) (node *models.Node, err error) {
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		node, err = models.First[models.Node](u.Ctx, "", "id=$1", nodeID)
		return err
	})
	return node, err
}

func claimImageCleanup(ctx context.Context, s *apiwrite.Service, operation *models.NodeOperation) (current *models.NodeOperation, claimed bool, err error) {
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		current, err = models.Lock[models.NodeOperation](u.Ctx, operation.ID)
		if err != nil || current == nil {
			return err
		}
		if current.Status == clusternode.Dispatched {
			// The worker of an earlier try stopped. Sentinel knows the command ID and answers with the same run.
			claimed = true
			return models.UpdateQuietly(u.Ctx, current, apiwrite.M("updated_at", u.Now()))
		}
		next, err := clusternode.Transition(u, operation.ID, clusternode.Dispatched, nil)
		if errors.Is(err, clusternode.ErrTransition) {
			return nil
		}
		if err != nil {
			return err
		}
		current, claimed = next, true
		return nil
	})
	return current, claimed, err
}

func failImageCleanup(ctx context.Context, s *apiwrite.Service, operationID int64, message string) (*models.NodeOperation, error) {
	var finished *models.NodeOperation
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		current, err := models.Lock[models.NodeOperation](u.Ctx, operationID)
		if err != nil || current == nil || clusternode.Final(current.Status) {
			finished = current
			return err
		}
		next, err := clusternode.Transition(u, operationID, clusternode.Failed, apiwrite.M("error", clusternode.Limit(message, 2000)))
		if errors.Is(err, clusternode.ErrTransition) {
			finished, err = current, nil
			return err
		}
		finished = next
		return err
	})
	return finished, err
}

func validateImagePruneResult(result *controlv1.CommandResult, commandID string, pruned *controlv1.ImagePruneResult) error {
	invalid := errors.New("Sentinel returned an invalid image cleanup result.")
	if pruned == nil || result.GetCommandId() != commandID {
		return invalid
	}
	for _, image := range pruned.GetRemovedImages() {
		if utf8.RuneCountInString(image) > 1024 {
			return invalid
		}
	}
	for _, container := range pruned.GetRemovedContainers() {
		if utf8.RuneCountInString(container) > 255 {
			return invalid
		}
	}
	for _, skipped := range pruned.GetSkipped() {
		if utf8.RuneCountInString(skipped) > 2048 {
			return invalid
		}
	}
	return nil
}

func limitStrings(values []string, limit int) []any {
	if len(values) > limit {
		values = values[:limit]
	}
	out := make([]any, len(values))
	for i, value := range values {
		out[i] = value
	}
	return out
}

// staleImageCleanup is longer than a run of Sentinel. A cleanup that waits for a busy server updates its time.
const staleImageCleanup = 30 * time.Minute

// EndStaleImageCleanups ends the cleanups whose job got lost. Without it, an old one blocks every new cleanup of the server.
func EndStaleImageCleanups(ctx context.Context, s *apiwrite.Service) error {
	var ids []int64
	if err := s.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		ids, err = models.Pluck[models.NodeOperation, int64](u.Ctx, "id", "id",
			"command_type=$1 AND status IN ('queued','dispatched','running','verifying','uncertain') AND updated_at<$2", ImageCleanupCommand, u.Now().Add(-staleImageCleanup))
		return err
	}); err != nil {
		return err
	}
	var failed []error
	for _, id := range ids {
		_, err := failImageCleanup(ctx, s, id, "The image cleanup got no result in 30 minutes. Start it again.")
		failed = append(failed, err)
	}
	return errors.Join(failed...)
}
