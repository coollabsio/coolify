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
	"app/internal/nodenetwork"
	"app/internal/places"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/internal/workload"
	"app/models"
)

const (
	dockerImage           = "docker-image"
	notOnClusters         = "Not available on clusters yet."
	servicesNotOnClusters = "One-click services are not available on clusters yet."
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

// ChooseCluster is the end of the picker for a cluster or one of its servers: it opens the form of the type.
func ChooseCluster(c *webauth.Context) (*webauth.Response, error) {
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("type", "required|string|max:255"), apiwrite.F("target", "required", "string", clusterRule)); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	p, err := creating(c)
	if err != nil {
		return nil, err
	}
	targets, err := clusterTargets(c, p)
	if err != nil {
		return nil, err
	}
	kind, uuid, _ := strings.Cut(in.Text("target"), ":")
	at := slices.IndexFunc(targets, func(t *clusterTarget) bool {
		return kind == "cluster" && t.UUID == uuid || kind == "node" && slices.ContainsFunc(t.nodes, func(node *models.Node) bool { return node.UUID == uuid })
	})
	refuse := func(text string) (*webauth.Response, error) {
		return c.JSON(http.StatusUnprocessableEntity, inertia.P("toast", webshell.Toast("error", text)))
	}
	switch {
	case at < 0:
		return nil, webauth.NotFound
	case in.Text("type") != dockerImage && !slices.Contains(clusterBuilds, in.Text("type")):
		return refuse(notOnClusters)
	case len(targets[at].nodes) == 0:
		return refuse(targets[at].notReady())
	}
	name := "cluster"
	if kind == "node" {
		name = "server"
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", c.Path("project.resource.create", p.Params()...)+"?type="+in.Text("type")+"&"+name+"="+url.QueryEscape(uuid)))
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
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		errs := apiwrite.NewErrors()
		errs.Add(field, refusal.Message)
		return f.failed(errs, values)
	}
	if err != nil {
		return nil, webauth.Translated(err)
	}
	f.location = f.c.RouteURL("project.cluster-application.show", append(f.place.Params(), "workload_uuid", created.UUID)...)
	return f.answer(nil)
}
