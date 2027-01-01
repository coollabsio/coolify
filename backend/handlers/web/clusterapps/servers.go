package clusterapps

import (
	"errors"
	"sort"
	"strconv"
	"strings"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodefailover"
	"app/internal/nodescale"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

const (
	serversRoute             = "project.cluster-application.servers"
	serversReplicasRoute     = "project.cluster-application.servers.replicas"
	serversLoadBalancerRoute = "project.cluster-application.servers.load-balancer"
	serversFailoverRoute     = "project.cluster-application.servers.failover"
	minStickySessionMaxAge   = 60
	maxStickySessionMaxAge   = 365 * 24 * 60 * 60
)

// servers is ClusterScalingSection::props().
func (p *page) clusterScaling() (inertia.Props, error) {
	if p.isDatabase() {
		return nil, webauth.Missing("NodeWorkload")
	}
	placements, err := nodescale.Placements(p.unit.Ctx, p.workload.ID)
	if err != nil {
		return nil, err
	}
	nodes := map[int64]*models.Node{}
	perServer := map[string]int{}
	for _, place := range placements {
		if place.Node == nil {
			continue
		}
		nodes[place.Node.ID] = place.Node
		perServer[place.Node.UUID]++
	}
	unique := make([]*models.Node, 0, len(nodes))
	for _, node := range nodes {
		unique = append(unique, node)
	}
	sort.SliceStable(unique, func(i, j int) bool {
		if unique[i].Name != unique[j].Name {
			return unique[i].Name < unique[j].Name
		}
		return unique[i].ID < unique[j].ID
	})
	servers := []inertia.Props{}
	for _, node := range unique {
		replicas := perServer[node.UUID]
		if replicas == 0 {
			replicas = 1
		}
		servers = append(servers, inertia.P(
			"uuid", node.UUID, "name", node.Name,
			"href", p.Path("node.show", "node_uuid", node.UUID),
			"replicas", replicas, "offline", nodescale.Offline(node),
		))
	}

	var cluster any
	if len(placements) > 0 && placements[0].Node != nil && placements[0].Node.NodeClusterID != nil {
		model, err := models.First[models.NodeCluster](p.unit.Ctx, "", "id=$1", *placements[0].Node.NodeClusterID)
		if err != nil {
			return nil, err
		}
		if model != nil {
			cluster = inertia.P("name", model.Name, "href", p.Path("node-cluster.show", "cluster_uuid", model.UUID))
		}
	}

	replicasCount := int(p.workload.Replicas)
	deploying, err := nodescale.DeployingReplicas(p.unit, p.workload.ID)
	if err != nil {
		return nil, err
	}
	// Extra replicas drain after the new ones run: poll until the count matches.
	var pollInterval any
	if len(placements) > replicasCount || deploying > 0 {
		pollInterval = nodescale.PollIntervalMS
	}
	var replicasProp, loadBalancerProp, failoverProp any
	if p.workload.PreviewOfID == nil {
		selected, err := selectedUUIDs(p.unit, p.workload.ID)
		if err != nil {
			return nil, err
		}
		options, err := p.replicaServerOptions(placements)
		if err != nil {
			return nil, err
		}
		var blockedReason any
		if replicasCount <= 1 {
			reason, err := nodescale.BlockedReason(p.unit, p.workload)
			if err != nil {
				return nil, err
			}
			if reason != "" {
				blockedReason = reason
			}
		}
		replicasProp = inertia.P(
			"saved", replicasCount,
			"max", nodescale.MaxReplicas,
			"deploying", deploying,
			"blockedReason", blockedReason,
			"isStackService", p.workload.NodeStackID != nil,
			"serverOptions", options,
			"form", inertia.P("replicas", max(1, replicasCount), "selectedServerUuids", selected),
			"url", p.link(serversReplicasRoute),
		)

		unsupported, err := nodescale.ServersWithoutStickySessions(p.unit, p.workload)
		if err != nil {
			return nil, err
		}
		maxAge := ""
		if p.workload.StickySessionMaxAge != nil {
			maxAge = strconv.FormatInt(*p.workload.StickySessionMaxAge, 10)
		}
		loadBalancerProp = inertia.P(
			"unsupportedServers", unsupported,
			"minMaxAge", minStickySessionMaxAge,
			"maxMaxAge", maxStickySessionMaxAge,
			"form", inertia.P(
				"isStickySessionEnabled", p.workload.IsStickySessionEnabled,
				"stickySessionCookieName", phpvalue.OrEmpty(p.workload.StickySessionCookieName),
				"stickySessionMaxAge", maxAge,
			),
			"url", p.link(serversLoadBalancerRoute),
		)
	}
	if nodefailover.Enabled && p.workload.PreviewOfID == nil {
		hasVolumeData, err := nodescale.HasVolumesWithData(p.unit, p.workload)
		if err != nil {
			return nil, err
		}
		failoverProp = inertia.P(
			"isStackService", p.workload.NodeStackID != nil,
			"enabled", p.workload.IsFailoverEnabled,
			"hasVolumeData", hasVolumeData,
			"url", p.link(serversFailoverRoute),
		)
	}
	return inertia.P(
		"cluster", cluster,
		"servers", servers,
		"placements", len(placements),
		"replicas", replicasProp,
		"loadBalancer", loadBalancerProp,
		"failover", failoverProp,
		"pollInterval", pollInterval,
	), nil
}

func selectedUUIDs(u *apiwrite.Unit, workloadID int64) ([]string, error) {
	uuids, err := models.Select[string](u.Ctx, `SELECT n.uuid FROM node_workload_selected_nodes s JOIN nodes n ON n.id=s.node_id
 WHERE s.node_workload_id=$1 ORDER BY n.id`, workloadID)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, uuid := range uuids {
		out = append(out, *uuid)
	}
	return out, nil
}

func (p *page) replicaServerOptions(placements []nodescale.Placement) ([]inertia.Props, error) {
	cluster, err := nodescale.Cluster(p.unit, p.workload)
	if err != nil || cluster == nil {
		return []inertia.Props{}, err
	}
	selected, err := nodescale.SelectedNodeIDs(p.unit.Ctx, p.workload.ID)
	if err != nil {
		return nil, err
	}
	replicas := map[int64]int{}
	for _, place := range placements {
		if place.Node != nil {
			replicas[place.Node.ID]++
		}
	}
	latest, err := models.First[models.NodeWorkloadRevision](p.unit.Ctx, "id DESC", "node_workload_id=$1", p.workload.ID)
	if err != nil {
		return nil, err
	}
	archs, err := nodescale.Architectures(p.unit.Ctx, p.Acting(), p.workload, latest)
	if err != nil {
		return nil, err
	}
	nodes, err := models.List[models.Node](p.unit.Ctx, "name", "node_cluster_id=$1 AND team_id=$2", cluster.ID, p.workload.TeamID)
	if err != nil {
		return nil, err
	}
	options := []inertia.Props{}
	for _, node := range nodes {
		if node.Role != "worker" && node.Role != "controller-worker" {
			continue
		}
		reason := ""
		own := workload.Architecture(node)
		if own != "" && len(archs) > 0 && !serversContainsString(archs, own) {
			reason = "Server " + node.Name + " has the " + own + " CPU architecture, but the image is only for " + strings.Join(archs, ", ") + "."
		} else if !serversContainsInt64(selected, node.ID) {
			allowed, err := clusternode.PlaceResource(p.unit.Ctx, p.access, node.ID)
			if err != nil {
				return nil, err
			}
			if !allowed {
				reason = "You may not place resources on this server."
			}
		}
		var description any
		if reason != "" {
			description = reason
		}
		options = append(options, inertia.P(
			"uuid", node.UUID, "name", node.Name, "ip", node.IP,
			"replicas", replicas[node.ID], "offline", nodescale.Offline(node),
			"description", description, "disabled", reason != "",
		))
	}
	return options, nil
}

func serversContainsString(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func serversContainsInt64(list []int64, value int64) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func serversStringsOf(value any) []string {
	out := []string{}
	switch list := value.(type) {
	case []any:
		for _, item := range list {
			out = append(out, apiwrite.String(item))
		}
	case []string:
		out = append(out, list...)
	}
	return out
}

func scaleActionError(err error) error {
	if invalid, ok := errors.AsType[*workload.Invalid](err); ok {
		errs := apiwrite.NewErrors()
		invalid.Errors.All(func(attribute, message string) {
			if attribute == "selected_server_uuids" {
				attribute = "selectedServerUuids"
			}
			errs.Add(attribute, message)
		})
		return webauth.Errors(errs)
	}
	return err
}

// SaveReplicas is ClusterScalingSection::saveReplicas().
func SaveReplicas(c *webauth.Context) (*webauth.Response, error) {
	var workloadID, replicas int64
	var selected []string
	var actor clusternode.Actor
	var requester *int64
	if _, err := opened(func(p *page) (*webauth.Response, error) {
		if err := p.need(clusternode.Write); err != nil {
			return nil, err
		}
		if err := p.need(clusternode.Deploy); err != nil {
			return nil, err
		}
		if p.isDatabase() {
			return nil, webauth.Missing("NodeWorkload")
		}
		in := p.Form()
		if err := in.Validate(nil,
			apiwrite.F("replicas", "required|integer|min:1|max:50"),
			apiwrite.F("selectedServerUuids", "present|array"),
			apiwrite.F("selectedServerUuids.*", "string"),
		); err.Any() {
			return nil, webauth.Errors(err)
		}
		workloadID = p.workload.ID
		replicas = apiwrite.Int(in.Get("replicas"))
		selected = serversStringsOf(in.Get("selectedServerUuids"))
		actor = p.access
		userID := p.User.ID
		requester = &userID
		return nil, nil
	})(c); err != nil {
		return nil, err
	}
	if _, err := nodescale.Scale(c, c.Acting(), workloadID, replicas, requester, actor, selected, true, false); err != nil {
		if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
			return resources.Error(c, phpvalue.EscapeHTML(refusal.Message))
		}
		if mapped := scaleActionError(err); mapped != err {
			return nil, mapped
		}
		return nil, err
	}
	return resources.Success(c, "Replicas saved.")
}

// SaveLoadBalancer is ClusterScalingSection::saveLoadBalancer().
func SaveLoadBalancer(c *webauth.Context) (*webauth.Response, error) {
	response, err := opened(func(p *page) (*webauth.Response, error) {
		if err := p.need(clusternode.Write); err != nil {
			return nil, err
		}
		if p.isDatabase() {
			return nil, webauth.Missing("NodeWorkload")
		}
		in := p.Form()
		if errs := in.Validate(nil,
			apiwrite.F("isStickySessionEnabled", "required|boolean"),
			apiwrite.F("stickySessionCookieName", "nullable|string"),
			apiwrite.F("stickySessionMaxAge", "nullable|string"),
		); errs.Any() {
			return nil, webauth.Errors(errs)
		}
		cookie := strings.TrimSpace(in.Text("stickySessionCookieName"))
		maxAge := strings.TrimSpace(in.Text("stickySessionMaxAge"))
		var cookieValue, maxAgeValue any
		if cookie != "" {
			cookieValue = cookie
		}
		if maxAge != "" {
			maxAgeValue = maxAge
		}
		options := apiwrite.M(
			"is_sticky_session_enabled", in.Boolean("isStickySessionEnabled", false),
			"sticky_session_cookie_name", cookieValue,
			"sticky_session_max_age", maxAgeValue,
		)
		err := workload.SaveIngress(p.unit, p.workload.ID, workload.SettingsChange{Options: &apiwrite.Input{Map: options}})
		if invalid, ok := errors.AsType[*workload.Invalid](err); ok {
			return nil, mappedErrors(invalid, map[string]string{
				"is_sticky_session_enabled":  "isStickySessionEnabled",
				"sticky_session_cookie_name": "stickySessionCookieName",
				"sticky_session_max_age":     "stickySessionMaxAge",
			}, "stickySessionCookieName")
		}
		if err != nil {
			return nil, err
		}
		return resources.Success(p.Context, "Load balancer saved. Ingress servers apply it without a redeploy.")
	})(c)
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		return resources.Error(c, phpvalue.EscapeHTML(refusal.Message))
	}
	return response, err
}

func failedSetting(c *webauth.Context, message string) (*webauth.Response, error) {
	return resources.Toasts(c, inertia.P("failed", true), resources.Toast{Type: "error", Title: "Error", Text: phpvalue.EscapeHTML(message)})
}

// SaveFailover is ClusterScalingSection::saveFailover().
func SaveFailover(c *webauth.Context) (*webauth.Response, error) {
	if !nodefailover.Enabled {
		return nil, webauth.NotFound
	}
	response, err := opened(func(p *page) (*webauth.Response, error) {
		if err := p.need(clusternode.Write); err != nil {
			return nil, err
		}
		if p.isDatabase() {
			return nil, webauth.Missing("NodeWorkload")
		}
		in := p.Form()
		if errs := in.Validate(nil, apiwrite.F("enabled", "required|boolean")); errs.Any() {
			return nil, webauth.Errors(errs)
		}
		if p.workload.PreviewOfID != nil || p.workload.NodeStackID != nil {
			return failedSetting(p.Context, "Only a cluster application or stack has this setting. A stack service uses the setting of its stack.")
		}
		if err := models.Update(p.unit.Ctx, p.workload, apiwrite.M("is_failover_enabled", in.Boolean("enabled", false))); err != nil {
			return nil, err
		}
		return resources.Success(p.Context, "Failover setting saved.")
	})(c)
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		return failedSetting(c, refusal.Message)
	}
	return response, err
}

// SaveStackFailover is ClusterStackGeneralSection::saveFailover().
func SaveStackFailover(c *webauth.Context) (*webauth.Response, error) {
	response, err := openedStack(func(p *stackPage) (*webauth.Response, error) {
		if err := p.need(clusternode.Write); err != nil {
			return nil, err
		}
		in := p.Form()
		if errs := in.Validate(nil, apiwrite.F("isFailoverEnabled", "required|boolean")); errs.Any() {
			return nil, webauth.Errors(errs)
		}
		if err := models.Update(p.unit.Ctx, p.stack, apiwrite.M("is_failover_enabled", in.Boolean("isFailoverEnabled", false))); err != nil {
			return nil, err
		}
		return resources.Success(p.Context, "Failover setting saved.")
	})(c)
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		return failedSetting(c, refusal.Message)
	}
	return response, err
}
