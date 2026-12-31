package clusters

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusteradmin"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodeadmin"
	"app/internal/nodesetup"
	"app/internal/phptime"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

func formValues(ctx context.Context, cluster *models.NodeCluster) (inertia.Props, error) {
	credential := ""
	if cluster.ImageRegistryCredentialID != nil {
		found, err := models.FirstOwned[models.RegistryCredential](ctx, cluster.TeamID, "", "id=$2", *cluster.ImageRegistryCredentialID)
		if err != nil {
			return nil, err
		}
		if found != nil {
			credential = found.UUID
		}
	}
	description := ""
	if cluster.Description != nil {
		description = *cluster.Description
	}
	storage := "local"
	if cluster.ImageStorage != nil {
		storage = *cluster.ImageStorage
	}
	repository := ""
	if cluster.ImageRepository != nil {
		repository = *cluster.ImageRepository
	}
	return inertia.P(
		"name", cluster.Name, "description", description, "cidr", cluster.CIDR,
		"wireguardInterface", cluster.WireGuardInterface, "wireguardPort", cluster.WireGuardPort,
		"cpuPressureThreshold", cluster.CPUPressureThreshold, "memoryPressureThreshold", cluster.MemoryPressureThreshold,
		"diskPressureThreshold", cluster.DiskPressureThreshold, "resourceStaleAfterMinutes", cluster.ResourceStaleAfterMinutes,
		"failoverDelaySeconds", cluster.FailoverDelaySeconds, "isFailoverPaused", cluster.IsFailoverPaused,
		"imageStorage", storage, "imageRepository", repository, "imageRegistryCredentialUuid", credential,
	), nil
}

func generalData(ctx context.Context, cluster *models.NodeCluster, now time.Time) (inertia.Props, error) {
	total, err := models.CountOwned[models.Node](ctx, cluster.TeamID, "node_cluster_id=$2", cluster.ID)
	if err != nil {
		return nil, err
	}
	ready, err := models.CountOwned[models.Node](ctx, cluster.TeamID, "node_cluster_id=$2 AND is_usable", cluster.ID)
	if err != nil {
		return nil, err
	}
	synced := "Never"
	if cluster.LastReconciledAt != nil {
		synced = phptime.Ago(*cluster.LastReconciledAt, now)
	}
	return inertia.P("overview", []inertia.Props{
		inertia.P("label", "Servers ready", "value", fmt.Sprintf("%d / %d", ready, total)),
		inertia.P("label", "Private network", "value", cluster.CIDR),
		inertia.P("label", "Last synced", "value", synced),
	}), nil
}

// resourcesData is ClusterPageData::resources().
func resourcesData(c *webauth.Context, cluster *models.NodeCluster, search string, now time.Time) (inertia.Props, error) {
	ctx := context.Context(c)
	workloads, err := clusteradmin.MeshWorkloads(ctx, cluster)
	if err != nil {
		return nil, err
	}
	servers, err := serverNames(ctx, cluster.ID)
	if err != nil {
		return nil, err
	}
	var statuses map[int64]string
	if err := c.Write(func(u *apiwrite.Unit) (err error) {
		statuses, err = workload.Statuses(u, workloads...)
		return err
	}); err != nil {
		return nil, err
	}
	lower := strings.ToLower(strings.TrimSpace(search))
	list := []inertia.Props{}
	for _, item := range workloads {
		var projectName, environmentName, image any
		href := any(nil)
		if item.EnvironmentID != nil {
			environment, err := models.Find[models.Environment](ctx, *item.EnvironmentID)
			if err != nil {
				return nil, err
			}
			if environment != nil {
				environmentName = environment.Name
				project, err := models.Find[models.Project](ctx, environment.ProjectID)
				if err != nil {
					return nil, err
				}
				if project != nil && project.TeamID == cluster.TeamID {
					projectName = project.Name
					href = c.Path("project.cluster-application.show", "project_uuid", project.UUID, "environment_uuid", environment.UUID, "workload_uuid", item.UUID)
				}
			}
		}
		latest, err := models.First[models.NodeWorkloadRevision](ctx, "id DESC", "node_workload_id=$1", item.ID)
		if err != nil {
			return nil, err
		}
		if latest != nil && latest.Image != nil {
			image = *latest.Image
		}
		state, _, _ := strings.Cut(statuses[item.ID], ":")
		domains := []string{}
		if routes, ok := item.DomainRoutes.Decode().([]any); ok && len(routes) > 0 {
			if values, ok := item.Domains.Decode().([]any); ok {
				for _, value := range values {
					domains = append(domains, apiwrite.String(value))
				}
			}
		}
		if lower != "" {
			texts := slices.Concat([]string{item.Name, apiwrite.String(projectName), apiwrite.String(environmentName), apiwrite.String(image)}, servers[item.ID], domains)
			found := slices.ContainsFunc(texts, func(text string) bool { return strings.Contains(strings.ToLower(text), lower) })
			if !found {
				continue
			}
		}
		list = append(list, inertia.P(
			"uuid", item.UUID, "name", item.Name, "href", href,
			"project", projectName, "environment", environmentName, "image", image,
			"servers", append([]string{}, servers[item.ID]...), "domains", domains,
			"status", apiwrite.Title(state), "statusType", stateBadge(state),
		))
	}
	return inertia.P("resources", list, "resourcesTotal", len(workloads)), nil
}

// serverNames are the names of the servers of each application, by its ID.
func serverNames(ctx context.Context, cluster int64) (map[int64][]string, error) {
	rows, err := models.Select[struct {
		Workload int64  `db:"node_workload_id"`
		Name     string `db:"name"`
	}](ctx, `SELECT DISTINCT p.node_workload_id, n.name FROM node_workload_nodes p JOIN nodes n ON n.id=p.node_id
 WHERE n.node_cluster_id=$1 ORDER BY n.name`, cluster)
	out := map[int64][]string{}
	for _, row := range rows {
		out[row.Workload] = append(out[row.Workload], row.Name)
	}
	return out, err
}

func stateBadge(state string) string {
	switch state {
	case workload.Running:
		return "success"
	case workload.Restarting, workload.Stopped, workload.Outdated, workload.Missing, workload.Stale, workload.Exited:
		return "warning"
	case workload.ServerOffline:
		return "error"
	}
	return "neutral"
}

// serversData is ClusterPageData::servers() and ClusterPageController::servers().
func serversData(c *webauth.Context, cluster *models.NodeCluster, canUpdate, canCreateNode bool, now time.Time) (inertia.Props, error) {
	ctx := context.Context(c)
	members, err := clusteradmin.Nodes(ctx, cluster)
	if err != nil {
		return nil, err
	}
	runsBuilds, err := clusteradmin.RunsBuilds(ctx, cluster)
	if err != nil {
		return nil, err
	}
	rows := []inertia.Props{}
	for _, node := range members {
		metadata := clusternode.Metadata(node)
		servesTLS := node.IsIngress && metadata.Get("ingress_tls_enabled") == true
		isIssuer := cluster.IngressTLSIssuerNodeID != nil && *cluster.IngressTLSIssuerNodeID == node.ID
		var buildError any
		if value := metadata.Get("build_error"); value != nil {
			buildError = value
		}
		rows = append(rows, inertia.P(
			"uuid", node.UUID, "name", node.Name, "description", node.Description,
			"href", c.Path("node.show", "node_uuid", node.UUID),
			"architecture", clusteradmin.Architecture(node), "isUsable", node.IsUsable,
			"networkState", clusteradmin.NodeNetworkState(cluster, node), "networkError", node.NetworkError,
			"isIngress", node.IsIngress, "ingressState", clusteradmin.NodeIngressState(cluster, node),
			"servesTls", servesTLS, "isTlsIssuer", isIssuer,
			"isBuilder", node.IsBuilder, "buildState", clusteradmin.NodeBuildState(node, runsBuilds), "buildError", buildError,
		))
	}
	available := []inertia.Props{}
	if canUpdate {
		free, err := models.ListOwned[models.Node](ctx, cluster.TeamID, "name", "node_cluster_id IS NULL")
		if err != nil {
			return nil, err
		}
		for _, node := range free {
			available = append(available, inertia.P("value", node.UUID, "label", node.Name))
		}
	}
	routed := 0
	if canUpdate {
		list, err := nodesetup.RoutedWorkloads(ctx, cluster.ID)
		if err != nil {
			return nil, err
		}
		routed = len(list)
	}
	ingressCount := 0
	for _, node := range members {
		if node.IsIngress {
			ingressCount++
		}
	}
	release, err := nodeadmin.LatestRelease(ctx)
	if err != nil {
		return nil, err
	}
	toUpgrade, err := nodeadmin.ClusterNodesToUpgrade(ctx, cluster, release)
	if err != nil {
		return nil, err
	}
	running, err := nodeadmin.ClusterUpgradeIsActive(ctx, cluster.ID)
	if err != nil {
		return nil, err
	}
	logRows := []inertia.Props{}
	operations, err := clusteradmin.UpgradeOperationRows(ctx, cluster.ID, now)
	if err != nil {
		return nil, err
	}
	for _, entry := range operations {
		var version any
		if entry.Version != "" {
			version = entry.Version
		}
		logRows = append(logRows, inertia.P(
			"id", entry.Operation.UUID, "server", entry.Server, "error", entry.Error, "previousVersion", entry.Previous,
			"version", version, "status", entry.Status, "statusType", entry.StatusType,
			"startedAt", entry.StartedAt, "startedAgo", entry.StartedAgo, "requestedBy", entry.RequestedBy,
		))
	}
	var releaseVersion any
	if release != nil {
		releaseVersion = release.Version
	}
	upgrade := inertia.P(
		"isRunning", running, "canStart", canUpdate && len(toUpgrade) > 0 && !running,
		"version", releaseVersion, "nodesCount", len(toUpgrade),
		"reconnectTimeout", phptime.InWords(int64(nodeadmin.ReconnectTimeoutSeconds()), 1), "log", logRows,
	)
	return inertia.P(
		"canCreateNode", canCreateNode,
		"createNodeUrl", c.Path("node.onboarding"),
		"hasNoOnlineIngressNode", clusteradmin.HasNoOnlineIngressNode(members),
		"hasPendingNodes", clusteradmin.HasPendingNodes(cluster, members, runsBuilds),
		"routedWorkloadsCount", routed, "ingressNodesCount", ingressCount,
		"nodes", rows, "availableNodes", available, "sentinelUpgrade", upgrade,
	), nil
}

func loadFirewallRules(ctx context.Context, clusterID int64) ([]*models.NodeFirewallRule, error) {
	return models.List[models.NodeFirewallRule](ctx, "id", "node_cluster_id=$1", clusterID)
}

func firewallCanvasRulesData(ctx context.Context, cluster *models.NodeCluster, rules []*models.NodeFirewallRule, members []*models.Node, workloads []*models.NodeWorkload) ([]inertia.Props, error) {
	out := []inertia.Props{}
	nodeIDs, workloadIDs := []int64{}, []int64{}
	for _, rule := range rules {
		if rule.SourceNodeID != nil {
			nodeIDs = append(nodeIDs, *rule.SourceNodeID)
		}
		if rule.SourceWorkloadID != nil {
			workloadIDs = append(workloadIDs, *rule.SourceWorkloadID)
		}
		workloadIDs = append(workloadIDs, rule.DestinationWorkloadID)
	}
	nodesByID, err := models.Related[models.Node](ctx, nodeIDs)
	if err != nil {
		return nil, err
	}
	workloadsByID, err := models.Related[models.NodeWorkload](ctx, workloadIDs)
	if err != nil {
		return nil, err
	}
	for _, rule := range rules {
		sourceType := "workload"
		var sourceUUID any
		if rule.SourceNodeID != nil {
			sourceType = "node"
			if node := nodesByID[*rule.SourceNodeID]; node != nil {
				sourceUUID = node.UUID
			}
		} else if rule.SourceWorkloadID != nil {
			if item := workloadsByID[*rule.SourceWorkloadID]; item != nil {
				sourceUUID = item.UUID
			}
		}
		var destination any
		if item := workloadsByID[rule.DestinationWorkloadID]; item != nil {
			destination = item.UUID
		}
		out = append(out, inertia.P("uuid", rule.UUID, "sourceType", sourceType, "sourceUuid", sourceUUID,
			"destinationUuid", destination, "protocol", rule.Protocol, "port", rule.Port, "managed", false))
	}
	ingressNodes := []string{}
	for _, node := range members {
		if node.IsIngress {
			ingressNodes = append(ingressNodes, node.UUID)
		}
	}
	for _, item := range workloads {
		if item.DomainRoutes == nil {
			continue
		}
		ports := domainPorts(item)
		for _, nodeUUID := range ingressNodes {
			for _, port := range ports {
				out = append(out, inertia.P("uuid", fmt.Sprintf("ingress:%s:%s:%d", nodeUUID, item.UUID, port),
					"sourceType", "node", "sourceUuid", nodeUUID, "destinationUuid", item.UUID,
					"protocol", "tcp", "port", port, "managed", true))
			}
		}
	}
	return out, nil
}

func domainPorts(item *models.NodeWorkload) []int64 {
	seen := map[int64]bool{}
	ports := []int64{}
	list, _ := item.DomainRoutes.Decode().([]any)
	for _, item := range list {
		route, ok := item.(*apiwrite.Map)
		if !ok || route == nil {
			continue
		}
		port := apiwrite.Int(route.Get("port"))
		if !seen[port] {
			seen[port] = true
			ports = append(ports, port)
		}
	}
	return ports
}

// firewallData is ClusterPageData::firewall() and ClusterPageController::firewall().
func firewallData(ctx context.Context, cluster *models.NodeCluster) (inertia.Props, error) {
	members, err := clusteradmin.Nodes(ctx, cluster)
	if err != nil {
		return nil, err
	}
	workloads, err := clusteradmin.MeshWorkloads(ctx, cluster)
	if err != nil {
		return nil, err
	}
	rules, err := loadFirewallRules(ctx, cluster.ID)
	if err != nil {
		return nil, err
	}
	nodeIDs, workloadIDs := []int64{}, []int64{}
	for _, rule := range rules {
		if rule.SourceNodeID != nil {
			nodeIDs = append(nodeIDs, *rule.SourceNodeID)
		}
		if rule.SourceWorkloadID != nil {
			workloadIDs = append(workloadIDs, *rule.SourceWorkloadID)
		}
		workloadIDs = append(workloadIDs, rule.DestinationWorkloadID)
	}
	nodesByID, err := models.Related[models.Node](ctx, nodeIDs)
	if err != nil {
		return nil, err
	}
	workloadsByID, err := models.Related[models.NodeWorkload](ctx, workloadIDs)
	if err != nil {
		return nil, err
	}
	canvasNodes := []inertia.Props{}
	for _, node := range members {
		subtitle := "Server"
		if node.WireGuardIP != nil {
			subtitle = *node.WireGuardIP
		}
		status := "Not ready"
		if node.IsUsable {
			status = "Ready"
		}
		canvasNodes = append(canvasNodes, inertia.P("id", "node:"+node.UUID, "type", "node", "uuid", node.UUID, "name", node.Name,
			"subtitle", subtitle, "status", status))
	}
	for _, item := range workloads {
		subtitle := "Internal DNS pending"
		if item.InternalDNSName != nil && *item.InternalDNSName != "" {
			subtitle = *item.InternalDNSName + ".default.coolify.internal"
		}
		canvasNodes = append(canvasNodes, inertia.P("id", "workload:"+item.UUID, "type", "workload", "uuid", item.UUID,
			"name", item.Name, "subtitle", subtitle, "status", apiwrite.Title(item.DesiredState)))
	}
	canvasRules, err := firewallCanvasRulesData(ctx, cluster, rules, members, workloads)
	if err != nil {
		return nil, err
	}
	systemRules := []inertia.Props{
		inertia.P("name", "WireGuard", "traffic", fmt.Sprintf("UDP / %d", cluster.WireGuardPort)),
		inertia.P("name", "Corrosion gossip", "traffic", "UDP / 8787"),
		inertia.P("name", "Corrosion local API", "traffic", "TCP / 8080"),
		inertia.P("name", "Application DNS", "traffic", "TCP + UDP / 53"),
		inertia.P("name", "Established connections", "traffic", "Stateful"),
		inertia.P("name", "Other mesh traffic", "traffic", "Denied"),
	}
	sourceOptions := []inertia.Props{inertia.P("value", "__group_nodes", "label", "Servers", "header", true)}
	for _, node := range members {
		sourceOptions = append(sourceOptions, inertia.P("value", "node:"+node.UUID, "label", node.Name))
	}
	sourceOptions = append(sourceOptions, inertia.P("value", "__group_workloads", "label", "Applications", "header", true))
	destinationOptions := []inertia.Props{}
	for _, item := range workloads {
		sourceOptions = append(sourceOptions, inertia.P("value", "workload:"+item.UUID, "label", item.Name))
		destinationOptions = append(destinationOptions, inertia.P("value", item.UUID, "label", item.Name))
	}
	rows := []inertia.Props{}
	for _, rule := range rules {
		var source, destination any
		if rule.SourceNodeID != nil {
			if node := nodesByID[*rule.SourceNodeID]; node != nil {
				source = node.Name
			}
		}
		if source == nil && rule.SourceWorkloadID != nil {
			if item := workloadsByID[*rule.SourceWorkloadID]; item != nil {
				source = item.Name
			}
		}
		if item := workloadsByID[rule.DestinationWorkloadID]; item != nil {
			destination = item.Name
		}
		rows = append(rows, inertia.P("uuid", rule.UUID, "source", source, "destination", destination,
			"protocol", rule.Protocol, "port", rule.Port))
	}
	return inertia.P(
		"canvas", inertia.P("nodes", canvasNodes, "rules", canvasRules, "storageKey", "coolify-firewall-canvas-"+cluster.UUID),
		"systemRules", systemRules, "sourceOptions", sourceOptions, "destinationOptions", destinationOptions, "rules", rows,
	), nil
}

// advancedData is ClusterPageController::advanced().
func advancedData(ctx context.Context, cluster *models.NodeCluster, canUpdate bool, now time.Time) (inertia.Props, error) {
	activated := clusteradmin.Activated(cluster)
	hasNodes, err := models.ExistsOwned[models.Node](ctx, cluster.TeamID, "node_cluster_id=$2", cluster.ID)
	if err != nil {
		return nil, err
	}
	label, err := clusteradmin.ImageStorageLabel(ctx, cluster)
	if err != nil {
		return nil, err
	}
	condition := "team_id=$1"
	args := []any{cluster.TeamID}
	if !canUpdate {
		condition = "team_id=$1 AND id=$2"
		id := int64(-1)
		if cluster.ImageRegistryCredentialID != nil {
			id = *cluster.ImageRegistryCredentialID
		}
		args = append(args, id)
	}
	credentials, err := models.List[models.RegistryCredential](ctx, "name", condition, args...)
	if err != nil {
		return nil, err
	}
	credentialOptions := []inertia.Props{inertia.P("value", "", "label", "None", "description", "A registry without a login")}
	for _, credential := range credentials {
		credentialOptions = append(credentialOptions, inertia.P("value", credential.UUID, "label", credential.Name,
			"description", credential.Registry+" · "+credential.Username))
	}
	needsRepair, err := clusteradmin.NeedsNetworkRepair(ctx, cluster)
	if err != nil {
		return nil, err
	}
	supportsTLS, err := clusteradmin.SupportsIngressTLS(ctx, cluster)
	if err != nil {
		return nil, err
	}
	var httpsKey any
	if supportsTLS {
		summary, err := clusteradmin.HTTPSKeySummary(ctx, cluster)
		if err != nil {
			return nil, err
		}
		canRotate, err := clusteradmin.CanRotateTLSKey(ctx, cluster)
		if err != nil {
			return nil, err
		}
		httpsKey = inertia.P("isRotating", clusteradmin.IsRotating(cluster), "canRotate", canUpdate && canRotate, "summary", summary)
	}
	members, err := clusteradmin.Nodes(ctx, cluster)
	if err != nil {
		return nil, err
	}
	byID := map[int64]*models.Node{}
	for _, node := range members {
		byID[node.ID] = node
	}
	operations, err := models.List[models.NodeOperation](ctx, "id DESC LIMIT 10",
		`(command_type NOT IN ('container.list.v1','discovery.corrosion.endpoints.reconcile.v1','discovery.corrosion.inspect.v1','network.firewall.inspect.v1','network.wireguard.inspect.v1','system.info.v1','system.ping.v1')
 OR status IN ('failed','timed_out','uncertain')) AND node_id IN (SELECT id FROM nodes WHERE node_cluster_id=$1)`, cluster.ID)
	if err != nil {
		return nil, err
	}
	opRows := []inertia.Props{}
	for _, operation := range operations {
		title, status, statusType := clusteradmin.OperationSummary(operation)
		nodeName := ""
		if node := byID[operation.NodeID]; node != nil {
			nodeName = node.Name
		}
		ago := ""
		if operation.CreatedAt != nil {
			ago = phptime.Ago(*operation.CreatedAt, now)
		}
		opRows = append(opRows, inertia.P("uuid", operation.UUID, "title", title, "status", status, "statusType", statusType,
			"detail", nodeName+" · "+ago))
	}
	return inertia.P(
		"networkActivated", activated, "cidrLocked", activated || hasNodes,
		"failover", nil, "imageStorageLabel", label, "registryCredentialOptions", credentialOptions,
		"httpsKey", httpsKey, "canRepairNetwork", canUpdate && needsRepair, "operations", opRows,
	), nil
}
