package nodescale

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/nodenetwork"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/workload"
	"app/models"
	"github.com/google/uuid"
)

type addedPlacement struct {
	Node     *models.Node
	Instance int64
}

// Scale changes the replicas of a workload (decision 0042) and the servers selected for them.
// selected is nil to keep the current selection; an empty list allows any server of the cluster.
// partial places as many replicas as the cluster can take, for a Compose deploy.replicas.
// The caller loads the workload with the team of the user and checks update and deploy.
// Call it without an open transaction.
func Scale(ctx context.Context, s *apiwrite.Service, workloadID, replicas int64, requester *int64, actor clusternode.Actor, selected []string, replaceSelection, partial bool) (*models.NodeWorkload, error) {
	if replicas < 1 || replicas > MaxReplicas {
		return nil, invalid("replicas", fmt.Sprintf("The number of replicas must be 1 to %d.", MaxReplicas))
	}
	pre, err := readForScale(ctx, s, workloadID, replicas, true)
	if err != nil {
		return nil, err
	}
	readCtx := s.Context(ctx)
	latestArchs, err := Architectures(readCtx, s, pre.workload, pre.latest)
	if err != nil {
		return nil, err
	}
	placeArchs := latestArchs
	if pre.revision != nil && pre.latest != nil && pre.revision.ID == pre.latest.ID {
		placeArchs = latestArchs
	} else {
		if placeArchs, err = Architectures(readCtx, s, pre.workload, pre.revision); err != nil {
			return nil, err
		}
	}
	if pre.cluster != nil {
		workload.RefreshNodes(ctx, s, pre.cluster, pre.members)
	}

	var added []addedPlacement
	var remove []Placement
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		if pre.clusterID != nil {
			if _, err := models.Lock[models.NodeCluster](u.Ctx, *pre.clusterID); err != nil {
				return err
			}
		}
		work, err := models.Lock[models.NodeWorkload](u.Ctx, workloadID)
		if err != nil {
			return err
		}
		if work == nil || work.DesiredState == removed {
			return refuse("The resource no longer exists.")
		}
		if replicas > 1 {
			if reason, err := BlockedReason(u, work); err != nil {
				return err
			} else if reason != "" {
				return invalid("replicas", reason)
			}
		}
		cluster, err := Cluster(u, work)
		if err != nil {
			return err
		}
		var lockedCluster *models.NodeCluster
		if cluster != nil {
			if lockedCluster, err = models.Lock[models.NodeCluster](u.Ctx, cluster.ID); err != nil {
				return err
			}
		}
		selectionIDs, err := selectedNodeIDs(u.Ctx, work.ID)
		if err != nil {
			return err
		}
		if replaceSelection {
			if selectionIDs, err = validateSelection(u, work, lockedCluster, selected, actor, latestArchs); err != nil {
				return err
			}
		}
		current, err := Placements(u.Ctx, work.ID)
		if err != nil {
			return err
		}
		keep, toRemove := Plan(current, replicas, selectionIDs)
		toAdd := replicas - int64(len(keep))
		if toAdd < 1 {
			toAdd = 0
		}
		added, err = newPlacements(u, work, lockedCluster, current, keep, toAdd, selectionIDs, actor, partial, nil, pre.revision, placeArchs)
		if err != nil {
			return err
		}
		if replicas > 1 || len(added) > 0 {
			nodes := make([]*models.Node, 0, len(keep)+len(added))
			for _, p := range keep {
				nodes = append(nodes, p.Node)
			}
			for _, p := range added {
				nodes = append(nodes, p.Node)
			}
			if err := ensureCapabilities(nodes); err != nil {
				return err
			}
		}
		if err := models.Update(u.Ctx, work, apiwrite.M("replicas", replicas)); err != nil {
			return err
		}
		if replaceSelection {
			if err := setSelection(u, work.ID, selectionIDs); err != nil {
				return err
			}
		}
		remove = toRemove
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, place := range added {
		if err := attachAndDeployOne(ctx, s, workloadID, pre.clusterID, place.Node, place.Instance, requester, placeArchs); err != nil {
			return nil, err
		}
	}
	if len(remove) > 0 {
		if err := dispatchRemovals(ctx, s, workloadID, remove, requester); err != nil {
			return nil, err
		}
	}
	var result *models.NodeWorkload
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		result, err = models.First[models.NodeWorkload](u.Ctx, "", "id=$1", workloadID)
		return err
	})
	return result, err
}

// AddReplicas places up to count more replicas by the spread rule, without the Nodes in
// exceptNodeIDs, and deploys the deployed revision on each. The number of replicas and the
// selection do not change: an automatic failover replaces the replicas of an offline server with
// it. It returns the new placements; fewer than count when no other server can take one.
// The caller can pass a nil actor for a system action (no access grants).
func AddReplicas(ctx context.Context, s *apiwrite.Service, workloadID, count int64, requester *int64, actor clusternode.Actor, exceptNodeIDs []int64) ([]Placement, error) {
	if count < 1 {
		return []Placement{}, nil
	}
	pre, err := readForScale(ctx, s, workloadID, 0, false)
	if err != nil {
		return nil, err
	}
	placeArchs, err := Architectures(s.Context(ctx), s, pre.workload, pre.revision)
	if err != nil {
		return nil, err
	}
	if pre.cluster != nil {
		workload.RefreshNodes(ctx, s, pre.cluster, pre.members)
	}
	var added []addedPlacement
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		if pre.clusterID != nil {
			if _, err := models.Lock[models.NodeCluster](u.Ctx, *pre.clusterID); err != nil {
				return err
			}
		}
		work, err := models.Lock[models.NodeWorkload](u.Ctx, workloadID)
		if err != nil {
			return err
		}
		if work == nil || work.DesiredState == removed {
			return refuse("The resource no longer exists.")
		}
		cluster, err := Cluster(u, work)
		if err != nil {
			return err
		}
		var lockedCluster *models.NodeCluster
		if cluster != nil {
			if lockedCluster, err = models.Lock[models.NodeCluster](u.Ctx, cluster.ID); err != nil {
				return err
			}
		}
		selectionIDs, err := selectedNodeIDs(u.Ctx, work.ID)
		if err != nil {
			return err
		}
		current, err := Placements(u.Ctx, work.ID)
		if err != nil {
			return err
		}
		added, err = newPlacements(u, work, lockedCluster, current, current, count, selectionIDs, actor, true, exceptNodeIDs, pre.revision, placeArchs)
		if err != nil {
			return err
		}
		if len(added) > 0 {
			nodes := make([]*models.Node, 0, len(added))
			for _, p := range added {
				nodes = append(nodes, p.Node)
			}
			if err := ensureCapabilities(nodes); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	result := make([]Placement, 0, len(added))
	for _, place := range added {
		if err := attachAndDeployOne(ctx, s, workloadID, pre.clusterID, place.Node, place.Instance, requester, placeArchs); err != nil {
			return result, err
		}
		result = append(result, Placement{Node: place.Node, Instance: place.Instance})
	}
	return result, nil
}

type scaleState struct {
	workload  *models.NodeWorkload
	cluster   *models.NodeCluster
	clusterID *int64
	members   []*models.Node
	revision  *models.NodeWorkloadRevision // Deployed revision, else the latest.
	latest    *models.NodeWorkloadRevision
}

func readForScale(ctx context.Context, s *apiwrite.Service, workloadID, replicas int64, checkBlocked bool) (state *scaleState, err error) {
	state = &scaleState{}
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		work, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", workloadID)
		if err != nil {
			return err
		}
		if work == nil || work.DesiredState == removed {
			return refuse("The resource no longer exists.")
		}
		if checkBlocked && replicas > 1 {
			if reason, err := BlockedReason(u, work); err != nil {
				return err
			} else if reason != "" {
				return invalid("replicas", reason)
			}
		}
		state.workload = work
		if state.latest, err = latestRevision(u.Ctx, workloadID); err != nil {
			return err
		}
		if deployed, err := deployedRevision(u.Ctx, workloadID); err != nil {
			return err
		} else if deployed != nil {
			state.revision = deployed
		}
		if state.revision == nil {
			state.revision = state.latest
		}
		cluster, err := Cluster(u, work)
		if err != nil {
			return err
		}
		if cluster != nil {
			if state.cluster, err = models.Lock[models.NodeCluster](u.Ctx, cluster.ID); err != nil {
				return err
			}
			// The lock is only for the read; the scale transaction locks it again.
			state.clusterID = &state.cluster.ID
			if state.members, err = models.List[models.Node](u.Ctx, "id", "node_cluster_id=$1", cluster.ID); err != nil {
				return err
			}
		}
		return nil
	})
	return state, err
}

func latestRevision(ctx context.Context, workloadID int64) (*models.NodeWorkloadRevision, error) {
	return models.First[models.NodeWorkloadRevision](ctx, "id DESC", "node_workload_id=$1", workloadID)
}

func deployedRevision(ctx context.Context, workloadID int64) (*models.NodeWorkloadRevision, error) {
	ids, err := models.Select[int64](ctx, `SELECT node_workload_revision_id FROM node_operations
 WHERE node_workload_id=$1 AND command_type='workload.deploy.v1' AND status='succeeded' AND node_workload_revision_id IS NOT NULL
 ORDER BY id DESC LIMIT 1`, workloadID)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	return models.First[models.NodeWorkloadRevision](ctx, "", "id=$1", *ids[0])
}

func validateSelection(u *apiwrite.Unit, work *models.NodeWorkload, cluster *models.NodeCluster, uuids []string, actor clusternode.Actor, archs []string) ([]int64, error) {
	unique := []string{}
	seen := map[string]bool{}
	for _, uuid := range uuids {
		if !seen[uuid] {
			seen[uuid] = true
			unique = append(unique, uuid)
		}
	}
	if len(unique) == 0 {
		return []int64{}, nil
	}
	if cluster == nil {
		return nil, invalid("selected_server_uuids", "This application is not in a cluster.")
	}
	nodes, err := models.List[models.Node](u.Ctx, "id", "team_id=$1 AND node_cluster_id=$2", work.TeamID, cluster.ID)
	if err != nil {
		return nil, err
	}
	byUUID := map[string]*models.Node{}
	for _, node := range nodes {
		byUUID[node.UUID] = node
	}
	unknown := []string{}
	for _, uuid := range unique {
		if byUUID[uuid] == nil {
			unknown = append(unknown, uuid)
		}
	}
	if len(unknown) > 0 {
		return nil, invalid("selected_server_uuids", fmt.Sprintf("These servers are not in the cluster %s: %s.", cluster.Name, strings.Join(unknown, ", ")))
	}
	selected, err := selectedNodeIDs(u.Ctx, work.ID)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(unique))
	for _, uuid := range unique {
		node := byUUID[uuid]
		if node.Role != "worker" && node.Role != "controller-worker" {
			return nil, invalid("selected_server_uuids", fmt.Sprintf("Server %s does not run workloads.", node.Name))
		}
		if mismatch := architectureMismatch(node, archs); mismatch != "" {
			return nil, invalid("selected_server_uuids", mismatch+" Coolify does not emulate another CPU architecture.")
		}
		if !containsInt64(selected, node.ID) {
			if actor == nil {
				return nil, invalid("selected_server_uuids", fmt.Sprintf("You may not place resources on server %s.", node.Name))
			}
			allowed, err := clusternode.PlaceResource(u.Ctx, actor, node.ID)
			if err != nil {
				return nil, err
			}
			if !allowed {
				return nil, invalid("selected_server_uuids", fmt.Sprintf("You may not place resources on server %s.", node.Name))
			}
		}
		ids = append(ids, node.ID)
	}
	return ids, nil
}

func setSelection(u *apiwrite.Unit, workloadID int64, ids []int64) error {
	if _, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM node_workload_selected_nodes WHERE node_workload_id=$1`, workloadID); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := u.Tx.ExecContext(u.Ctx, `INSERT INTO node_workload_selected_nodes (node_workload_id, node_id, created_at, updated_at) VALUES ($1,$2,$3,$3)`, workloadID, id, u.Now()); err != nil {
			return err
		}
	}
	return nil
}

func ensureCapabilities(nodes []*models.Node) error {
	seen := map[int64]bool{}
	for _, node := range nodes {
		if node == nil || seen[node.ID] {
			continue
		}
		seen[node.ID] = true
		for _, capability := range []string{reconcileCapability, rollingCapability} {
			if supported, _ := clusternode.Supports(node, capability); !supported {
				return invalid("replicas", fmt.Sprintf("Server %s needs a newer Sentinel for replicas.", node.Name))
			}
		}
	}
	return nil
}

func newPlacements(u *apiwrite.Unit, work *models.NodeWorkload, cluster *models.NodeCluster, current, keep []Placement, count int64, selection []int64, actor clusternode.Actor, partial bool, exceptNodeIDs []int64, revision *models.NodeWorkloadRevision, archs []string) ([]addedPlacement, error) {
	added := []addedPlacement{}
	if count < 1 {
		return added, nil
	}
	if cluster == nil {
		return nil, invalid("replicas", "This application is not in a cluster.")
	}
	members, err := models.List[models.Node](u.Ctx, "id", "node_cluster_id=$1", cluster.ID)
	if err != nil {
		return nil, err
	}
	members = slices.DeleteFunc(members, func(node *models.Node) bool { return node.TeamID != work.TeamID })
	unselected := []int64{}
	if len(selection) > 0 {
		for _, node := range members {
			if !containsInt64(selection, node.ID) {
				unselected = append(unselected, node.ID)
			}
		}
	}
	perNode := map[int64]int64{}
	for _, p := range keep {
		perNode[p.Node.ID]++
	}
	usedInstances := map[int64]map[int64]bool{}
	for _, p := range current {
		if usedInstances[p.Node.ID] == nil {
			usedInstances[p.Node.ID] = map[int64]bool{}
		}
		usedInstances[p.Node.ID][p.Instance] = true
	}
	knownNodes := map[int64]*models.Node{}
	for _, p := range current {
		knownNodes[p.Node.ID] = p.Node
	}
	for index := int64(0); index < count; index++ {
		cannotStack := []*models.Node{}
		for _, node := range knownNodes {
			if perNode[node.ID] > 0 {
				if supported, _ := clusternode.Supports(node, instancesCapability); !supported {
					cannotStack = append(cannotStack, node)
				}
			}
		}
		except := append([]int64{}, unselected...)
		except = append(except, exceptNodeIDs...)
		for _, node := range cannotStack {
			except = append(except, node.ID)
		}
		node, err := selectPlacementNode(u, cluster, members, archs, actor, except, perNode, revision)
		if err != nil {
			if partial {
				break
			}
			servers := "server of the cluster"
			if len(selection) > 0 {
				servers = "selected server"
			}
			sentinel := ""
			if len(cannotStack) > 0 {
				names := make([]string, len(cannotStack))
				for i, node := range cannotStack {
					names[i] = node.Name
				}
				slices.Sort(names)
				if len(names) == 1 {
					sentinel = " " + names[0] + " runs a replica already and needs a newer Sentinel for more than one replica on a server."
				} else {
					sentinel = " " + strings.Join(names, ", ") + " run a replica already and need a newer Sentinel for more than one replica on a server."
				}
			}
			return nil, invalid("replicas", fmt.Sprintf("No %s can run another replica. %s%s", servers, err.Error(), sentinel))
		}
		instance := int64(1)
		for usedInstances[node.ID] != nil && usedInstances[node.ID][instance] {
			instance++
		}
		if usedInstances[node.ID] == nil {
			usedInstances[node.ID] = map[int64]bool{}
		}
		usedInstances[node.ID][instance] = true
		perNode[node.ID]++
		knownNodes[node.ID] = node
		added = append(added, addedPlacement{Node: node, Instance: instance})
	}
	return added, nil
}

func architectureMismatch(node *models.Node, archs []string) string {
	own := workload.Architecture(node)
	if own == "" || len(archs) == 0 || slices.Contains(archs, own) {
		return ""
	}
	return fmt.Sprintf("Server %s has the %s CPU architecture, but the image is only for %s.", node.Name, own, strings.Join(archs, ", "))
}

type memoryScore struct {
	node     *models.Node
	known    bool
	free     float64
	workload int64
}

func rankNodes(u *apiwrite.Unit, available []*models.Node, placementCounts map[int64]int64) ([]*models.Node, error) {
	scores := make([]memoryScore, 0, len(available))
	for _, node := range available {
		known, free, err := nodeFreeMemory(u, node)
		if err != nil {
			return nil, err
		}
		// Count placements, not workloads: a workload can have more than one replica on the Node.
		rows, err := models.Select[int](u.Ctx, "SELECT count(*) FROM node_workload_nodes WHERE node_id=$1", node.ID)
		if err != nil {
			return nil, err
		}
		var count int64
		if len(rows) > 0 {
			count = int64(*rows[0])
		}
		scores = append(scores, memoryScore{node: node, known: known, free: free, workload: count})
	}
	sort.SliceStable(scores, func(i, j int) bool {
		a, b := scores[i], scores[j]
		if a.known != b.known {
			return a.known
		}
		if a.free != b.free {
			return a.free > b.free
		}
		if a.workload != b.workload {
			return a.workload < b.workload
		}
		return a.node.ID < b.node.ID
	})
	if len(placementCounts) > 0 {
		sort.SliceStable(scores, func(i, j int) bool {
			return placementCounts[scores[i].node.ID] < placementCounts[scores[j].node.ID]
		})
	}
	out := make([]*models.Node, len(scores))
	for i, s := range scores {
		out[i] = s.node
	}
	return out, nil
}

func nodeFreeMemory(u *apiwrite.Unit, node *models.Node) (bool, float64, error) {
	metadata := clusternode.Metadata(node)
	available, known := number(metadata, "memory_available_bytes")
	if !known {
		total, hasTotal := number(metadata, "memory_bytes")
		used, hasUsed := number(metadata, "memory_used_bytes")
		if hasTotal && hasUsed && total > 0 && used >= 0 {
			available, known = max(0, total-used), true
		}
	}
	claimed := 0.0
	type row struct {
		Workload int64   `db:"node_workload_id"`
		Desired  string  `db:"desired_state"`
		Config   *string `db:"configuration"`
	}
	rows, err := models.Select[row](u.Ctx, `SELECT p.node_workload_id, w.desired_state, r.configuration
 FROM node_workload_nodes p JOIN node_workloads w ON w.id=p.node_workload_id
 LEFT JOIN node_workload_revisions r ON r.id=(SELECT max(id) FROM node_workload_revisions WHERE node_workload_id=w.id)
 WHERE p.node_id=$1`, node.ID)
	if err != nil {
		return false, 0, err
	}
	for _, row := range rows {
		if row.Desired != stopped || row.Config == nil {
			continue
		}
		secret := models.Secret(*row.Config)
		raw, err := secret.Open(u.Crypt)
		if err != nil || raw == "" {
			continue
		}
		decoded, err := apiwrite.Decode([]byte(raw))
		if err != nil {
			continue
		}
		configuration, _ := decoded.(*apiwrite.Map)
		if configuration == nil {
			continue
		}
		resources, _ := configuration.Get("resources").(*apiwrite.Map)
		if resources != nil {
			for _, key := range []string{"memory_limit_bytes", "memory_reservation_bytes"} {
				if value := apiwrite.Int(resources.Get(key)); value > 0 {
					claimed += float64(value)
					break
				}
			}
		}
	}
	if !known {
		return false, 0, nil
	}
	return true, available - claimed, nil
}

func selectPlacementNode(u *apiwrite.Unit, cluster *models.NodeCluster, members []*models.Node, archs []string, actor clusternode.Actor, except []int64, placementCounts map[int64]int64, revision *models.NodeWorkloadRevision) (*models.Node, error) {
	available := []*models.Node{}
	for _, node := range members {
		if containsInt64(except, node.ID) || !node.IsUsable || (node.Role != "worker" && node.Role != "controller-worker") {
			continue
		}
		if !nodenetwork.Deployable(cluster, node) {
			continue
		}
		available = append(available, node)
	}
	ranked, err := rankNodes(u, available, placementCounts)
	if err != nil {
		return nil, err
	}
	matching := []*models.Node{}
	for _, node := range ranked {
		if architectureMismatch(node, archs) == "" {
			matching = append(matching, node)
		}
	}
	denied := false
	for _, node := range matching {
		if actor != nil {
			allowed, err := clusternode.PlaceResource(u.Ctx, actor, node.ID)
			if err != nil {
				return nil, err
			}
			if !allowed {
				denied = true
				continue
			}
		}
		if err := ensureNodeAccepts(u, cluster, node, revision, placementCounts[node.ID]+1); err == nil {
			return node, nil
		}
	}
	if len(available) > 0 && len(matching) == 0 && len(archs) > 0 {
		return nil, refuse("The cluster has no workload server with a CPU architecture of the image (%s). Coolify does not emulate another architecture.", strings.Join(archs, ", "))
	}
	if denied && actor != nil && !actor.Allows(clusternode.Write, "", "", "") {
		return nil, &workload.Refusal{Message: "The cluster has no workload server where you may place resources that can accept a deployment. You need write access on a resource that runs on the server.", Denied: true}
	}
	return nil, refuse("The cluster has no workload server that can accept a deployment.")
}

func refuse(format string, args ...any) error {
	return &workload.Refusal{Message: fmt.Sprintf(format, args...)}
}

func number(metadata *apiwrite.Map, key string) (float64, bool) {
	value := metadata.Get(key)
	if apiwrite.Blank(value) {
		return 0, false
	}
	n := apiwrite.Float(value)
	return n, n >= 0
}

func positiveNumber(metadata *apiwrite.Map, key string) (float64, bool) {
	n, ok := number(metadata, key)
	return n, ok && n > 0
}

func fresh(cluster *models.NodeCluster, node *models.Node, now time.Time) bool {
	metadata := clusternode.Metadata(node)
	at, ok := phptime.Parse(cmp.Or(apiwrite.String(metadata.Get("received_at")), apiwrite.String(metadata.Get("collected_at"))))
	return ok && now.Sub(at) <= time.Duration(cluster.ResourceStaleAfterMinutes)*time.Minute
}

func revisionResources(u *apiwrite.Unit, revision *models.NodeWorkloadRevision) (cpu float64, memory int64, err error) {
	if revision == nil {
		return 0, 0, nil
	}
	configuration, err := workload.ReadRevisionConfiguration(u, revision)
	if err != nil {
		return 0, 0, err
	}
	resources, _ := configuration.Get("resources").(*apiwrite.Map)
	if resources == nil {
		return 0, 0, nil
	}
	return apiwrite.Float(resources.Get("cpu_reservation")), apiwrite.Int(resources.Get("memory_reservation_bytes")), nil
}

// ensureNodeAccepts is EnsureNodeAcceptsDeployment. plannedOwn is the number of replicas of this
// workload on the Node after the change, including the new one.
func ensureNodeAccepts(u *apiwrite.Unit, cluster *models.NodeCluster, node *models.Node, revision *models.NodeWorkloadRevision, plannedOwn int64) error {
	switch {
	case node.Role != "worker" && node.Role != "controller-worker":
		return refuse("Server %s is a controller and does not run workloads.", node.Name)
	case !node.IsUsable:
		return refuse("Server %s is not usable.", node.Name)
	case !node.IsReachable:
		return refuse("Server %s is not reachable.", node.Name)
	case cluster == nil:
		return refuse("Server %s does not belong to a cluster.", node.Name)
	case !fresh(cluster, node, u.Now()):
		return refuse("Server %s resource data is older than %d minutes.", node.Name, cluster.ResourceStaleAfterMinutes)
	}
	metadata := clusternode.Metadata(node)
	cpu, hasCPU := number(metadata, "cpu_usage_percent")
	memory, hasMemory := positiveNumber(metadata, "memory_bytes")
	memoryUsed, hasMemoryUsed := number(metadata, "memory_used_bytes")
	disk, hasDisk := positiveNumber(metadata, "disk_total_bytes")
	diskFree, hasDiskFree := number(metadata, "disk_available_bytes")
	if !hasCPU || !hasMemory || !hasMemoryUsed || !hasDisk || !hasDiskFree {
		return refuse("Server %s resource data is incomplete.", node.Name)
	}
	for _, usage := range []struct {
		name    string
		percent float64
		limit   int64
	}{
		{"CPU", cpu, cluster.CPUPressureThreshold},
		{"memory", memoryUsed / memory * 100, cluster.MemoryPressureThreshold},
		{"disk", (disk - min(diskFree, disk)) / disk * 100, cluster.DiskPressureThreshold},
	} {
		if usage.percent >= float64(usage.limit) {
			return refuse("Server %s has %s pressure: %s%% usage reached the %d%% deployment limit.", node.Name, usage.name, phpvalue.NumberFormat(usage.percent, 1), usage.limit)
		}
	}
	if revision == nil {
		return nil
	}
	cpuRequested, memoryRequested, err := revisionResources(u, revision)
	if err != nil {
		return err
	}
	cpuReserved := float64(max(0, plannedOwn)) * cpuRequested
	memoryReserved := max(0, plannedOwn) * memoryRequested
	type row struct {
		Workload int64 `db:"node_workload_id"`
	}
	rows, err := models.Select[row](u.Ctx, `SELECT p.node_workload_id FROM node_workload_nodes p
 JOIN node_workloads w ON w.id=p.node_workload_id
 WHERE p.node_id=$1 AND (w.id=$2 OR w.desired_state='running')`, node.ID, revision.NodeWorkloadID)
	if err != nil {
		return err
	}
	latestCache := map[int64]*models.NodeWorkloadRevision{}
	for _, row := range rows {
		if row.Workload == revision.NodeWorkloadID {
			continue
		}
		other, seen := latestCache[row.Workload]
		if !seen {
			other, err = latestRevision(u.Ctx, row.Workload)
			if err != nil {
				return err
			}
			latestCache[row.Workload] = other
		}
		if other == nil {
			continue
		}
		otherCPU, otherMemory, err := revisionResources(u, other)
		if err != nil {
			return err
		}
		cpuReserved += otherCPU
		memoryReserved += otherMemory
	}
	if cpuReserved > 0 {
		cpus, ok := positiveNumber(metadata, "cpus")
		if !ok {
			return refuse("Server %s CPU capacity is unavailable for this reservation.", node.Name)
		}
		if cpuReserved > cpus*float64(cluster.CPUPressureThreshold)/100 {
			return refuse("Server %s does not have enough CPU reservation capacity.", node.Name)
		}
	}
	if float64(memoryReserved) > memory*float64(cluster.MemoryPressureThreshold)/100 {
		return refuse("Server %s does not have enough memory reservation capacity.", node.Name)
	}
	return nil
}

func attachAndDeployOne(ctx context.Context, s *apiwrite.Service, workloadID int64, clusterID *int64, node *models.Node, instance int64, requester *int64, archs []string) error {
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		if clusterID != nil {
			if _, err := models.Lock[models.NodeCluster](u.Ctx, *clusterID); err != nil {
				return err
			}
		}
		lockedNode, err := models.Lock[models.Node](u.Ctx, node.ID)
		if err != nil {
			return err
		}
		work, err := models.Lock[models.NodeWorkload](u.Ctx, workloadID)
		if err != nil {
			return err
		}
		if lockedNode == nil || work == nil || work.TeamID != lockedNode.TeamID {
			return refuse("The resource is not placed on this server.")
		}
		if _, err := u.Tx.ExecContext(u.Ctx, `INSERT INTO node_workload_nodes (node_workload_id, node_id, instance, created_at, updated_at) VALUES ($1,$2,$3,$4,$4)`,
			work.ID, lockedNode.ID, instance, u.Now()); err != nil {
			return err
		}
		if work.DesiredState != running {
			return nil
		}
		revision, err := deployedRevision(u.Ctx, workloadID)
		if err != nil || revision == nil {
			return err
		}
		if supported, known := clusternode.Supports(lockedNode, deployCommand); known && !supported {
			return hideMessage("This server does not support workload.deploy.v1. Upgrade Sentinel and try again.")
		}
		if mismatch := architectureMismatch(lockedNode, archs); mismatch != "" {
			return hideMessage(mismatch + " Coolify does not emulate another CPU architecture.")
		}
		active, err := activeOperationFor(u.Ctx, lockedNode.ID, workloadID, instance)
		if err != nil {
			return err
		}
		if active != nil {
			if active.CommandType == deployCommand && active.NodeWorkloadRevisionID != nil && *active.NodeWorkloadRevisionID == revision.ID {
				return nil
			}
			pending := apiwrite.M("revision_id", revision.ID, "pull_policy", "missing", "requested_by", plain(requester), "instance", instance, "notification_group", nil)
			return models.Update(u.Ctx, active, apiwrite.M("pending_deployment", pending))
		}
		cluster, err := Cluster(u, work)
		if err != nil {
			return err
		}
		var count int64
		if err := u.Tx.QueryRowContext(u.Ctx, `SELECT count(*) FROM node_workload_nodes WHERE node_workload_id=$1 AND node_id=$2`, workloadID, lockedNode.ID).Scan(&count); err != nil {
			return err
		}
		if err := ensureNodeAccepts(u, cluster, lockedNode, revision, count); err != nil {
			return err
		}
		values := apiwrite.M("revision_uuid", revision.UUID, "configuration_hash", revision.ConfigurationHash, "pull_policy", "missing", "instance", instance)
		operation, created, err := clusternode.CreateOperation(u.Ctx, clusternode.Operation{
			Node: lockedNode.ID, Workload: &work.ID, Revision: &revision.ID, Requester: requester, Command: deployCommand,
			Key: fmt.Sprintf("deploy:%s:%s:%s", lockedNode.UUID, revision.UUID, uuid.New().String()), Request: values,
		})
		if err != nil {
			return err
		}
		if created {
			u.Dispatch(handoff.Job{Class: `App\Jobs\DeployNodeWorkloadJob`, Args: handoff.Args{"operationId": operation.ID}})
		}
		return nil
	})
	if err != nil {
		label := node.Name
		if instance > 1 {
			label += fmt.Sprintf(" #%d", instance)
		}
		if message, ok := hiddenMessage(err); ok {
			return invalid("replicas", fmt.Sprintf("The replica on server %s did not start: %s", label, message))
		}
		if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
			return invalid("replicas", fmt.Sprintf("The replica on server %s did not start: %s", label, refusal.Message))
		}
		return err
	}
	return nil
}

type hiddenMessageError struct{ message string }

func (e *hiddenMessageError) Error() string { return e.message }

func hideMessage(message string) error { return &hiddenMessageError{message: message} }

func hiddenMessage(err error) (string, bool) {
	if e, ok := err.(*hiddenMessageError); ok {
		return e.message, true
	}
	return "", false
}

func activeOperationFor(ctx context.Context, nodeID, workloadID, instance int64) (*models.NodeOperation, error) {
	operations, err := models.List[models.NodeOperation](ctx, "id DESC",
		"node_id=$1 AND node_workload_id=$2 AND command_type IN ($3,$4) AND status IN ('queued','dispatched','running','verifying','uncertain')",
		nodeID, workloadID, deployCommand, lifecycleCommand)
	if err != nil {
		return nil, err
	}
	for _, operation := range operations {
		value := int64(1)
		if request, ok := operation.Request.Decode().(*apiwrite.Map); ok && request != nil {
			value = max(1, apiwrite.Int(request.Get("instance")))
		}
		if value == instance {
			return models.Lock[models.NodeOperation](ctx, operation.ID)
		}
	}
	return nil, nil
}

func plain[T any](value *T) any {
	if value == nil {
		return nil
	}
	return *value
}

func dispatchRemovals(ctx context.Context, s *apiwrite.Service, workloadID int64, remove []Placement, requester *int64) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		for _, place := range remove {
			if place.Node == nil {
				continue
			}
			u.Dispatch(handoff.Job{Class: `App\Jobs\RemoveNodeWorkloadReplicaJob`, Args: handoff.Args{
				"workloadId": workloadID, "nodeId": place.Node.ID, "requestedById": plain(requester), "instance": place.Instance,
			}})
		}
		return nil
	})
}
