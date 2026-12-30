package nodes

import (
	"math"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/remote"
	"app/models"
)

const gib = 1 << 30

// Index lists the servers of the clusters of the team.
func Index(c *apiwrite.Call) (*apiwrite.Response, error) {
	list := []any{}
	if !clusternode.View(c.P) {
		return apiwrite.JSON(200, list)
	}
	nodes, err := models.ListOwned[models.Node](c.Ctx, c.P.TeamID, "id", "true")
	if err != nil {
		return nil, err
	}
	clusters, err := models.ListOwned[models.NodeCluster](c.Ctx, c.P.TeamID, "id", "true")
	if err != nil {
		return nil, err
	}
	for _, node := range nodes {
		list = append(list, nodeFields(node, clusters))
	}
	return apiwrite.JSON(200, list)
}

// Show gives one server of a cluster.
func Show(c *apiwrite.Call) (*apiwrite.Response, error) {
	node, err := models.FirstOwned[models.Node](c.Ctx, c.P.TeamID, "", "uuid=$2", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if node == nil || !clusternode.View(c.P) {
		return nil, apiwrite.NotFound("Node")
	}
	clusters, err := models.ListOwned[models.NodeCluster](c.Ctx, c.P.TeamID, "id", "id=$2", node.NodeClusterID)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, nodeFields(node, clusters))
}

// Clusters lists the clusters of the team with their servers.
func Clusters(c *apiwrite.Call) (*apiwrite.Response, error) {
	list := []any{}
	if !clusternode.View(c.P) {
		return apiwrite.JSON(200, list)
	}
	clusters, err := models.ListOwned[models.NodeCluster](c.Ctx, c.P.TeamID, "id", "true")
	if err != nil {
		return nil, err
	}
	if list, err = clusterList(c, clusters); err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, list)
}

// ShowCluster gives one cluster with its servers.
func ShowCluster(c *apiwrite.Call) (*apiwrite.Response, error) {
	cluster, err := models.FirstOwned[models.NodeCluster](c.Ctx, c.P.TeamID, "", "uuid=$2", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if cluster == nil || !clusternode.View(c.P) {
		return nil, apiwrite.NotFound("Cluster")
	}
	list, err := clusterList(c, []*models.NodeCluster{cluster})
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, list[0])
}

func nodeFields(node *models.Node, clusters []*models.NodeCluster) *apiwrite.Map {
	var cluster, memory, cpu, cache any
	if at := slices.IndexFunc(clusters, func(c *models.NodeCluster) bool { return node.NodeClusterID != nil && c.ID == *node.NodeClusterID }); at >= 0 {
		cluster = clusters[at].UUID
	}
	if bytes := node.BuildMemoryLimitBytes; bytes != nil {
		memory = math.Round(float64(*bytes)/gib*100) / 100
	}
	if millis := node.BuildCPULimitMillis; millis != nil {
		if cpu = float64(*millis) / 1000; *millis%1000 == 0 {
			cpu = *millis / 1000
		}
	}
	if bytes := node.BuildCacheBytes; bytes != nil {
		cache = *bytes / gib
	}
	return apiwrite.M(
		"uuid", node.UUID, "name", node.Name, "description", node.Description, "ip", node.IP, "port", node.Port, "user", node.User,
		"role", node.Role, "cluster_uuid", cluster, "is_reachable", node.IsReachable, "is_usable", node.IsUsable,
		"is_ingress", node.IsIngress, "is_builder", node.IsBuilder, "wireguard_ip", node.WireGuardIP, "network_status", node.NetworkStatus,
		"sentinel_version", node.SentinelVersion, "image_cleanup_frequency", node.ImageCleanupFrequency, "image_cleanup_threshold", node.ImageCleanupThreshold,
		"concurrent_builds", node.ConcurrentBuilds, "memory_limit_gb", memory, "cpu_limit", cpu, "cache_gb", cache,
		"created_at", models.JSONTime(node.CreatedAt), "updated_at", models.JSONTime(node.UpdatedAt),
	)
}

func clusterList(c *apiwrite.Call, clusters []*models.NodeCluster) ([]any, error) {
	var ids, credentials []int64
	for _, cluster := range clusters {
		ids = append(ids, cluster.ID)
		if cluster.ImageRegistryCredentialID != nil {
			credentials = append(credentials, *cluster.ImageRegistryCredentialID)
		}
	}
	nodes, err := models.RelatedMany[models.Node](c.Ctx, "id", "node_cluster_id", ids)
	if err != nil {
		return nil, err
	}
	registries, err := models.Related[models.RegistryCredential](c.Ctx, credentials)
	if err != nil {
		return nil, err
	}
	list := []any{}
	for _, cluster := range clusters {
		var credential any
		if id := cluster.ImageRegistryCredentialID; id != nil && registries[*id] != nil {
			credential = registries[*id].UUID
		}
		list = append(list, clusterFields(cluster, nodes[cluster.ID], credential))
	}
	return list, nil
}

func clusterFields(cluster *models.NodeCluster, nodes []*models.Node, credential any) *apiwrite.Map {
	servers := []any{}
	for _, node := range nodes {
		servers = append(servers, apiwrite.M("uuid", node.UUID, "name", node.Name, "role", node.Role,
			"is_ingress", node.IsIngress, "is_builder", node.IsBuilder, "is_usable", node.IsUsable))
	}
	return apiwrite.M(
		"uuid", cluster.UUID, "name", cluster.Name, "description", cluster.Description, "cidr", cluster.CIDR,
		"network_status", cluster.NetworkStatus, "last_reconciled_at", models.JSONTime(cluster.LastReconciledAt),
		"wireguard_interface", cluster.WireGuardInterface, "wireguard_port", cluster.WireGuardPort,
		"cpu_pressure_threshold", cluster.CPUPressureThreshold, "memory_pressure_threshold", cluster.MemoryPressureThreshold,
		"disk_pressure_threshold", cluster.DiskPressureThreshold, "resource_stale_after_minutes", cluster.ResourceStaleAfterMinutes,
		"image_storage", cluster.ImageStorage, "image_repository", cluster.ImageRepository, "image_registry_credential_uuid", credential,
		"generated_domain_base", domainBase(nodes), "servers", servers,
		"created_at", models.JSONTime(cluster.CreatedAt), "updated_at", models.JSONTime(cluster.UpdatedAt),
	)
}

// domainBase is the host below which the cluster gets generated domains: the wildcard domain of its first ingress server, or the
// sslip.io name of the address of that server. It is null without one.
func domainBase(nodes []*models.Node) any {
	var ingress *models.Node
	for _, node := range nodes {
		if node.IsIngress && (ingress == nil || node.Name < ingress.Name) {
			ingress = node
		}
	}
	if ingress == nil {
		return nil
	}
	if settings, ok := ingress.Settings.Decode().(*apiwrite.Map); ok && settings != nil && !apiwrite.Blank(settings.Get("wildcard_domain")) {
		if address, err := url.Parse(apiwrite.String(settings.Get("wildcard_domain"))); err == nil && address.Hostname() != "" {
			return address.Hostname()
		}
		return nil
	}
	ip := remote.NormalizeIP(ingress.IP)
	address, err := netip.ParseAddr(ip)
	if err != nil {
		return nil
	}
	if address.Is6() {
		// A label cannot start or end with a hyphen.
		if strings.HasPrefix(ip, "::") {
			ip = "0" + ip
		}
		if strings.HasSuffix(ip, "::") {
			ip += "0"
		}
		ip = strings.ReplaceAll(ip, ":", "-")
	}
	return ip + ".sslip.io"
}
