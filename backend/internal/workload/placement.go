package workload

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodelink"
	"app/internal/nodenetwork"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/models"
	"go.laravel.com/crypt"
)

var architectureAliases = map[string]string{
	"x86_64": "amd64", "x86-64": "amd64", "aarch64": "arm64", "arm64/v8": "arm64", "armv7l": "arm/v7", "armv7": "arm/v7",
	"armhf": "arm/v7", "arm": "arm/v7", "armv6l": "arm/v6", "i386": "386", "i686": "386",
}

// normalArchitecture gives the words of "uname" and of a registry the same form. It is empty when the architecture is unknown.
func normalArchitecture(name, variant string) string {
	name, variant = strings.ToLower(strings.TrimSpace(name)), strings.ToLower(strings.TrimSpace(variant))
	if name == "unknown" {
		return ""
	}
	if name == "arm" && variant != "" {
		name += "/" + variant
	}
	if alias := architectureAliases[name]; alias != "" {
		return alias
	}
	return name
}

// Architecture is the CPU architecture of the Node, for example "amd64". It is empty before the first inspection.
func Architecture(node *models.Node) string {
	return normalArchitecture(apiwrite.String(clusternode.Metadata(node).Get("arch")), "")
}

// mismatch tells why the image cannot run on the Node, or is empty.
func mismatch(node *models.Node, image imageInfo) string {
	own := Architecture(node)
	if own == "" || len(image.architectures) == 0 || slices.Contains(image.architectures, own) {
		return ""
	}
	return "Server " + node.Name + " has the " + own + " CPU architecture, but the image is only for " + strings.Join(image.architectures, ", ") + "."
}

func runsWorkloads(node *models.Node) bool {
	return node.Role == "worker" || node.Role == "controller-worker"
}

// selectNode returns the Node that the user selected, or the one with the most free memory that accepts a deployment.
func selectNode(ctx context.Context, key *crypt.Encrypter, cluster *models.NodeCluster, input Input, image imageInfo, now time.Time) (*models.Node, error) {
	nodes, err := models.List[models.Node](ctx, "id", "node_cluster_id=$1 AND is_usable", cluster.ID)
	if err != nil {
		return nil, err
	}
	nodes = slices.DeleteFunc(nodes, func(node *models.Node) bool { return !runsWorkloads(node) || !nodenetwork.Deployable(cluster, node) })
	if input.NodeID != nil {
		at := slices.IndexFunc(nodes, func(node *models.Node) bool { return node.ID == *input.NodeID })
		if at < 0 {
			return nil, refuse("The selected server is not available in this cluster.")
		}
		if allowed, err := input.mayPlace(ctx, *input.NodeID); err != nil || !allowed {
			return nil, cmp.Or(err, error(&Refusal{Message: "You may not place resources on this server. You need write access on a resource that runs on the server.", Denied: true}))
		}
		if wrong := mismatch(nodes[at], image); wrong != "" {
			return nil, refuse("%s Select a server with one of these architectures.", wrong)
		}
		return nodes[at], accepts(ctx, key, cluster, nodes[at], nil, now)
	}

	if nodes, err = byFreeMemory(ctx, key, nodes); err != nil {
		return nil, err
	}
	matching := slices.DeleteFunc(slices.Clone(nodes), func(node *models.Node) bool { return mismatch(node, image) != "" })
	if len(nodes) > 0 && len(matching) == 0 {
		return nil, refuse("The cluster has no workload server with a CPU architecture of the image (%s). Coolify does not emulate another architecture.",
			strings.Join(image.architectures, ", "))
	}
	denied := false
	for _, node := range matching {
		allowed, err := input.mayPlace(ctx, node.ID)
		if err != nil {
			return nil, err
		}
		if !allowed {
			denied = true
			continue
		}
		err = accepts(ctx, key, cluster, node, nil, now)
		if err == nil {
			return node, nil
		}
		if _, ok := refused(err); !ok {
			return nil, err
		}
	}
	if denied {
		return nil, &Refusal{Message: "The cluster has no workload server where you may place resources that can accept a deployment. You need write access on a resource that runs on the server.", Denied: true}
	}
	return nil, refuse("The cluster has no workload server that can accept a deployment.")
}

// byFreeMemory sorts the Nodes by the memory that is free after the stopped workloads of each one start. A Node without data is last.
func byFreeMemory(ctx context.Context, key *crypt.Encrypter, nodes []*models.Node) ([]*models.Node, error) {
	const defaultClaim = 256 << 20
	type score struct {
		node  *models.Node
		known bool
		free  float64
		count int
	}
	scores := make([]score, len(nodes))
	for i, node := range nodes {
		metadata := clusternode.Metadata(node)
		free, known := number(metadata, "memory_available_bytes")
		if !known {
			total, hasTotal := number(metadata, "memory_bytes")
			used, hasUsed := number(metadata, "memory_used_bytes")
			free, known = total-used, hasTotal && hasUsed
		}
		placed, err := models.List[models.NodeWorkload](ctx, "id", "id IN (SELECT node_workload_id FROM node_workload_nodes WHERE node_id=$1)", node.ID)
		if err != nil {
			return nil, err
		}
		for _, workload := range placed {
			if workload.DesiredState != stopped {
				continue // Its memory is part of what the Node reports as used.
			}
			resources, err := latestResources(ctx, key, workload.ID)
			if err != nil {
				return nil, err
			}
			free -= cmp.Or(apiwrite.Float(resources.Get("memory_limit_bytes")), apiwrite.Float(resources.Get("memory_reservation_bytes")), defaultClaim)
		}
		scores[i] = score{node, known, free, len(placed)}
	}
	slices.SortStableFunc(scores, func(a, b score) int {
		if a.known != b.known {
			if a.known {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(b.free, a.free), cmp.Compare(a.count, b.count), cmp.Compare(a.node.ID, b.node.ID))
	})
	sorted := make([]*models.Node, len(scores))
	for i, s := range scores {
		sorted[i] = s.node
	}
	return sorted, nil
}

func latestResources(ctx context.Context, key *crypt.Encrypter, workload int64) (*apiwrite.Map, error) {
	revision, err := latestRevision(ctx, workload)
	if err != nil || revision == nil {
		return apiwrite.M(), err
	}
	configuration, err := openMap(key, &revision.Configuration)
	if err != nil {
		return nil, err
	}
	return child(configuration, "resources"), nil
}

// refreshStale reads the usage of a connected Node again when it is too old for accepts. Call it without an open transaction.
func refreshStale(ctx context.Context, s *apiwrite.Service, link nodelink.Link, cluster *models.NodeCluster, node *models.Node) {
	if nodenetwork.Connected(node) && !fresh(cluster, node, time.Now()) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		// accepts refuses the Node when this did not work.
		_ = clusternode.RefreshInformation(ctx, s, link, node)
	}
}

func fresh(cluster *models.NodeCluster, node *models.Node, now time.Time) bool {
	metadata := clusternode.Metadata(node)
	at, ok := phptime.Parse(cmp.Or(apiwrite.String(metadata.Get("received_at")), apiwrite.String(metadata.Get("collected_at"))))
	return ok && now.Sub(at) <= time.Duration(cluster.ResourceStaleAfterMinutes)*time.Minute
}

func number(metadata *apiwrite.Map, key string) (float64, bool) {
	value := metadata.Get(key)
	if apiwrite.Blank(value) {
		return 0, false
	}
	n := apiwrite.Float(value)
	return n, n >= 0
}

// accepts refuses a Node that is offline, has no current data or has no capacity left. With the resources of a workload it also
// checks its reservations.
func accepts(ctx context.Context, key *crypt.Encrypter, cluster *models.NodeCluster, node *models.Node, deploying *models.NodeWorkload, now time.Time) error {
	switch {
	case !runsWorkloads(node):
		return refuse("Server %s is a controller and does not run workloads.", node.Name)
	case !node.IsUsable:
		return refuse("Server %s is not usable.", node.Name)
	case !node.IsReachable:
		return refuse("Server %s is not reachable.", node.Name)
	case cluster == nil:
		return refuse("Server %s does not belong to a cluster.", node.Name)
	case !fresh(cluster, node, now):
		return refuse("Server %s resource data is older than %d minutes.", node.Name, cluster.ResourceStaleAfterMinutes)
	}
	metadata := clusternode.Metadata(node)
	cpu, hasCPU := number(metadata, "cpu_usage_percent")
	memory, _ := number(metadata, "memory_bytes")
	memoryUsed, hasMemory := number(metadata, "memory_used_bytes")
	disk, _ := number(metadata, "disk_total_bytes")
	diskFree, hasDisk := number(metadata, "disk_available_bytes")
	if !hasCPU || !hasMemory || !hasDisk || memory == 0 || disk == 0 {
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
	if deploying == nil {
		return nil
	}

	var cpuReserved, memoryReserved float64
	all, err := placements(ctx, "node_id=$1 AND (node_workload_id=$2 OR node_workload_id IN (SELECT id FROM node_workloads WHERE desired_state='running'))", node.ID, deploying.ID)
	if err != nil {
		return err
	}
	for _, p := range all {
		resources, err := latestResources(ctx, key, p.Workload)
		if err != nil {
			return err
		}
		cpuReserved += apiwrite.Float(resources.Get("cpu_reservation"))
		memoryReserved += apiwrite.Float(resources.Get("memory_reservation_bytes"))
	}
	if cpuReserved > 0 {
		cpus, _ := number(metadata, "cpus")
		if cpus == 0 {
			return refuse("Server %s CPU capacity is unavailable for this reservation.", node.Name)
		}
		if cpuReserved > cpus*float64(cluster.CPUPressureThreshold)/100 {
			return refuse("Server %s does not have enough CPU reservation capacity.", node.Name)
		}
	}
	if memoryReserved > memory*float64(cluster.MemoryPressureThreshold)/100 {
		return refuse("Server %s does not have enough memory reservation capacity.", node.Name)
	}
	return nil
}
