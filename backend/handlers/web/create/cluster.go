package create

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/newresource"
	"app/internal/nodeengine"
	"app/internal/nodenetwork"
	"app/internal/places"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/internal/workload"
	"app/models"
)

const (
	dockerImage   = "docker-image"
	notOnClusters = "Not available on clusters yet."
)

// clusterRule checks a target of a cluster: "cluster:<uuid>" for automatic placement, or "node:<uuid>".
const clusterRule = "regex:/^(cluster|node):.+$/"

// clusterTarget is a cluster with the servers that can take a new resource now. It has none while its network is not ready.
type clusterTarget struct {
	*models.NodeCluster
	nodes []*models.Node
}

func (t *clusterTarget) notReady() string {
	label, _ := nodenetwork.Badge(t.NodeCluster)
	return "The cluster network is not ready (" + label + "). Try again when it is active."
}

// clusterTargets lists the clusters with a server where the user can place resources. It is empty while Nodes are off.
func clusterTargets(ctx context.Context, p *places.Place) ([]*clusterTarget, error) {
	if enabled, err := clusternode.Enabled(ctx); err != nil || !enabled {
		return nil, err
	}
	clusters, err := models.ListOwned[models.NodeCluster](ctx, p.Team, "name", "true")
	if err != nil {
		return nil, err
	}
	nodes, err := models.ListOwned[models.Node](ctx, p.Team, "name", "node_cluster_id IS NOT NULL AND is_usable AND role IN ('worker','controller-worker')")
	if err != nil {
		return nil, err
	}
	mayPlace, out := workload.MayPlace(p.Access), []*clusterTarget{}
	for _, cluster := range clusters {
		t, shown := &clusterTarget{NodeCluster: cluster}, false
		for _, node := range nodes {
			if *node.NodeClusterID != cluster.ID {
				continue
			}
			allowed, err := mayPlace(ctx, node.ID)
			if err != nil {
				return nil, err
			}
			shown = shown || allowed
			if allowed && nodenetwork.Deployable(cluster, node) {
				t.nodes = append(t.nodes, node)
			}
		}
		if shown {
			out = append(out, t)
		}
	}
	return out, nil
}

// clusterOptions are the clusters of the step that selects the target.
func clusterOptions(targets []*clusterTarget) []inertia.Props {
	out := []inertia.Props{}
	for _, t := range targets {
		var reason, badge any
		if len(t.nodes) == 0 {
			reason = t.notReady()
		} else if label, kind := nodenetwork.Badge(t.NodeCluster); kind != "success" {
			badge = inertia.P("status", label, "type", kind)
		}
		nodes := []inertia.Props{}
		for _, node := range t.nodes {
			nodes = append(nodes, inertia.P("uuid", node.UUID, "name", node.Name, "isReachable", node.IsReachable))
		}
		out = append(out, inertia.P("uuid", t.UUID, "name", t.Name, "notReadyReason", reason, "networkBadge", badge, "nodes", nodes))
	}
	return out
}

// queryTarget is the cluster target in the address of the page. A server wins over a cluster.
func queryTarget(c *webauth.Context) string {
	if uuid := c.Query("server"); uuid != "" {
		return "node:" + uuid
	}
	if uuid := c.Query("cluster"); uuid != "" {
		return "cluster:" + uuid
	}
	return ""
}

// imageFlow has the targets of the form for a Docker image: the clusters, and the Docker server of the address. With Nodes off, the
// form has no choice.
func imageFlow(c *webauth.Context, u *apiwrite.Unit, p *places.Place) (inertia.Props, error) {
	value, destination := queryTarget(c), c.Query("destination")
	if destination != "" && value == "" {
		value = "destination:" + destination
	}
	enabled, err := clusternode.Enabled(u.Ctx)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return inertia.P("deploymentTarget", value, "deploymentTargets", nil), nil
	}
	targets, err := clusterTargets(u.Ctx, p)
	if err != nil {
		return nil, err
	}
	options := []inertia.Props{}
	option := func(value, label string, description any, disabled bool) {
		options = append(options, inertia.P("value", value, "label", label, "description", description, "disabled", disabled))
	}
	for _, t := range targets {
		if len(t.nodes) == 0 {
			option("cluster:"+t.UUID, t.Name+" · Automatic placement · not ready", nil, true)
			continue
		}
		noun, architectures := "servers", []string{}
		if len(t.nodes) == 1 {
			noun = "server"
		}
		for _, node := range t.nodes {
			if name := workload.Architecture(node); name != "" && !slices.Contains(architectures, name) {
				architectures = append(architectures, name)
			}
		}
		slices.Sort(architectures)
		option("cluster:"+t.UUID, fmt.Sprintf("%s · Automatic placement · %d available %s", t.Name, len(t.nodes), noun), orNil(strings.Join(architectures, ", ")), false)
		for _, node := range t.nodes {
			option("node:"+node.UUID, t.Name+" · Server: "+node.Name, orNil(workload.Architecture(node)), false)
		}
	}
	if destination != "" {
		at, err := findPlacement(newresource.Call(c, u), destination)
		if err != nil {
			return nil, err
		}
		if at != nil {
			option("destination:"+at.UUID(), at.Server.Name+" · Docker server", nil, false)
		}
	}
	return inertia.P("deploymentTarget", value, "deploymentTargets", options), nil
}

func orNil(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// ChooseCluster is ClusterResourceCreateController::choose(): checks the target, opens the form of the type, or the page that
// creates the database or the service. PostgreSQL first picks its image.
func ChooseCluster(c *webauth.Context) (*webauth.Response, error) {
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("type", "required|string|max:255"),
		apiwrite.F("target", "required", "string", clusterRule), apiwrite.F("spread", "boolean"), databaseImageRules); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	p, err := creating(c)
	if err != nil {
		return nil, err
	}
	kind, target := in.Text("type"), in.Text("target")
	by, uuid, _ := strings.Cut(target, ":")
	refuse := func(text string) (*webauth.Response, error) {
		return c.JSON(http.StatusUnprocessableEntity, inertia.P("toast", webshell.Toast("error", text)))
	}
	refusal := func(cluster *models.NodeCluster) (string, error) {
		if strings.HasPrefix(kind, newresource.OneClick) {
			return refusedOn(c, p, cluster, kind)
		}
		if kind == dockerImage || slices.Contains(clusterBuilds, kind) || nodeengine.Find(kind) != nil {
			return "", nil
		}
		return notOnClusters, nil
	}
	if by == "node" {
		found, err := models.FirstOwned[models.Node](c, p.Team, "", "uuid=$2 AND is_usable AND role IN ('worker','controller-worker')", uuid)
		if err != nil {
			return nil, err
		}
		if found == nil {
			return nil, webauth.Missing("Node")
		}
		if allowed, err := clusternode.PlaceResource(c, p.Access, found.ID); err != nil {
			return nil, err
		} else if !allowed {
			return nil, &webauth.Abort{Status: http.StatusForbidden, Message: "You cannot place resources on this server."}
		}
		if found.NodeClusterID == nil {
			return nil, webauth.Missing("NodeCluster")
		}
		cluster, err := models.First[models.NodeCluster](c, "", "id=$1", *found.NodeClusterID)
		if err != nil {
			return nil, err
		}
		if cluster == nil {
			return nil, webauth.Missing("NodeCluster")
		}
		if !nodenetwork.Deployable(cluster, found) {
			return refuse((&clusterTarget{NodeCluster: cluster}).notReady())
		}
		if text, err := refusal(cluster); err != nil {
			return nil, err
		} else if text != "" {
			return refuse(text)
		}
	} else {
		cluster, err := models.FirstOwned[models.NodeCluster](c, p.Team, "", "uuid=$2", uuid)
		if err != nil {
			return nil, err
		}
		if cluster == nil {
			return nil, webauth.Missing("NodeCluster")
		}
		nodes, err := models.List[models.Node](c, "id", "node_cluster_id=$1 AND is_usable AND role IN ('worker','controller-worker')", cluster.ID)
		if err != nil {
			return nil, err
		}
		placeable, deployable := false, false
		for _, member := range nodes {
			allowed, err := clusternode.PlaceResource(c, p.Access, member.ID)
			if err != nil {
				return nil, err
			}
			placeable = placeable || allowed
			deployable = deployable || nodenetwork.Deployable(cluster, member)
		}
		if !placeable {
			return nil, &webauth.Abort{Status: http.StatusForbidden, Message: "You cannot place resources on a server of this cluster."}
		}
		if !deployable {
			return refuse((&clusterTarget{NodeCluster: cluster}).notReady())
		}
		if text, err := refusal(cluster); err != nil {
			return nil, err
		} else if text != "" {
			return refuse(text)
		}
	}
	if kind == "postgresql" && strings.TrimSpace(in.Text("database_image")) == "" {
		return c.JSON(http.StatusOK, inertia.P("step", "select-postgresql-type"))
	}
	values := map[string]string{"type": kind}
	key := "cluster"
	if by == "node" {
		key = "server"
		values["server"] = uuid
	} else {
		values["cluster"] = uuid
	}
	placement := ""
	if by == "cluster" && in.Boolean("spread", false) && strings.HasPrefix(kind, newresource.OneClick) {
		placement = "spread"
		values["placement"] = placement
	}
	image := ""
	if kind == "postgresql" {
		image = in.Text("database_image")
		values["database_image"] = image
	}
	rememberChosen(c, creationKey(p.Project.UUID, p.Environment.UUID, values))
	location := c.Path("project.resource.create", p.Params()...) + "?type=" + url.QueryEscape(kind) + "&" + key + "=" + url.QueryEscape(uuid)
	if placement != "" {
		location += "&placement=" + url.QueryEscape(placement)
	}
	if kind == "postgresql" {
		location += "&database_image=" + url.QueryEscape(image)
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", location))
}

// StoreCluster is ClusterResourceCreateController::store(): creates the database or the one-click service of the pending
// page on its cluster target.
func StoreCluster(c *webauth.Context) (*webauth.Response, error) {
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("type", "required|string|max:255"),
		apiwrite.F("target", "required", "string", clusterRule), apiwrite.F("spread", "boolean"), databaseImageRules); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	p, err := creating(c)
	if err != nil {
		return nil, err
	}
	kind, image := in.Text("type"), in.Text("database_image")
	if strings.HasPrefix(kind, newresource.OneClick) {
		return storeService(c, p, in)
	}
	engine := nodeengine.Find(kind)
	if engine == nil || engine.Type == "postgresql" && strings.TrimSpace(image) == "" {
		return nil, &webauth.Abort{Status: http.StatusUnprocessableEntity}
	}
	cluster, node, err := findTarget(c, p.Team, in.Text("target"))
	if err != nil {
		return nil, err
	}
	created, err := workload.Create(c, c.Acting(), clusternode.Link(), workload.Input{
		EnvironmentID: p.Environment.ID, ClusterID: cluster, NodeID: node, Engine: engine, Image: image, MayPlace: workload.MayPlace(p.Access),
	})
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		return c.JSON(http.StatusOK, inertia.P("clusterError", inertia.P("title", "The database could not be created", "message", refusal.Message)))
	}
	if err != nil {
		return nil, err
	}
	location := c.RouteURL("project.cluster-application.show", append(p.Params(), "workload_uuid", created.UUID)...)
	return c.JSON(http.StatusOK, inertia.P("redirect", location))
}

// findTarget finds the cluster, and the server when the user selected one. Both belong to the team of the project.
func findTarget(ctx context.Context, team int64, target string) (cluster int64, node *int64, err error) {
	kind, uuid, _ := strings.Cut(target, ":")
	if kind == "node" {
		found, err := models.FirstOwned[models.Node](ctx, team, "", "uuid=$2 AND node_cluster_id IS NOT NULL", uuid)
		if err != nil {
			return 0, nil, err
		}
		if found == nil {
			return 0, nil, webauth.Missing("Node")
		}
		return *found.NodeClusterID, &found.ID, nil
	}
	found, err := models.FirstOwned[models.NodeCluster](ctx, team, "", "uuid=$2", uuid)
	if err != nil {
		return 0, nil, err
	}
	if found == nil {
		return 0, nil, webauth.Missing("NodeCluster")
	}
	return found.ID, nil, nil
}

// onCluster creates an application from an image on a cluster. It asks the registry and can wait for a server, so it runs outside of
// a transaction.
func (f *applicationForm) onCluster(target, image, name string, values inertia.Props) (*webauth.Response, error) {
	input, err := f.clusterInput(target)
	if err != nil {
		return nil, err
	}
	input.Image, input.Name = image, name
	created, err := workload.Create(f.c, f.c.Acting(), clusternode.Link(), input)
	return f.onClusterDone(created, err, "imageName", values)
}

// clusterInput has the environment of the page and the target of the form, for a user who can create resources here.
func (f *applicationForm) clusterInput(target string) (workload.Input, error) {
	enabled, err := clusternode.Enabled(f.c)
	if err != nil {
		return workload.Input{}, err
	}
	if !enabled {
		return workload.Input{}, webauth.NotFound
	}
	if f.place, err = creating(f.c); err != nil {
		return workload.Input{}, err
	}
	cluster, node, err := findTarget(f.c, f.place.Team, target)
	return workload.Input{EnvironmentID: f.place.Environment.ID, ClusterID: cluster, NodeID: node, MayPlace: workload.MayPlace(f.place.Access)}, err
}

// onClusterDone gives the page of the new application, or the reason of a refusal below field.
func (f *applicationForm) onClusterDone(created *models.NodeWorkload, err error, field string, values inertia.Props) (*webauth.Response, error) {
	return f.createdOnCluster(func() string {
		return f.c.RouteURL("project.cluster-application.show", append(f.place.Params(), "workload_uuid", created.UUID)...)
	}, err, field, values)
}

func (f *applicationForm) createdOnCluster(location func() string, err error, field string, values inertia.Props) (*webauth.Response, error) {
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		errs := apiwrite.NewErrors()
		errs.Add(field, refusal.Message)
		return f.failed(errs, values)
	}
	if err != nil {
		return nil, webauth.Translated(err)
	}
	f.location = location()
	return f.answer(nil)
}
