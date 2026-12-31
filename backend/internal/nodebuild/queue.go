package nodebuild

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodenetwork"
	"app/internal/phptime"
	"app/internal/workload"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
)

const (
	// builderWait is how long a build waits for a builder that is not connected.
	builderWait = 30 * time.Minute
	// silence is how long a running build can have no sign of its job, which writes one each 30 seconds.
	silence = 20 * time.Minute
	// startWait is how long the job of a build that has a builder can wait for a worker.
	startWait = 2 * time.Hour
)

// errBusy means that each builder that fits is full.
var errBusy = errors.New("every builder server is busy")

// errAway means that the builders are not connected. The text is for the user.
type errAway struct{ text string }

func (e errAway) Error() string { return e.text }

const notAllowed = "You cannot place resources on a builder server of this cluster. Ask an admin for access to a builder server, or to deploy this application."

// mayBuild refuses a user who cannot place resources on any builder of the cluster, because a build runs the code of the user there.
func mayBuild(ctx context.Context, actor clusternode.Actor, cluster int64) error {
	nodes, err := models.List[models.Node](ctx, "id", "node_cluster_id=$1", cluster)
	if err != nil {
		return err
	}
	builders := slices.DeleteFunc(nodes, func(node *models.Node) bool { return !canBuild(node) })
	if len(builders) == 0 {
		return refuse(noBuilder)
	}
	allowed, err := placeable(ctx, actor, builders)
	if err == nil && len(allowed) == 0 {
		err = &workload.Refusal{Message: notAllowed, Denied: true}
	}
	return err
}

const noBuilder = "No server in this cluster has the builder role. Turn on builds for a server on the Servers tab of the cluster."

func canBuild(node *models.Node) bool {
	return node.IsBuilder && (node.Role == "worker" || node.Role == "controller-worker")
}

func placeable(ctx context.Context, actor clusternode.Actor, nodes []*models.Node) (allowed []*models.Node, err error) {
	for _, node := range nodes {
		ok, err := clusternode.PlaceResource(ctx, actor, node.ID)
		if err != nil {
			return nil, err
		}
		if ok {
			allowed = append(allowed, node)
		}
	}
	return allowed, nil
}

func supports(node *models.Node, capability string) bool {
	supported, _ := clusternode.Supports(node, capability)
	return supported
}

// slots is how many builds the Node runs at the same time.
func slots(node *models.Node) int {
	if supports(node, protocol.CapabilityImageBuildConcurrent) {
		return max(1, int(node.ConcurrentBuilds))
	}
	return 1
}

// selectBuilder picks the least busy builder that fits. It returns errBusy or an errAway when the build must wait, and a refusal when
// waiting does not help.
func selectBuilder(u *apiwrite.Unit, cluster *models.NodeCluster, build *models.NodeBuild) (*models.Node, error) {
	w, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", build.NodeWorkloadID)
	if err != nil {
		return nil, err
	}
	if w == nil {
		return nil, refuse("The application of this build no longer exists.")
	}
	needed, err := capabilities(u.Ctx, w, build)
	if err != nil {
		return nil, err
	}
	nodes, err := models.List[models.Node](u.Ctx, "id", "node_cluster_id=$1", cluster.ID)
	if err != nil {
		return nil, err
	}
	runsOn, err := models.List[models.Node](u.Ctx, "id", "id IN (SELECT node_id FROM node_workload_nodes WHERE node_workload_id=$1)", w.ID)
	if err != nil {
		return nil, err
	}

	keep := func(list []*models.Node, test func(*models.Node) bool) []*models.Node {
		return slices.DeleteFunc(slices.Clone(list), func(node *models.Node) bool { return !test(node) })
	}
	builders := keep(nodes, canBuild)
	if len(builders) == 0 {
		return nil, refuse(noBuilder)
	}
	connected := keep(builders, nodenetwork.Connected)
	if len(connected) == 0 {
		return nil, errAway{"The builder servers are not connected to Coolify: " + names(builders) + "."}
	}
	able := keep(connected, func(node *models.Node) bool {
		return !slices.ContainsFunc(needed, func(capability string) bool { return !supports(node, capability) })
	})
	if len(able) == 0 {
		return nil, refuse("The Sentinel on the builder servers is too old for this build: %s. Upgrade Sentinel there. The build needs %s.", names(connected), strings.Join(needed, ", "))
	}
	// BuildKit builds for the CPU of its own server (decision 0020).
	var architecture string
	for _, node := range runsOn {
		architecture = cmp.Or(architecture, workload.Architecture(node))
	}
	fitting := keep(able, func(node *models.Node) bool {
		own := workload.Architecture(node)
		return architecture == "" || own == "" || own == architecture
	})
	if len(fitting) == 0 {
		return nil, refuse("No builder server in this cluster has the %s CPU architecture of the server that runs this application. Turn on the builder role on a server with this architecture. Coolify does not build for another architecture.", architecture)
	}
	if build.RequestedByUserID != nil {
		actor, err := member(u, *build.RequestedByUserID, w.TeamID)
		if err != nil {
			return nil, err
		}
		if actor == nil {
			return nil, refuse("The user who started this build is not a member of the team anymore.")
		}
		if fitting, err = placeable(u.Ctx, actor, fitting); err != nil {
			return nil, err
		}
		if len(fitting) == 0 {
			return nil, refuse(notAllowed)
		}
	}

	var best *models.Node
	var load float64
	for _, node := range fitting {
		running, err := models.Count[models.NodeBuild](u.Ctx, "node_id=$1 AND started_at IS NOT NULL AND "+active, node.ID)
		if err != nil {
			return nil, err
		}
		if running >= slots(node) || underPressure(cluster, node, u.Now()) {
			continue
		}
		own := slices.ContainsFunc(runsOn, func(other *models.Node) bool { return other.ID == node.ID })
		next := float64(running) / float64(slots(node))
		if !own {
			next += 0.001 // The server of the application needs no copy of the image.
		}
		if best == nil || next < load {
			best, load = node, next
		}
	}
	if best == nil {
		return nil, errBusy
	}
	return best, nil
}

func names(nodes []*models.Node) string {
	list := make([]string, len(nodes))
	for i, node := range nodes {
		list[i] = node.Name
	}
	return strings.Join(list, ", ")
}

// underPressure tells whether the memory or the disk of the Node is above the limits of the cluster. Old data does not count.
func underPressure(cluster *models.NodeCluster, node *models.Node, now time.Time) bool {
	metadata := clusternode.Metadata(node)
	at, ok := phptime.Parse(cmp.Or(apiwrite.String(metadata.Get("received_at")), apiwrite.String(metadata.Get("collected_at"))))
	if !ok || now.Sub(at) > time.Duration(cluster.ResourceStaleAfterMinutes)*time.Minute {
		return false
	}
	above := func(used, total float64, limit int64) bool { return total > 0 && used/total*100 >= float64(limit) }
	memory, disk := apiwrite.Float(metadata.Get("memory_bytes")), apiwrite.Float(metadata.Get("disk_total_bytes"))
	if used := metadata.Get("memory_used_bytes"); !apiwrite.Blank(used) && above(apiwrite.Float(used), memory, cluster.MemoryPressureThreshold) {
		return true
	}
	free := metadata.Get("disk_available_bytes")
	return !apiwrite.Blank(free) && above(disk-min(apiwrite.Float(free), disk), disk, cluster.DiskPressureThreshold)
}

// startWaiting gives the free builders of a cluster to its waiting builds, the oldest first. A build that no free builder fits does not
// block the builds after it.
func startWaiting(ctx context.Context, s *apiwrite.Service, id int64) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		cluster, err := models.Lock[models.NodeCluster](u.Ctx, id)
		if err != nil || cluster == nil {
			return err
		}
		queue, err := models.List[models.NodeBuild](u.Ctx, "id", waiting, cluster.ID)
		if err != nil {
			return err
		}
		for _, build := range queue {
			node, err := selectBuilder(u, cluster, build)
			away, isAway := errors.AsType[errAway](err)
			refusal, isRefusal := errors.AsType[*workload.Refusal](err)
			switch {
			case errors.Is(err, errBusy):
			case isAway && u.Now().Sub(*build.BuilderQueuedAt) < builderWait:
			case isAway:
				_, err := end(u, build.ID, Failed, away.text)
				if err != nil {
					return err
				}
			case isRefusal:
				if _, err := end(u, build.ID, Failed, refusal.Message); err != nil {
					return err
				}
			case err != nil:
				return err
			default:
				if err := models.Update(u.Ctx, build, apiwrite.M("node_id", node.ID, "started_at", u.Now(), "builder_queued_at", nil)); err != nil {
					return err
				}
				u.Dispatch(job(build))
			}
		}
		return nil
	})
}

// ProcessQueue is ProcessNodeBuildQueueJob. It runs each minute, and when a build ends. It ends the builds whose job stopped, then starts
// the waiting ones.
func ProcessQueue(ctx context.Context, s *apiwrite.Service) error {
	var clusters []*int64
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		lost, err := models.List[models.NodeBuild](u.Ctx, "id", "status='running' AND updated_at<$1", u.Now().Add(-silence))
		if err != nil {
			return err
		}
		for _, build := range lost {
			if _, err := end(u, build.ID, Failed, "The build job stopped before the build ended. Start the build again."); err != nil {
				return err
			}
		}
		late, err := models.List[models.NodeBuild](u.Ctx, "id", "status='queued' AND node_id IS NOT NULL AND started_at<$1", u.Now().Add(-startWait))
		if err != nil {
			return err
		}
		for _, build := range late {
			if err := release(u, build.ID); err != nil {
				return err
			}
		}
		clusters, err = models.Pluck[models.NodeCluster, *int64](u.Ctx, "id", "id", "id IN (SELECT node_cluster_id FROM node_builds WHERE status='queued' AND node_id IS NULL AND builder_queued_at IS NOT NULL)")
		return err
	})
	if err != nil {
		return err
	}
	var failed []error
	for _, cluster := range clusters {
		failed = append(failed, startWaiting(ctx, s, *cluster))
	}
	return errors.Join(failed...)
}

// release puts a build back in the queue, at its old place.
func release(u *apiwrite.Unit, id int64) error {
	build, err := models.Lock[models.NodeBuild](u.Ctx, id)
	if err != nil || build == nil || !Active(build) {
		return err
	}
	return models.Update(u.Ctx, build, apiwrite.M("status", Queued, "node_id", nil, "started_at", nil, "builder_queued_at", u.Now()))
}
