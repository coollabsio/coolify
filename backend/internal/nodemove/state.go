package nodemove

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/config"
	"app/internal/isolation"
	"app/internal/nodeimage"
	"app/internal/nodenetwork"
	"app/internal/workload"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
)

// The limits and retention of a move. They are MoveNodeWorkloadJob constants.
const (
	statefulTimeout        = 21600 * time.Second
	normalTimeout          = 1080 * time.Second
	removalReserve         = 240 * time.Second
	statefulReserve        = 1800 * time.Second
	ingressSettle          = 10 * time.Second
	deploymentWait         = 660 * time.Second
	transferPoll           = 2 * time.Second
	transferProgress       = 10 * time.Second
	transferPassAttempts   = 3
	finalAndVerifyFactor   = 1.5
	retainSourceDays       = 7
	sourceStopTimeout      = 120
	networkWait            = 120 * time.Second
	operationStaleAfter    = 20 * time.Minute
	stateReceiving         = "receiving"
	stateRetained          = "retained"
	sourceDeleteTimeout    = 330 * time.Second
	volumeCommandTimeout   = 5 * time.Minute
	volumeReceiveTimeout   = 60 * time.Second
	volumeDeleteTimeout    = 330 * time.Second
	commandCapabilityServe = protocol.CapabilityVolumeServe
)

// member is one workload that a move moves, with the revision that it deploys on the target.
type member struct {
	workload *models.NodeWorkload
	revision *models.NodeWorkloadRevision
}

type placement struct {
	Workload int64   `db:"node_workload_id"`
	Node     int64   `db:"node_id"`
	Instance int64   `db:"instance"`
	MainIP   *string `db:"container_ip"`
	NextIP   *string `db:"next_container_ip"`
}

type volumeMount struct {
	Volume   int64 `db:"node_volume_id"`
	Workload int64 `db:"node_workload_id"`
}

// IsOffline tells whether a Node is offline for a recovery move (decision 0014): the team got the
// unreachable notification after the grace period, and Sentinel still has no connection.
func IsOffline(node *models.Node) bool {
	return node != nil && node.UnreachableNotifiedAt != nil && !(node.IsUsable && node.IsReachable)
}

func refuse(format string, args ...any) error {
	return &workload.Refusal{Message: fmt.Sprintf(format, args...)}
}

func text(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func podmanName(volume *models.NodeVolume) string { return "coolify-vol-" + volume.UUID }

func limit(text string, length int) string {
	return clusternode.Limit(text, length)
}

func capability(node *models.Node, name string) (supported, known bool) {
	return clusternode.Supports(node, name)
}

// ensureCapability is Node::ensureCapability(): it refuses only a known missing capability.
func ensureCapability(node *models.Node, name string) error {
	if supported, known := capability(node, name); known && !supported {
		return refuse("This server does not support %s. Upgrade Sentinel and try again.", name)
	}
	return nil
}

// ensureReportedCapability is Node::ensureReportedCapability(): an unknown capability list also fails.
func ensureReportedCapability(node *models.Node, names ...string) error {
	for _, name := range names {
		if supported, _ := capability(node, name); !supported {
			return refuse("Server %s does not support %s. Upgrade Sentinel and try again.", node.Name, name)
		}
	}
	return nil
}

func hasCapability(node *models.Node, name string) bool {
	supported, _ := capability(node, name)
	return supported
}

func requestOf(operation *models.NodeOperation) *apiwrite.Map {
	if operation != nil {
		if value, ok := operation.Request.Decode().(*apiwrite.Map); ok && value != nil {
			return value
		}
	}
	return apiwrite.M()
}

func jsonMap(value *models.JSON) *apiwrite.Map {
	if value != nil {
		if decoded, ok := value.Decode().(*apiwrite.Map); ok && decoded != nil {
			return decoded
		}
	}
	return apiwrite.M()
}

func resultOf(operation *models.NodeOperation) *apiwrite.Map {
	return jsonMap(operation.Result)
}

func groupWorkloadIDs(operation *models.NodeOperation) []int64 {
	request := requestOf(operation)
	group, _ := request.Get("group").([]any)
	ids := make([]int64, 0, len(group))
	for _, item := range group {
		if entry, ok := item.(*apiwrite.Map); ok && entry != nil {
			ids = append(ids, apiwrite.Int(entry.Get("workload_id")))
		}
	}
	return ids
}

func isRecovery(operation *models.NodeOperation) bool {
	request := requestOf(operation)
	value, present := request.Get("recovery"), request.Has("recovery")
	return present && value != nil
}

func latestRevision(ctx context.Context, workloadID int64) (*models.NodeWorkloadRevision, error) {
	return models.First[models.NodeWorkloadRevision](ctx, "id DESC", "node_workload_id=$1", workloadID)
}

func revisionByID(ctx context.Context, workloadID, revisionID int64) (*models.NodeWorkloadRevision, error) {
	return models.First[models.NodeWorkloadRevision](ctx, "", "id=$1 AND node_workload_id=$2", revisionID, workloadID)
}

func placedOn(ctx context.Context, workloadID, nodeID int64) (bool, error) {
	return models.Exists[models.NodeWorkload](ctx, "id=$1 AND id IN (SELECT node_workload_id FROM node_workload_nodes WHERE node_id=$2)", workloadID, nodeID)
}

func placementsOn(ctx context.Context, workloadID, nodeID int64) ([]*placement, error) {
	return models.Select[placement](ctx, "SELECT node_workload_id, node_id, instance, container_ip, next_container_ip FROM node_workload_nodes WHERE node_workload_id=$1 AND node_id=$2", workloadID, nodeID)
}

func instanceCount(ctx context.Context, workloadID, nodeID int64) (int, error) {
	list, err := placementsOn(ctx, workloadID, nodeID)
	return len(list), err
}

// workloadGroup gives the workload and the other services of its volume group (decision 0024),
// this workload first. It does not read the revisions yet.
func workloadGroup(ctx context.Context, workload *models.NodeWorkload) ([]*models.NodeWorkload, error) {
	if workload.NodeStackID == nil {
		return []*models.NodeWorkload{workload}, nil
	}
	mounts, err := models.Select[volumeMount](ctx, `SELECT m.node_volume_id, m.node_workload_id FROM node_volume_mounts m
JOIN node_workloads w ON w.id=m.node_workload_id WHERE w.node_stack_id=$1`, *workload.NodeStackID)
	if err != nil {
		return nil, err
	}
	ids := []int64{workload.ID}
	for {
		before := len(ids)
		volumes := []int64{}
		for _, mount := range mounts {
			if slices.Contains(ids, mount.Workload) && !slices.Contains(volumes, mount.Volume) {
				volumes = append(volumes, mount.Volume)
			}
		}
		for _, mount := range mounts {
			if slices.Contains(volumes, mount.Volume) && !slices.Contains(ids, mount.Workload) {
				ids = append(ids, mount.Workload)
			}
		}
		if len(ids) == before {
			break
		}
	}
	if len(ids) == 1 {
		return []*models.NodeWorkload{workload}, nil
	}
	others := []int64{}
	for _, id := range ids {
		if id != workload.ID {
			others = append(others, id)
		}
	}
	slices.Sort(others)
	found, err := models.Related[models.NodeWorkload](ctx, others)
	if err != nil {
		return nil, err
	}
	out := []*models.NodeWorkload{workload}
	for _, id := range others {
		if item := found[id]; item != nil {
			out = append(out, item)
		}
	}
	return out, nil
}

// groupMembers gives each workload of the volume group with its deploy revision: the given
// revision for the first workload, else the latest revision. Every other service must run on the
// source.
func groupMembers(u *apiwrite.Unit, workload *models.NodeWorkload, source *models.Node, revision *models.NodeWorkloadRevision) ([]member, error) {
	group, err := workloadGroup(u.Ctx, workload)
	if err != nil {
		return nil, err
	}
	if len(group) > 1 {
		ids := make([]int64, 0, len(group)-1)
		for _, item := range group[1:] {
			ids = append(ids, item.ID)
		}
		slices.Sort(ids)
		for _, id := range ids {
			if _, err := models.Lock[models.NodeWorkload](u.Ctx, id); err != nil {
				return nil, err
			}
		}
	}
	out := make([]member, 0, len(group))
	for _, item := range group {
		if item.ID == workload.ID {
			if revision == nil {
				if revision, err = latestRevision(u.Ctx, workload.ID); err != nil {
					return nil, err
				}
				if revision == nil {
					return nil, refuse("The workload has no revision to deploy.")
				}
			}
			out = append(out, member{item, revision})
			continue
		}
		placed, err := placedOn(u.Ctx, item.ID, source.ID)
		if err != nil {
			return nil, err
		}
		if !placed {
			return nil, refuse("The service %s shares a volume with %s, but it does not run on %s. Deploy it there first.",
				text(item.StackService), text(workload.StackService), source.Name)
		}
		itemRevision, err := latestRevision(u.Ctx, item.ID)
		if err != nil {
			return nil, err
		}
		if itemRevision == nil {
			return nil, refuse("Deploy the service %s first. It shares a volume with %s, so it moves with it.",
				text(item.StackService), text(workload.StackService))
		}
		out = append(out, member{item, itemRevision})
	}
	return out, nil
}

// movingGroup reads the group of a move operation from its request. A deleted service is left out.
func movingGroup(ctx context.Context, operation *models.NodeOperation, source *models.Node) ([]member, error) {
	group := []member{}
	if operation.NodeWorkloadID == nil {
		return group, nil
	}
	workload, err := models.First[models.NodeWorkload](ctx, "", "id=$1 AND team_id=$2", *operation.NodeWorkloadID, source.TeamID)
	if err != nil || workload == nil {
		return group, err
	}
	var revision *models.NodeWorkloadRevision
	if operation.NodeWorkloadRevisionID != nil {
		revision, err = revisionByID(ctx, workload.ID, *operation.NodeWorkloadRevisionID)
		if err != nil {
			return nil, err
		}
	}
	group = append(group, member{workload, revision})
	request := requestOf(operation)
	items, _ := request.Get("group").([]any)
	for _, item := range items {
		entry, ok := item.(*apiwrite.Map)
		if !ok || entry == nil {
			continue
		}
		memberWorkload, err := models.First[models.NodeWorkload](ctx, "", "id=$1 AND team_id=$2", apiwrite.Int(entry.Get("workload_id")), source.TeamID)
		if err != nil {
			return nil, err
		}
		if memberWorkload == nil {
			continue
		}
		memberRevision, err := revisionByID(ctx, memberWorkload.ID, apiwrite.Int(entry.Get("revision_id")))
		if err != nil {
			return nil, err
		}
		group = append(group, member{memberWorkload, memberRevision})
	}
	return group, nil
}

// deployOrder sorts the group in the depends_on order of its stack, so a service starts after the
// services that it waits for. A stack without a rule keeps the order of the group.
func deployOrder(ctx context.Context, group []member) []member {
	if len(group) < 2 {
		return group
	}
	stackID := group[0].workload.NodeStackID
	if stackID == nil {
		return group
	}
	stack, err := models.First[models.NodeStack](ctx, "", "id=$1", *stackID)
	if err != nil || stack == nil {
		return group
	}
	document := jsonMap(&stack.ComposeParsed)
	services := document.Child("services")
	if services == nil || services.Len() == 0 {
		return group
	}
	byName := map[string]member{}
	names := []string{}
	for _, item := range group {
		if item.workload.StackService == nil {
			continue
		}
		name := *item.workload.StackService
		byName[name] = item
		names = append(names, name)
	}
	waits := map[string][]string{}
	for _, name := range names {
		service, _ := services.Get(name).(*apiwrite.Map)
		if service == nil {
			continue
		}
		switch list := service.Get("depends_on").(type) {
		case []any:
			for _, dependency := range list {
				other := apiwrite.String(dependency)
				if _, present := byName[other]; present {
					waits[name] = append(waits[name], other)
				}
			}
		case *apiwrite.Map:
			for _, other := range list.Keys() {
				if _, present := byName[other]; present {
					waits[name] = append(waits[name], other)
				}
			}
		}
	}
	ordered := []member{}
	done := map[string]bool{}
	for len(ordered) < len(names) {
		progress := false
		for _, name := range names {
			if done[name] {
				continue
			}
			ready := true
			for _, wait := range waits[name] {
				if !done[wait] {
					ready = false
					break
				}
			}
			if ready {
				ordered = append(ordered, byName[name])
				done[name] = true
				progress = true
			}
		}
		if !progress {
			return group
		}
	}
	return ordered
}

// volumesOn returns every volume with data of the workloads, each once, ordered by id. It refuses
// a volume that is on another Node than the source.
func volumesOn(ctx context.Context, workloads []member, source *models.Node) ([]*models.NodeVolume, error) {
	ids := []int64{}
	for _, item := range workloads {
		own, err := models.Pluck[models.NodeVolume, int64](ctx, "id", "id", "node_workload_id=$1", item.workload.ID)
		if err != nil {
			return nil, err
		}
		ids = append(ids, own...)
		if item.workload.NodeStackID != nil {
			shared, err := models.Pluck[models.NodeVolume, int64](ctx, "id", "id",
				"id IN (SELECT node_volume_id FROM node_volume_mounts WHERE node_workload_id=$1)", item.workload.ID)
			if err != nil {
				return nil, err
			}
			ids = append(ids, shared...)
		}
	}
	unique := []int64{}
	for _, id := range ids {
		if !slices.Contains(unique, id) {
			unique = append(unique, id)
		}
	}
	if len(unique) == 0 {
		return nil, nil
	}
	slices.Sort(unique)
	volumes, err := models.List[models.NodeVolume](ctx, "id", "id=ANY($1) AND node_id IS NOT NULL", unique)
	if err != nil {
		return nil, err
	}
	for _, volume := range volumes {
		if volume.NodeID == nil || *volume.NodeID == source.ID {
			continue
		}
		other, err := models.First[models.Node](ctx, "", "id=$1", *volume.NodeID)
		if err != nil {
			return nil, err
		}
		name := "another server"
		if other != nil {
			name = other.Name
		}
		return nil, refuse("The volume %s is on server %s, not on %s.", volume.Name, name, source.Name)
	}
	return volumes, nil
}

// volumesToTransfer gives the volumes that a move copies and checks that both Nodes can move them
// (decision 0007). A kept copy of a failed move on the target blocks a move to that target.
func volumesToTransfer(u *apiwrite.Unit, workloads []member, source, target *models.Node) ([]*models.NodeVolume, error) {
	volumes, err := volumesOn(u.Ctx, workloads, source)
	if err != nil || len(volumes) == 0 {
		return volumes, err
	}
	for _, capability := range []string{protocol.CapabilityVolumeServe, protocol.CapabilityVolumeDelete, protocol.CapabilityVolumeTransfer, protocol.CapabilityWorkloadStopTimeout} {
		if err := ensureReportedCapability(source, capability); err != nil {
			return nil, err
		}
	}
	for _, capability := range []string{protocol.CapabilityVolumeReceive, protocol.CapabilityVolumeMounts, protocol.CapabilityVolumeDelete, protocol.CapabilityVolumeTransfer, protocol.CapabilityVolumeVerify} {
		if err := ensureReportedCapability(target, capability); err != nil {
			return nil, err
		}
	}
	if apiwrite.Blank(target.WireGuardIP) || *target.WireGuardIP == "" {
		return nil, refuse("Server %s has no mesh address yet. Wait until the cluster network is ready.", target.Name)
	}
	volumeIDs := make([]int64, len(volumes))
	names := map[int64]string{}
	for i, volume := range volumes {
		volumeIDs[i] = volume.ID
		names[volume.ID] = volume.Name
	}
	copies, err := models.List[models.NodeVolumeCopy](u.Ctx, "id",
		"node_volume_id=ANY($1) AND node_id=$2 AND podman_name IS NULL AND state=$3 AND kept_from_failed_move=true", volumeIDs, target.ID, stateRetained)
	if err != nil {
		return nil, err
	}
	if len(copies) > 0 {
		volume := names[copies[0].NodeVolumeID]
		return nil, refuse("Server %s has a retained copy of the volume %s from a failed move, which may contain writes made there. "+
			"A move to %s would overwrite it. Save the data that you need from it, then delete the copy in Storage > Retained copies.", target.Name, volume, target.Name)
	}
	return volumes, nil
}

// ensureRecoverable refuses a recovery move of a workload with volume data (decision 0014).
func ensureRecoverable(ctx context.Context, workloads []member, source *models.Node) error {
	volumes, err := volumesOn(ctx, workloads, source)
	if err != nil {
		return err
	}
	if len(volumes) == 0 {
		return nil
	}
	kind := "application"
	if len(workloads) > 0 && workload.IsDatabase(workloads[0].workload) {
		kind = "database"
	}
	return refuse("This %s has volume data on server %s, which is offline. Coolify does not restore data from backups, so the %s cannot move until %s is back online.",
		kind, source.Name, kind, source.Name)
}

// idsWithRunningBackup gives the volumes that a running backup reads now.
func idsWithRunningBackup(ctx context.Context, volumeIDs []int64, now time.Time) ([]int64, error) {
	if len(volumeIDs) == 0 {
		return nil, nil
	}
	type row struct {
		VolumeID int64      `db:"backupable_id"`
		Timeout  *int64     `db:"timeout"`
		Created  *time.Time `db:"created_at"`
	}
	rows, err := models.Select[row](ctx, `SELECT b.backupable_id, b.timeout, e.created_at FROM scheduled_volume_backup_executions e
JOIN scheduled_volume_backups b ON b.id=e.scheduled_volume_backup_id
WHERE e.status='running' AND b.backupable_type=$1 AND b.backupable_id=ANY($2)`, `App\Models\NodeVolume`, volumeIDs)
	if err != nil {
		return nil, err
	}
	var out []int64
	for _, item := range rows {
		timeout := int64(36000)
		if item.Timeout != nil {
			timeout = *item.Timeout
		}
		if item.Created != nil && item.Created.After(now.Add(-time.Duration(timeout+120)*time.Second)) && !slices.Contains(out, item.VolumeID) {
			out = append(out, item.VolumeID)
		}
	}
	return out, nil
}

// moveBlockedReason is FetchNodeImage::moveBlockedReason(): why a local image cannot move, or "".
func moveBlockedReason(ctx context.Context, source, target *models.Node, revision *models.NodeWorkloadRevision, recovery bool) (string, error) {
	if revision == nil || revision.Image == nil || !nodeimage.Local(*revision.Image) || source.ID == target.ID {
		return "", nil
	}
	if recovery {
		ok, err := hasOnlineImageSource(ctx, target, revision)
		if err != nil || ok {
			return "", err
		}
		return fmt.Sprintf("The image is only on %s, which is offline. Deploy the application again, then recover it.", source.Name), nil
	}
	old := []string{}
	if !hasCapability(source, protocol.CapabilityImageServe) {
		old = append(old, source.Name)
	}
	if !hasCapability(target, protocol.CapabilityImageFetch) {
		if !slices.Contains(old, target.Name) {
			old = append(old, target.Name)
		}
	}
	if len(old) > 0 {
		joined := strings.Join(old, " and ")
		return fmt.Sprintf("The image is only on %s, and Sentinel on %s cannot copy it. Upgrade Sentinel on %s, or deploy the application again, then move it.",
			source.Name, joined, joined), nil
	}
	return "", nil
}

// hasOnlineImageSource is FetchNodeImage::hasOnlineSource().
func hasOnlineImageSource(ctx context.Context, target *models.Node, revision *models.NodeWorkloadRevision) (bool, error) {
	if revision.Image == nil {
		return false, nil
	}
	image := *revision.Image
	revisionIDs, err := models.Pluck[models.NodeWorkloadRevision, int64](ctx, "id", "id", "node_workload_id=$1 AND image=$2", revision.NodeWorkloadID, image)
	if err != nil {
		return false, err
	}
	builds, err := models.List[models.NodeBuild](ctx, "id DESC", "node_workload_id=$1 AND image=$2 AND status='succeeded'", revision.NodeWorkloadID, image)
	if err != nil {
		return false, err
	}
	for _, build := range builds {
		if build.NodeID != nil && *build.NodeID == target.ID {
			return true, nil
		}
	}
	if len(revisionIDs) > 0 {
		containers, err := models.Exists[models.NodeContainer](ctx, "node_id=$1 AND node_workload_revision_id=ANY($2)", target.ID, revisionIDs)
		if err != nil || containers {
			return containers, err
		}
		ran, err := models.Pluck[models.NodeOperation, int64](ctx, "node_id", "id", "node_id=$1 AND node_workload_revision_id=ANY($2) AND command_type IN ('workload.deploy.v1','workload.move.v1') AND status='succeeded'", target.ID, revisionIDs)
		if err != nil || len(ran) > 0 {
			return len(ran) > 0, err
		}
	}
	if target.NodeClusterID == nil {
		return false, nil
	}
	ids := []int64{}
	for _, build := range builds {
		if build.NodeID != nil && !slices.Contains(ids, *build.NodeID) {
			ids = append(ids, *build.NodeID)
		}
	}
	if len(revisionIDs) > 0 {
		fromOps, err := models.Pluck[models.NodeOperation, int64](ctx, "node_id", "id",
			"node_workload_revision_id=ANY($1) AND command_type IN ('workload.deploy.v1','workload.move.v1') AND status='succeeded'", revisionIDs)
		if err != nil {
			return false, err
		}
		ids = append(ids, fromOps...)
		fromContainers, err := models.Pluck[models.NodeContainer, int64](ctx, "node_id", "id", "node_workload_revision_id=ANY($1)", revisionIDs)
		if err != nil {
			return false, err
		}
		ids = append(ids, fromContainers...)
	}
	for _, id := range ids {
		if id == target.ID {
			continue
		}
		node, err := models.First[models.Node](ctx, "", "id=$1 AND team_id=$2 AND node_cluster_id=$3", id, target.TeamID, *target.NodeClusterID)
		if err != nil {
			return false, err
		}
		if node == nil || !nodenetwork.Connected(node) || IsOffline(node) || !hasCapability(node, protocol.CapabilityImageServe) {
			continue
		}
		return true, nil
	}
	return false, nil
}

// architectureMismatch checks a built image against the target architecture. Images that Coolify
// cannot read fit every server, as in ReadImageArchitectures.
func architectureMismatch(ctx context.Context, target *models.Node, revision *models.NodeWorkloadRevision) (string, error) {
	if revision == nil || revision.Image == nil {
		return "", nil
	}
	own := workload.Architecture(target)
	if own == "" {
		return "", nil
	}
	builds, err := models.List[models.NodeBuild](ctx, "id DESC", "image=$1 AND status='succeeded' AND architecture IS NOT NULL AND architecture<>'' LIMIT 1", *revision.Image)
	if err != nil {
		return "", err
	}
	if len(builds) == 0 || builds[0].Architecture == nil || *builds[0].Architecture == "" {
		return "", nil
	}
	architecture := strings.ToLower(strings.TrimSpace(*builds[0].Architecture))
	aliases := map[string]string{"x86_64": "amd64", "x86-64": "amd64", "aarch64": "arm64", "arm64/v8": "arm64", "armv7l": "arm/v7", "i386": "386", "i686": "386"}
	if alias := aliases[architecture]; alias != "" {
		architecture = alias
	}
	if architecture == own {
		return "", nil
	}
	return fmt.Sprintf("Server %s has the %s CPU architecture, but the image is only for %s.", target.Name, own, architecture), nil
}

// checkMoveRevision checks the privileges and target architecture of one member.
func checkMoveRevision(u *apiwrite.Unit, source, target *models.Node, item member, recovery bool, requester *int64, groupSize int) error {
	kind := "This " + kindLabel(item.workload)
	if groupSize > 1 {
		kind = "The service " + text(item.workload.StackService)
	}
	reason, err := moveBlockedReason(u.Ctx, source, target, item.revision, recovery)
	if err != nil {
		return err
	}
	if reason != "" {
		return refuse("%s cannot move. %s", kind, reason)
	}
	configuration, err := workload.ReadRevisionConfiguration(u, item.revision)
	if err != nil {
		return err
	}
	subject := kind
	if groupSize > 1 {
		subject = "The service " + text(item.workload.StackService)
	}
	if !apiwrite.Blank(configuration.Get("container_socket_paths")) && requester != nil {
		if admin, err := workload.IsAdmin(u, requester, item.workload.TeamID); err != nil {
			return err
		} else if !admin {
			return &workload.Refusal{Message: workload.SocketRefusal(subject), Denied: true}
		}
	}
	options, _ := configuration.Get("runtime_options").(*apiwrite.Map)
	if reason := isolation.Refusal(options, subject); reason != "" && requester != nil {
		if admin, err := workload.IsAdmin(u, requester, item.workload.TeamID); err != nil {
			return err
		} else if !admin {
			return &workload.Refusal{Message: reason, Denied: true}
		}
	}
	if mismatch, err := architectureMismatch(u.Ctx, target, item.revision); err != nil {
		return err
	} else if mismatch != "" {
		if groupSize > 1 {
			return refuse("The service %s cannot move. %s Select a server with one of these architectures.", text(item.workload.StackService), mismatch)
		}
		return refuse("%s Select a server with one of these architectures.", mismatch)
	}
	return nil
}

func kindLabel(item *models.NodeWorkload) string {
	if workload.IsDatabase(item) {
		return "database"
	}
	return "application"
}

// activeMoves gives the workloads of ids that an unfinished move moves.
func activeMoves(ctx context.Context, ids []int64) ([]int64, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	operations, err := models.List[models.NodeOperation](ctx, "id",
		"command_type=$1 AND status IN ($2,$3,$4,$5,$6)", Command, clusternode.Queued, clusternode.Dispatched,
		clusternode.Running, clusternode.Verifying, clusternode.Uncertain)
	if err != nil {
		return nil, err
	}
	var out []int64
	for _, operation := range operations {
		moving := []int64{}
		if operation.NodeWorkloadID != nil {
			moving = append(moving, *operation.NodeWorkloadID)
		}
		moving = append(moving, groupWorkloadIDs(operation)...)
		for _, id := range ids {
			if slices.Contains(moving, id) && !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	return out, nil
}

func receivedClusterTraffic(ctx context.Context, item *models.NodeWorkload) (bool, error) {
	if len(nodenetwork.Routes(item)) > 0 || item.NodeStackID != nil {
		return true, nil
	}
	if ports, err := models.Exists[models.NodePublishedPort](ctx, "node_workload_id=$1", item.ID); err != nil || ports {
		return ports, err
	}
	if !item.IsOutboundEnabled {
		return true, nil
	}
	if item.PreviewOfID != nil {
		parent, err := models.First[models.NodeWorkload](ctx, "", "id=$1", *item.PreviewOfID)
		if err != nil {
			return false, err
		}
		if parent != nil && !parent.IsOutboundEnabled {
			return true, nil
		}
	}
	return false, nil
}

func anyRouted(ctx context.Context, group []member) (bool, error) {
	for _, item := range group {
		routed, err := receivedClusterTraffic(ctx, item.workload)
		if err != nil {
			return false, err
		}
		if routed {
			return true, nil
		}
	}
	return false, nil
}

// transferSecret derives the one-time rsync secret from the operation, so a retry and cleanup
// get the same value without storing it.
func transferSecret(operation *models.NodeOperation) string {
	mac := hmac.New(sha256.New, []byte(config.Get().App.Key))
	mac.Write([]byte(operation.UUID))
	return hex.EncodeToString(mac.Sum(nil))
}

// exists runs models.Exists in its own short transaction.
func exists[T models.Model](ctx context.Context, s *apiwrite.Service, condition string, args ...any) (bool, error) {
	found := false
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		found, err = models.Exists[T](u.Ctx, condition, args...)
		return err
	})
	return found, err
}

// checkpoint merges values into the result of the operation, under its row lock.
func checkpoint(ctx context.Context, s *apiwrite.Service, operationID int64, values *apiwrite.Map) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		return checkpointUnit(u, operationID, values)
	})
}

func checkpointUnit(u *apiwrite.Unit, operationID int64, values *apiwrite.Map) error {
	operation, err := models.Lock[models.NodeOperation](u.Ctx, operationID)
	if err != nil || operation == nil {
		return err
	}
	result := resultOf(operation)
	for _, key := range values.Keys() {
		result.Set(key, values.Get(key))
	}
	return models.Update(u.Ctx, operation, apiwrite.M("result", result))
}

func appendResultID(u *apiwrite.Unit, operationID int64, key string, value int64) error {
	operation, err := models.Lock[models.NodeOperation](u.Ctx, operationID)
	if err != nil || operation == nil {
		return err
	}
	result := resultOf(operation)
	items, _ := result.Get(key).([]any)
	exists := false
	for _, item := range items {
		if apiwrite.Int(item) == value {
			exists = true
			break
		}
	}
	if !exists {
		items = append(append([]any{}, items...), value)
	}
	result.Set(key, items)
	return models.Update(u.Ctx, operation, apiwrite.M("result", result))
}

func nowOf(s *apiwrite.Service) time.Time {
	if s != nil && s.Clock != nil {
		return s.Clock().UTC()
	}
	return time.Now().UTC()
}

// touchOperation keeps an active move fresh for stale operation recovery.
func touchOperation(ctx context.Context, s *apiwrite.Service, operationID int64) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		operation, err := models.Lock[models.NodeOperation](u.Ctx, operationID)
		if err != nil || operation == nil || clusternode.Final(operation.Status) {
			return err
		}
		return models.Update(u.Ctx, operation, apiwrite.M("updated_at", u.Now()))
	})
}

func transition(ctx context.Context, s *apiwrite.Service, operationID int64, to string, columns *apiwrite.Map) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		if _, err := models.Lock[models.NodeOperation](u.Ctx, operationID); err != nil {
			return err
		}
		_, err := clusternode.Transition(u, operationID, to, columns)
		return err
	})
}

// claim moves the operation from the status that the caller read. It returns false when another
// worker changed it first.
func claim(ctx context.Context, s *apiwrite.Service, operationID int64, expected, to string) (bool, error) {
	claimed := false
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		operation, err := models.Lock[models.NodeOperation](u.Ctx, operationID)
		if err != nil || operation == nil {
			return err
		}
		if operation.Status != expected {
			return nil
		}
		if _, err := clusternode.Transition(u, operationID, to, nil); err != nil {
			if errors.Is(err, clusternode.ErrTransition) {
				return nil
			}
			return err
		}
		claimed = true
		return nil
	})
	return claimed, err
}

// waitFinal polls an operation until it reaches a final status or the deadline passes.
func waitFinal(ctx context.Context, s *apiwrite.Service, operationID int64, deadline time.Time, parentID int64) (*models.NodeOperation, error) {
	var last *models.NodeOperation
	for {
		err := s.InTx(ctx, func(u *apiwrite.Unit) error {
			operation, err := models.First[models.NodeOperation](u.Ctx, "", "id=$1", operationID)
			last = operation
			return err
		})
		if err != nil {
			return nil, err
		}
		if last == nil || clusternode.Final(last.Status) {
			return last, nil
		}
		if !time.Now().Before(deadline) {
			return last, nil
		}
		if parentID != 0 {
			_ = touchOperation(ctx, s, parentID)
		}
		if err := phpSleep(ctx, time.Second); err != nil {
			return last, err
		}
	}
}

func phpSleep(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// logInfo writes a message without secrets.
func logInfo(format string, args ...any) { log.Printf("nodemove: "+format, args...) }
