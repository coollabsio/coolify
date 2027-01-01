package nodefailover

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusteradmin"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/nodeimage"
	"app/internal/nodelink"
	"app/internal/nodemove"
	"app/internal/remote"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

type movedItem struct {
	Name   string `json:"name"`
	Target string `json:"target"`
}

type needsItem struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

func nowOf(s *apiwrite.Service) time.Time {
	if s != nil && s.Clock != nil {
		return s.Clock().UTC()
	}
	return time.Now().UTC()
}

func boolPtr(value bool) *bool { return &value }

func isDue(ctx context.Context, s *apiwrite.Service, node *models.Node) (bool, error) {
	if !Enabled {
		return false, nil
	}
	if node.NodeClusterID == nil {
		return false, nil
	}
	cluster, err := models.First[models.NodeCluster](s.Context(ctx), "", "id=$1", *node.NodeClusterID)
	if err != nil || cluster == nil {
		return false, err
	}
	if cluster.IsFailoverPaused || node.UnreachableNotifiedAt == nil {
		return false, nil
	}
	count, err := models.Count[models.Node](s.Context(ctx), "node_cluster_id=$1", cluster.ID)
	if err != nil || count < 2 {
		return false, err
	}
	state := ""
	if node.FailoverState != nil {
		state = *node.FailoverState
	}
	if state == StateRunning {
		return true, nil
	}
	if state == StateDone || !clusteradmin.IsOffline(node) {
		return false, nil
	}
	now := nowOf(s)
	if state == StateWitnessed && node.FailoverStartedAt != nil && node.FailoverStartedAt.After(now.Add(-WitnessRecheck)) {
		return false, nil
	}
	if !node.UnreachableNotifiedAt.Add(time.Duration(cluster.FailoverDelaySeconds) * time.Second).Before(now) {
		return false, nil
	}
	list, err := candidates(ctx, node)
	return len(list) > 0, err
}

func run(ctx context.Context, d *live.Deps, nodeID int64) (int, error) {
	if !Enabled {
		return 0, nil
	}
	s := d.Write
	node, err := models.First[models.Node](s.Context(ctx), "", "id=$1", nodeID)
	if err != nil || node == nil {
		return 0, err
	}
	running := node.FailoverState != nil && *node.FailoverState == StateRunning
	if !running {
		started, err := start(ctx, d, s, node)
		if err != nil || !started {
			return 0, err
		}
		if node, err = models.First[models.Node](s.Context(ctx), "", "id=$1", nodeID); err != nil || node == nil {
			return 0, err
		}
	}
	return step(ctx, d, s, node)
}

func start(ctx context.Context, d *live.Deps, s *apiwrite.Service, node *models.Node) (bool, error) {
	due, err := isDue(ctx, s, node)
	if err != nil || !due {
		return false, err
	}
	witness, err := witness(ctx, s, node)
	if err != nil || witness == nil {
		return false, err
	}
	if *witness {
		first := false
		err := s.InTx(ctx, func(u *apiwrite.Unit) error {
			locked, err := models.Lock[models.Node](u.Ctx, node.ID)
			if err != nil || locked == nil {
				return err
			}
			if locked.FailoverState == nil {
				first = true
			}
			return models.UpdateQuietly(u.Ctx, locked, apiwrite.M("failover_state", StateWitnessed, "failover_started_at", u.Now()))
		})
		if err != nil {
			return false, err
		}
		if first {
			if err := notifyPaused(ctx, d, node); err != nil {
				return false, err
			}
		}
		return false, nil
	}
	claimed := false
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		locked, err := models.Lock[models.Node](u.Ctx, node.ID)
		if err != nil || locked == nil {
			return err
		}
		state := ""
		if locked.FailoverState != nil {
			state = *locked.FailoverState
		}
		if state != "" && state != StateWitnessed {
			return nil
		}
		claimed = true
		return models.UpdateQuietly(u.Ctx, locked, apiwrite.M("failover_state", StateRunning, "failover_started_at", u.Now()))
	})
	return claimed, err
}

func notifyPaused(ctx context.Context, d *live.Deps, node *models.Node) error {
	exists, err := models.Exists[models.Team](d.Write.Context(ctx), "id=$1", node.TeamID)
	if err != nil || !exists {
		return err
	}
	return d.ServerEnv().Notify(ctx, node.TeamID, `Node\Failover`, handoff.Args{
		"node": handoff.Model("Node", node.ID), "paused": true, "moved": []movedItem{}, "needsYou": []needsItem{},
	})
}

// witness is FailOverNode::witness(): true when an online peer saw a WireGuard handshake from the
// Node in the window, false when most peers answered and none saw one, nil when too few answered.
func witness(ctx context.Context, s *apiwrite.Service, node *models.Node) (*bool, error) {
	if node.NodeClusterID == nil {
		return nil, nil
	}
	cluster, err := models.First[models.NodeCluster](s.Context(ctx), "", "id=$1", *node.NodeClusterID)
	if err != nil || cluster == nil {
		return nil, err
	}
	if node.WireGuardPublicKey == nil || strings.TrimSpace(*node.WireGuardPublicKey) == "" {
		return nil, nil
	}
	peers, err := models.List[models.Node](s.Context(ctx), "id", "node_cluster_id=$1 AND is_usable AND id<>$2", cluster.ID, node.ID)
	if err != nil {
		return nil, err
	}
	var eligible []*models.Node
	for _, peer := range peers {
		if !nodenetworkConnected(peer) {
			continue
		}
		if supported, _ := clusternode.Supports(peer, protocol.CapabilityWireguardInspect); !supported {
			continue
		}
		eligible = append(eligible, peer)
	}
	if len(eligible) == 0 {
		return nil, nil
	}
	link := clusternode.Link()
	answered := 0
	for _, peer := range eligible {
		hash := ""
		if observed, ok := peer.NetworkObservedState.Decode().(*apiwrite.Map); ok && observed != nil {
			hash = apiwrite.String(observed.Get("configuration_hash"))
		}
		callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		result, err := nodelink.Send(callCtx, link, peer.UUID, &controlv1.Command{
			CommandType: protocol.CapabilityWireguardInspect,
			Payload: &controlv1.Command_WireguardInspect{WireguardInspect: &controlv1.WireguardInspectRequest{
				Interface: cluster.WireGuardInterface, ExpectedRevision: uint64(cluster.DesiredRevision), ExpectedHash: hash,
			}},
		})
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		inspect := result.GetWireguardInspect()
		if inspect == nil || inspect.GetPublicKey() == "" || inspect.GetDrifted() {
			continue
		}
		var entry *controlv1.WireguardPeerState
		for _, state := range inspect.GetPeers() {
			if state.GetPublicKey() == *node.WireGuardPublicKey {
				entry = state
				break
			}
		}
		if entry == nil {
			continue
		}
		answered++
		handshake := entry.GetLatestHandshakeUnixSeconds()
		observed := result.GetObservedAtUnixMs() / 1000
		if handshake > 0 && observed-handshake < int64(WitnessWindow/time.Second) {
			return boolPtr(true), nil
		}
	}
	if answered > 0 && answered*2 > len(eligible) {
		return boolPtr(false), nil
	}
	return nil, nil
}

// nodenetworkConnected is nodenetwork.Connected, kept private here to name the rule once.
func nodenetworkConnected(node *models.Node) bool {
	return node.IsUsable && node.IsReachable
}

func step(ctx context.Context, d *live.Deps, s *apiwrite.Service, node *models.Node) (int, error) {
	dbCtx := s.Context(ctx)
	now := d.Now()
	since := now
	if node.FailoverStartedAt != nil {
		since = *node.FailoverStartedAt
	}
	cache := d.Cache()
	moves, err := movesSince(dbCtx, node, since)
	if err != nil {
		return 0, err
	}
	builds, err := buildsSince(dbCtx, node, since)
	if err != nil {
		return 0, err
	}
	replaced, err := getReplaced(ctx, cache, node)
	if err != nil {
		return 0, err
	}
	failures, err := getFailures(ctx, cache, node)
	if err != nil {
		return 0, err
	}
	active := 0
	for _, move := range moves {
		if !clusternode.Final(move.Status) {
			active++
		}
	}
	for _, build := range builds {
		if !buildFinal(build.Status) {
			active++
		}
	}
	replacedIDs := map[int64]bool{}
	for _, entry := range replaced {
		replacedIDs[entry.id] = true
	}
	if len(replacedIDs) > 0 {
		operations, err := models.List[models.NodeOperation](dbCtx, "id",
			"command_type='workload.deploy.v1' AND requested_by_id IS NULL AND created_at>=$1", since)
		if err != nil {
			return 0, err
		}
		for _, operation := range operations {
			if operation.NodeWorkloadID != nil && replacedIDs[*operation.NodeWorkloadID] && !clusternode.Final(operation.Status) {
				active++
			}
		}
	}
	attempted := map[int64]bool{}
	for id := range replacedIDs {
		attempted[id] = true
	}
	for _, move := range moves {
		if move.NodeWorkloadID != nil {
			attempted[*move.NodeWorkloadID] = true
		}
		for _, id := range groupWorkloadIDs(move) {
			attempted[id] = true
		}
	}
	for _, build := range builds {
		attempted[build.NodeWorkloadID] = true
	}
	for _, failure := range failures {
		attempted[failure.id] = true
	}
	var cluster *models.NodeCluster
	if node.NodeClusterID != nil {
		if cluster, err = models.First[models.NodeCluster](dbCtx, "", "id=$1", *node.NodeClusterID); err != nil {
			return 0, err
		}
	}
	var pending []*models.NodeWorkload
	if clusteradmin.IsOffline(node) && (cluster == nil || !cluster.IsFailoverPaused) {
		list, err := candidates(dbCtx, node)
		if err != nil {
			return 0, err
		}
		for _, workloadRow := range list {
			if !attempted[workloadRow.ID] {
				pending = append(pending, workloadRow)
			}
		}
	}
	handled := 0
	limit := Concurrency - active
	if limit < 0 {
		limit = 0
	}
	for _, workloadRow := range pending {
		if handled >= limit {
			break
		}
		handled++
		moving, err := movingWorkloadIDs(dbCtx, []int64{workloadRow.ID})
		if err != nil {
			return 0, err
		}
		if len(moving) > 0 {
			continue
		}
		if err := processWorkload(ctx, s, cache, node, workloadRow); err != nil {
			reason := err.Error()
			if others, countErr := countOthers(dbCtx, workloadRow.ID, node.ID); countErr != nil {
				return 0, countErr
			} else if others > 0 {
				reason += fmt.Sprintf(" It runs with %d of %d replicas until a server is free.", others, workloadRow.Replicas)
			}
			if err := recordFailure(ctx, cache, node, workloadRow, reason); err != nil {
				return 0, err
			}
			continue
		}
		if workloadRow.Replicas <= 1 {
			active++
		}
	}
	if len(pending) > handled || active > 0 {
		return int(Poll / time.Second), nil
	}
	if err := finish(ctx, d, s, node, since); err != nil {
		return 0, err
	}
	return 0, nil
}

func processWorkload(ctx context.Context, s *apiwrite.Service, cache remote.Cache, source *models.Node, workloadRow *models.NodeWorkload) error {
	if workloadRow.Replicas > 1 {
		return replaceReplicas(ctx, s, cache, source, workloadRow)
	}
	return startFor(ctx, s, source, workloadRow)
}

// countOthers counts the placements of the workload on other Nodes, the replicas that keep serving.
func countOthers(ctx context.Context, workloadID, sourceNodeID int64) (int, error) {
	placements, err := workloadPlacements(ctx, workloadID)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, p := range placements {
		if p.NodeID != sourceNodeID {
			count++
		}
	}
	return count, nil
}

func startFor(ctx context.Context, s *apiwrite.Service, source *models.Node, workloadRow *models.NodeWorkload) error {
	revision, err := models.First[models.NodeWorkloadRevision](s.Context(ctx), "id DESC", "node_workload_id=$1", workloadRow.ID)
	if err != nil {
		return err
	}
	if revision == nil {
		return errors.New("The resource has no revision to move.")
	}
	target, err := targetForFailover(ctx, s, source, workloadRow, revision)
	if err != nil {
		return err
	}
	if nodeimage.Local(imageText(revision.Image)) {
		online, err := hasOnlineSource(ctx, s, target, revision)
		if err != nil {
			return err
		}
		if !online {
			return startRebuild(ctx, s, source, workloadRow, revision)
		}
	}
	return move(ctx, s, source, workloadRow, target)
}

func move(ctx context.Context, s *apiwrite.Service, source *models.Node, workloadRow *models.NodeWorkload, target *models.Node) error {
	_, err := nodemove.Create(ctx, s, nodemove.Request{
		WorkloadID: workloadRow.ID, SourceID: &source.ID, TargetID: &target.ID, FailoverSourceID: &source.ID, RequesterID: nil, KeepVolumes: false,
	})
	return err
}

func moveFrom(ctx context.Context, s *apiwrite.Service, source *models.Node, workloadRow *models.NodeWorkload) error {
	revision, err := models.First[models.NodeWorkloadRevision](s.Context(ctx), "id DESC", "node_workload_id=$1", workloadRow.ID)
	if err != nil {
		return err
	}
	if revision == nil {
		return errors.New("The resource has no revision to move.")
	}
	target, err := targetForFailover(ctx, s, source, workloadRow, revision)
	if err != nil {
		return err
	}
	return move(ctx, s, source, workloadRow, target)
}

func moveAfterBuild(ctx context.Context, s *apiwrite.Service, build *models.NodeBuild) error {
	if !Enabled || build == nil || build.FailoverSourceNodeID == nil {
		return nil
	}
	dbCtx := s.Context(ctx)
	source, err := models.First[models.Node](dbCtx, "", "id=$1", *build.FailoverSourceNodeID)
	if err != nil || source == nil {
		return err
	}
	workloadRow, err := models.First[models.NodeWorkload](dbCtx, "", "id=$1", build.NodeWorkloadID)
	if err != nil || workloadRow == nil {
		return err
	}
	if !clusteradmin.IsOffline(source) || workloadRow.DesiredState != "running" {
		return nil
	}
	placed, err := models.Exists[models.NodeWorkload](dbCtx,
		"id=$1 AND id IN (SELECT node_workload_id FROM node_workload_nodes WHERE node_id=$2)", workloadRow.ID, source.ID)
	if err != nil || !placed {
		return err
	}
	if err := moveFrom(ctx, s, source, workloadRow); err != nil {
		cache, cacheErr := s.Cache()
		if cacheErr != nil {
			return cacheErr
		}
		if recordErr := recordFailure(ctx, cache, source, workloadRow, err.Error()); recordErr != nil {
			return recordErr
		}
	}
	return nil
}

func movesSince(ctx context.Context, node *models.Node, since time.Time) ([]*models.NodeOperation, error) {
	return models.List[models.NodeOperation](ctx, "id",
		"node_id=$1 AND command_type=$2 AND requested_by_id IS NULL AND created_at>=$3", node.ID, nodemove.Command, since)
}

func buildsSince(ctx context.Context, node *models.Node, since time.Time) ([]*models.NodeBuild, error) {
	return models.List[models.NodeBuild](ctx, "id", "failover_source_node_id=$1 AND created_at>=$2", node.ID, since)
}

func buildFinal(status string) bool {
	return status == "succeeded" || status == "failed" || status == "cancelled"
}

func groupWorkloadIDs(operation *models.NodeOperation) []int64 {
	request, ok := operation.Request.Decode().(*apiwrite.Map)
	if !ok || request == nil {
		return nil
	}
	group, ok := request.Get("group").([]any)
	if !ok {
		return nil
	}
	var ids []int64
	for _, item := range group {
		member, ok := item.(*apiwrite.Map)
		if !ok || member == nil {
			continue
		}
		if id := apiwrite.Int(member.Get("workload_id")); id != 0 {
			ids = append(ids, id)
		}
	}
	return ids
}

func movingWorkloadIDs(ctx context.Context, ids []int64) ([]int64, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	targets := map[int64]bool{}
	for _, id := range ids {
		targets[id] = true
	}
	operations, err := models.List[models.NodeOperation](ctx, "id",
		"command_type=$1 AND status IN ('queued','dispatched','running','verifying','uncertain')", nodemove.Command)
	if err != nil {
		return nil, err
	}
	found := map[int64]bool{}
	for _, operation := range operations {
		if operation.NodeWorkloadID != nil && targets[*operation.NodeWorkloadID] {
			found[*operation.NodeWorkloadID] = true
		}
		for _, id := range groupWorkloadIDs(operation) {
			if targets[id] {
				found[id] = true
			}
		}
	}
	var out []int64
	for _, id := range ids {
		if found[id] {
			out = append(out, id)
		}
	}
	return out, nil
}

func upsertFailure(list []failureEntry, entry failureEntry) []failureEntry {
	for i := range list {
		if list[i].id == entry.id {
			list[i] = entry
			return list
		}
	}
	return append(list, entry)
}

func finish(ctx context.Context, d *live.Deps, s *apiwrite.Service, node *models.Node, since time.Time) error {
	claimed := false
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		locked, err := models.Lock[models.Node](u.Ctx, node.ID)
		if err != nil || locked == nil {
			return err
		}
		if locked.FailoverState == nil || *locked.FailoverState != StateRunning {
			return nil
		}
		claimed = true
		return models.UpdateQuietly(u.Ctx, locked, apiwrite.M("failover_state", StateDone))
	})
	if err != nil || !claimed {
		return err
	}
	dbCtx := s.Context(ctx)
	moves, err := movesSince(dbCtx, node, since)
	if err != nil {
		return err
	}
	moved := []movedItem{}
	for _, operation := range moves {
		if operation.Status != clusternode.Succeeded || operation.NodeWorkloadID == nil {
			continue
		}
		workloadRow, err := models.First[models.NodeWorkload](dbCtx, "", "id=$1", *operation.NodeWorkloadID)
		if err != nil {
			return err
		}
		if workloadRow == nil {
			continue
		}
		target := ""
		if request, ok := operation.Request.Decode().(*apiwrite.Map); ok && request != nil {
			uuid := apiwrite.String(request.Get("target_node_uuid"))
			if uuid != "" {
				targetNode, err := models.First[models.Node](dbCtx, "", "uuid=$1", uuid)
				if err != nil {
					return err
				}
				if targetNode != nil {
					target = targetNode.Name
				}
			}
		}
		moved = append(moved, movedItem{workloadRow.Name, target})
	}
	replaced, err := getReplaced(ctx, d.Cache(), node)
	if err != nil {
		return err
	}
	for _, entry := range replaced {
		moved = append(moved, movedItem{entry.name, entry.target})
	}
	failures, err := getFailures(ctx, d.Cache(), node)
	if err != nil {
		return err
	}
	failed := map[int64]bool{}
	for _, failure := range failures {
		failed[failure.id] = true
	}
	for _, operation := range moves {
		if !clusternode.Final(operation.Status) || operation.Status == clusternode.Succeeded || operation.NodeWorkloadID == nil {
			continue
		}
		workloadRow, err := models.First[models.NodeWorkload](dbCtx, "", "id=$1", *operation.NodeWorkloadID)
		if err != nil {
			return err
		}
		if workloadRow == nil {
			continue
		}
		reason := "The move failed."
		if operation.Error != nil && strings.TrimSpace(*operation.Error) != "" {
			reason = *operation.Error
		}
		failures = upsertFailure(failures, failureEntry{workloadRow.ID, workloadRow.Name, reason})
		failed[workloadRow.ID] = true
	}
	builds, err := buildsSince(dbCtx, node, since)
	if err != nil {
		return err
	}
	for _, build := range builds {
		if !buildFinal(build.Status) || build.NodeWorkloadRevisionID != nil {
			continue
		}
		workloadRow, err := models.First[models.NodeWorkload](dbCtx, "", "id=$1", build.NodeWorkloadID)
		if err != nil {
			return err
		}
		if workloadRow == nil {
			continue
		}
		failures = upsertFailure(failures, failureEntry{workloadRow.ID, workloadRow.Name, "The build of its image failed."})
		failed[workloadRow.ID] = true
	}
	needs := []needsItem{}
	for _, failure := range failures {
		needs = append(needs, needsItem{failure.name, failure.reason})
	}
	workloads, err := workloadsOn(dbCtx, node)
	if err != nil {
		return err
	}
	for _, workloadRow := range workloads {
		if failed[workloadRow.ID] || workloadRow.PreviewOfID != nil {
			continue
		}
		reason, err := skipReason(dbCtx, workloadRow)
		if err != nil {
			return err
		}
		if reason == "" {
			reason = "The server came back before the move."
		}
		needs = append(needs, needsItem{workloadRow.Name, reason})
	}
	cache := d.Cache()
	if err := cache.Forget(ctx, failureKey(node)); err != nil {
		return err
	}
	if err := cache.Forget(ctx, replacedKey(node)); err != nil {
		return err
	}
	exists, err := models.Exists[models.Team](dbCtx, "id=$1", node.TeamID)
	if err != nil || !exists {
		return err
	}
	return d.ServerEnv().Notify(ctx, node.TeamID, `Node\Failover`, handoff.Args{
		"node": handoff.Model("Node", node.ID), "paused": false, "moved": moved, "needsYou": needs,
	})
}
