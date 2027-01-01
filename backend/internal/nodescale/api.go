// Package nodescale changes the replicas of a cluster workload (decision 0042): it plans the
// placements, places new replicas and deploys the deployed revision on them, and removes the
// replicas that are no longer needed after they drain. It also gives the servers page and the
// API what they show about the replicas.
//
// No function here checks a session or the access of a user to a workload. The caller loads the
// workload with the team of the user and checks the level of the action.
package nodescale

import (
	"context"
	"fmt"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodenetwork"
	"app/internal/phpvalue"
	"app/internal/workload"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
)

const (
	// MaxReplicas is the most replicas that a workload can have.
	MaxReplicas = 50

	// PollIntervalMS is how often the servers page polls while replicas deploy or drain.
	PollIntervalMS = 3000

	reconcileCapability = "workload.reconcile.v1"
	rollingCapability   = "workload.rolling_deploy.v1"
	instancesCapability = "workload.instances.v1"
	deployCommand       = "workload.deploy.v1"
	lifecycleCommand    = "workload.lifecycle.v1"

	running = "running"
	stopped = "stopped"
	removed = "removed"
)

// Failure is an error for the user with the fields of a form or a request. It is a
// *workload.Invalid, whose fields are the names of the REST API.
func invalid(field, message string) error {
	errs := apiwrite.NewErrors()
	errs.Add(field, message)
	return &workload.Invalid{Errors: errs}
}

// Placement is one replica of a workload: a row of node_workload_nodes.
type Placement struct {
	Node      *models.Node
	Instance  int64
	CreatedAt *time.Time
}

// Label is the name of a replica in messages: the server, with #n for an instance above 1.
func (p Placement) Label() string {
	if p.Instance > 1 && p.Node != nil {
		return fmt.Sprintf("%s #%d", p.Node.Name, p.Instance)
	}
	if p.Node != nil {
		return p.Node.Name
	}
	return fmt.Sprintf("#%d", p.Instance)
}

// Key is the identity of a placement: "<node id>:<instance>".
func (p Placement) Key() string {
	id := int64(0)
	if p.Node != nil {
		id = p.Node.ID
	}
	return fmt.Sprintf("%d:%d", id, p.Instance)
}

// Offline is NotifyNodeReachability::isOffline().
func Offline(node *models.Node) bool {
	return node.UnreachableNotifiedAt != nil && !nodenetwork.Connected(node)
}

// Placements reads the placements of a workload, sorted by Node and instance.
func Placements(ctx context.Context, workloadID int64) ([]Placement, error) {
	type row struct {
		Node      int64      `db:"node_id"`
		Instance  int64      `db:"instance"`
		CreatedAt *time.Time `db:"created_at"`
	}
	rows, err := models.Select[row](ctx, `SELECT node_id, instance, created_at FROM node_workload_nodes WHERE node_workload_id=$1 ORDER BY node_id, instance`, workloadID)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.Node)
	}
	nodes, err := models.Related[models.Node](ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]Placement, 0, len(rows))
	for _, r := range rows {
		if node := nodes[r.Node]; node != nil {
			out = append(out, Placement{Node: node, Instance: r.Instance, CreatedAt: r.CreatedAt})
		}
	}
	return out, nil
}

// Plan tells which placements stay and which go: a placement outside the selection goes, then
// those on offline servers, then the highest instance on the server with the most instances, then
// the newest, until the number fits. So the instances of a server stay 1..k.
func Plan(current []Placement, replicas int64, selection []int64) (keep, remove []Placement) {
	keep, remove = []Placement{}, []Placement{}
	for _, p := range current {
		if len(selection) == 0 || containsInt64(selection, p.Node.ID) {
			keep = append(keep, p)
		} else {
			remove = append(remove, p)
		}
	}
	limit := max(int64(1), replicas)
	for int64(len(keep)) > limit {
		perNode := map[int64]int{}
		for _, p := range keep {
			perNode[p.Node.ID]++
		}
		victim := 0
		for i := 1; i < len(keep); i++ {
			if placementLess(keep[victim], keep[i], perNode) {
				victim = i
			}
		}
		remove = append(remove, keep[victim])
		keep = append(keep[:victim], keep[victim+1:]...)
	}
	return keep, remove
}

// placementLess tells whether a is closer to removal than b. Offline servers go first, then the
// server with more instances of this workload, then the higher instance, then the newer placement.
func placementLess(a, b Placement, perNode map[int64]int) bool {
	aOff, bOff := Offline(a.Node), Offline(b.Node)
	if aOff != bOff {
		return aOff
	}
	if perNode[a.Node.ID] != perNode[b.Node.ID] {
		return perNode[a.Node.ID] > perNode[b.Node.ID]
	}
	if a.Instance != b.Instance {
		return a.Instance > b.Instance
	}
	at, bt := time.Time{}, time.Time{}
	if a.CreatedAt != nil {
		at = *a.CreatedAt
	}
	if b.CreatedAt != nil {
		bt = *b.CreatedAt
	}
	if !at.Equal(bt) {
		return at.After(bt)
	}
	return a.Node.ID > b.Node.ID
}

// KeptPlacements are the placements of the replicas after the pending removals, for a stack deploy.
func KeptPlacements(u *apiwrite.Unit, workload *models.NodeWorkload) ([]Placement, error) {
	placements, err := Placements(u.Ctx, workload.ID)
	if err != nil {
		return nil, err
	}
	selection, err := selectedNodeIDs(u.Ctx, workload.ID)
	if err != nil {
		return nil, err
	}
	keep, _ := Plan(placements, max(1, workload.Replicas), selection)
	return keep, nil
}

// DetachPlacement removes one placement, and only that one: the other instances of the workload on
// the Node stay.
func DetachPlacement(ctx context.Context, s *apiwrite.Service, workloadID, nodeID, instance int64) (int64, error) {
	var affected int64
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		result, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM node_workload_nodes WHERE node_workload_id=$1 AND node_id=$2 AND instance=$3`,
			workloadID, nodeID, instance)
		if err != nil {
			return err
		}
		affected, err = result.RowsAffected()
		return err
	})
	return affected, err
}

// BlockedReason is NodeWorkload::replicasBlockedReason(). It is empty when the workload can have
// more than one replica.
func BlockedReason(u *apiwrite.Unit, work *models.NodeWorkload) (string, error) {
	switch {
	case workload.IsDatabase(work):
		return "A database keeps 1 replica, because its data is on one server.", nil
	case work.PreviewOfID != nil:
		return "A preview keeps 1 replica.", nil
	}
	mounts, err := workload.MountedVolumes(u, work)
	if err != nil {
		return "", err
	}
	if len(mounts) > 0 {
		return "An application or service with a volume keeps 1 replica, because each volume is on one server.", nil
	}
	ports, err := models.Exists[models.NodePublishedPort](u.Ctx, "node_workload_id=$1", work.ID)
	if err != nil {
		return "", err
	}
	if ports {
		return "An application or service with a published port keeps 1 replica.", nil
	}
	return "", nil
}

// HasVolumesWithData tells whether a volume that this workload owns or mounts has data on a Node.
func HasVolumesWithData(u *apiwrite.Unit, work *models.NodeWorkload) (bool, error) {
	own, err := models.Exists[models.NodeVolume](u.Ctx, "node_workload_id=$1 AND node_id IS NOT NULL", work.ID)
	if err != nil || own {
		return own, err
	}
	mounted, err := models.Select[int](u.Ctx, `SELECT 1 FROM node_volume_mounts m JOIN node_volumes v ON v.id=m.node_volume_id
 WHERE m.node_workload_id=$1 AND v.node_id IS NOT NULL LIMIT 1`, work.ID)
	if err != nil {
		return false, err
	}
	return len(mounted) > 0, nil
}

// DeployingReplicas counts the replicas with an unfinished deploy, for example a new replica after
// a scale up.
func DeployingReplicas(u *apiwrite.Unit, workloadID int64) (int, error) {
	operations, err := models.List[models.NodeOperation](u.Ctx, "id",
		"node_workload_id=$1 AND command_type IN ('workload.deploy.v1','workload.move.v1') AND status IN ('queued','dispatched','running','verifying')", workloadID)
	if err != nil {
		return 0, err
	}
	seen := map[string]bool{}
	for _, operation := range operations {
		instance := int64(1)
		if request, ok := operation.Request.Decode().(*apiwrite.Map); ok && request != nil {
			instance = max(1, apiwrite.Int(request.Get("instance")))
		}
		seen[fmt.Sprintf("%d:%d", operation.NodeID, instance)] = true
	}
	return len(seen), nil
}

// ReceivesClusterTraffic is NodeWorkload::receivesClusterTraffic().
func ReceivesClusterTraffic(u *apiwrite.Unit, workload *models.NodeWorkload) (bool, error) {
	if len(nodenetwork.Routes(workload)) > 0 || workload.NodeStackID != nil {
		return true, nil
	}
	ports, err := models.Exists[models.NodePublishedPort](u.Ctx, "node_workload_id=$1", workload.ID)
	if err != nil || ports {
		return ports, err
	}
	blocks := func(w *models.NodeWorkload) bool { return !w.IsOutboundEnabled }
	if blocks(workload) {
		return true, nil
	}
	if workload.PreviewOfID != nil {
		parent, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", *workload.PreviewOfID)
		if err != nil {
			return false, err
		}
		if parent != nil && blocks(parent) {
			return true, nil
		}
	}
	return false, nil
}

// ServersWithoutStickySessions is ClusterScaling::serversWithoutStickySessions(): the servers of
// the clusters of this workload without `ingress.sticky_sessions.v1`.
func ServersWithoutStickySessions(u *apiwrite.Unit, workload *models.NodeWorkload) ([]string, error) {
	clusters, err := models.Pluck[models.Node, int64](u.Ctx, "node_cluster_id", "node_cluster_id",
		`node_cluster_id IS NOT NULL AND id IN (SELECT node_id FROM node_workload_nodes WHERE node_workload_id=$1)`, workload.ID)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	names := []string{}
	for _, cluster := range clusters {
		nodes, err := models.List[models.Node](u.Ctx, "name", "node_cluster_id=$1", cluster)
		if err != nil {
			return nil, err
		}
		for _, node := range nodes {
			if supported, _ := clusternode.Supports(node, protocol.CapabilityIngressStickySessions); !supported && !seen[node.Name] {
				seen[node.Name] = true
				names = append(names, node.Name)
			}
		}
	}
	return names, nil
}

// Cluster is the cluster of the Nodes that run the workload, else of its stack. It is nil when the
// workload is in no cluster.
func Cluster(u *apiwrite.Unit, workload *models.NodeWorkload) (*models.NodeCluster, error) {
	type row struct {
		Cluster int64 `db:"node_cluster_id"`
	}
	found, err := models.Select[row](u.Ctx, `SELECT n.node_cluster_id FROM node_workload_nodes p JOIN nodes n ON n.id=p.node_id
 WHERE p.node_workload_id=$1 AND n.node_cluster_id IS NOT NULL ORDER BY p.node_id, p.instance LIMIT 1`, workload.ID)
	if err != nil {
		return nil, err
	}
	var id int64
	if len(found) > 0 {
		id = found[0].Cluster
	} else if workload.NodeStackID != nil {
		stack, err := models.First[models.NodeStack](u.Ctx, "", "id=$1", *workload.NodeStackID)
		if err != nil {
			return nil, err
		}
		if stack != nil {
			id = stack.NodeClusterID
		}
	}
	if id == 0 {
		return nil, nil
	}
	return models.First[models.NodeCluster](u.Ctx, "", "id=$1", id)
}

// Architectures is ReadImageArchitectures::forRevision() for the revision: nil means that every
// Node fits. A page calls it in its transaction, so a registry has only a few seconds to answer.
func Architectures(ctx context.Context, s *apiwrite.Service, work *models.NodeWorkload, revision *models.NodeWorkloadRevision) ([]string, error) {
	if revision == nil || phpvalue.OrEmpty(revision.Image) == "" {
		return nil, nil
	}
	image := *revision.Image
	if work.SourceType != "image" {
		digest := ""
		if at := strings.LastIndexByte(image, '@'); at >= 0 {
			digest = image[at+1:]
		}
		builds, err := models.List[models.NodeBuild](ctx, "id DESC", "architecture IS NOT NULL AND (image=$1 OR ($2<>'' AND image_digest=$2))", image, digest)
		if err != nil || len(builds) == 0 || phpvalue.OrEmpty(builds[0].Architecture) == "" {
			return nil, err
		}
		return []string{strings.ToLower(*builds[0].Architecture)}, nil
	}
	cacheKey := "nodescale:image-architectures:" + image
	cache, cacheErr := s.Cache()
	if cacheErr == nil {
		if value, found, err := cache.Get(ctx, cacheKey); err == nil && found {
			if value == "" || value == "-" {
				return nil, nil
			}
			return strings.Split(value, ","), nil
		}
	}
	ask, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	found, err := workload.Architectures(ask, s, []string{image})
	if err != nil {
		if cacheErr == nil {
			_ = cache.Put(ctx, cacheKey, "-", 5*time.Minute)
		}
		return nil, nil // A registry that does not answer fits every Node, like PHP.
	}
	archs := found[image]
	if cacheErr == nil {
		value := "-"
		if len(archs) > 0 {
			value = strings.Join(archs, ",")
		}
		_ = cache.Put(ctx, cacheKey, value, 10*time.Minute)
	}
	return archs, nil
}

// SelectedNodeIDs are the Node IDs that the user selected for the replicas. None: any allowed server.
func SelectedNodeIDs(ctx context.Context, workloadID int64) ([]int64, error) {
	return selectedNodeIDs(ctx, workloadID)
}

func selectedNodeIDs(ctx context.Context, workloadID int64) ([]int64, error) {
	ids, err := models.Select[int64](ctx, `SELECT node_id FROM node_workload_selected_nodes WHERE node_workload_id=$1 ORDER BY node_id`, workloadID)
	if err != nil {
		return nil, err
	}
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		out = append(out, *id)
	}
	return out, nil
}

func containsInt64(list []int64, value int64) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}
