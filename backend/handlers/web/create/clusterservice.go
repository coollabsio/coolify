package create

import (
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync"

	"app/handlers/web/resourcepage"
	"app/internal/apiwrite"
	"app/internal/composestore"
	"app/internal/inertia"
	"app/internal/newresource"
	"app/internal/nodenetwork"
	"app/internal/nodestack"
	"app/internal/places"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
)

// stackTemplate is a one-click service as a stack.
type stackTemplate struct {
	file    *nodestack.File
	invalid string // Why Coolify cannot read the Compose file.
	ports   []workload.ServicePorts
}

// stackTemplates holds the parsed templates until Coolify downloads new ones.
var stackTemplates struct {
	sync.Mutex
	source uintptr
	all    map[string]*stackTemplate
}

func parsedTemplates(u *apiwrite.Unit) (map[string]*stackTemplate, error) {
	templates, err := composestore.Templates(u)
	if err != nil {
		return nil, err
	}
	stackTemplates.Lock()
	defer stackTemplates.Unlock()
	source := reflect.ValueOf(templates).Pointer()
	if stackTemplates.source == source {
		return stackTemplates.all, nil
	}
	all := map[string]*stackTemplate{}
	for key, template := range templates {
		all[key] = parseTemplate(template.Compose)
	}
	stackTemplates.source, stackTemplates.all = source, all
	return all, nil
}

func parseTemplate(source string) *stackTemplate {
	file, err := nodestack.Parse(source)
	if err != nil {
		return &stackTemplate{invalid: err.Error()}
	}
	t := &stackTemplate{file: file}
	services, err := file.Services(file.Variables(nil, "stack", nodestack.DomainBase{Scheme: "http", Host: "example.com"}), nil, nil)
	if err != nil {
		return t // The creation gives the reason.
	}
	for _, service := range services {
		if len(service.Ports) > 0 {
			t.ports = append(t.ports, workload.ServicePorts{Service: service.Name, Ports: service.Ports})
		}
	}
	return t
}

// serviceClusters checks one-click services against the clusters that the user can select.
type serviceClusters struct {
	unit      *apiwrite.Unit
	clusters  []*models.NodeCluster
	ports     map[int64]bool // Clusters that can publish ports.
	features  nodestack.Features
	templates map[string]*stackTemplate
}

func serviceClustersOf(u *apiwrite.Unit, clusters []*models.NodeCluster) (*serviceClusters, error) {
	s := &serviceClusters{unit: u, clusters: clusters, ports: map[int64]bool{}}
	for _, cluster := range clusters {
		members, err := models.List[models.Node](u.Ctx, "id", "node_cluster_id=$1", cluster.ID)
		if err != nil {
			return nil, err
		}
		// A service is available when one of the clusters has the feature. The creation checks the selected cluster again.
		offer := func(feature *bool, capability string) {
			*feature = *feature || nodenetwork.Supported(members, capability)
		}
		s.ports[cluster.ID] = nodenetwork.Supported(members, protocol.CapabilityFirewallPublishedPorts)
		s.features.PublishedPorts = s.features.PublishedPorts || s.ports[cluster.ID]
		s.features.UnderscoreNames = s.features.UnderscoreNames || nodenetwork.SupportsUnderscoreNames(members)
		offer(&s.features.ContainerSocket, protocol.CapabilityWorkloadContainerSocket)
		offer(&s.features.User, protocol.CapabilityWorkloadUser)
		offer(&s.features.RuntimeOptions, protocol.CapabilityWorkloadRuntimeOptions)
		offer(&s.features.RuntimeOptionsV2, protocol.CapabilityWorkloadRuntimeOptionsV2)
	}
	var err error
	s.templates, err = parsedTemplates(u)
	return s, err
}

func (s *serviceClusters) portConflict(t *stackTemplate, cluster *models.NodeCluster) (string, error) {
	if len(t.ports) == 0 {
		return "", nil
	}
	if !s.ports[cluster.ID] {
		return "The service " + t.ports[0].Service + " publishes ports, which needs Sentinel with " + protocol.CapabilityFirewallPublishedPorts +
			" on every server of the cluster.", nil
	}
	return workload.PortConflict(s.unit, cluster, t.ports, nil)
}

// reasons tells why no cluster can run a service, or is nil, and gives the port conflicts by the UUID of the cluster.
func (s *serviceClusters) reasons(key string) (reason any, conflicts inertia.Props, err error) {
	t := s.templates[key]
	if t == nil || len(s.clusters) == 0 {
		return nil, nil, nil
	}
	if t.invalid != "" {
		return t.invalid, nil, nil
	}
	if text := t.file.Unavailable(s.features, nil); text != "" {
		return text, nil, nil
	}
	for _, cluster := range s.clusters {
		text, err := s.portConflict(t, cluster)
		if err != nil {
			return nil, nil, err
		}
		if text != "" {
			conflicts = append(conflicts, inertia.P(cluster.UUID, text)...)
		}
	}
	if len(conflicts) == len(s.clusters) {
		reason = conflicts[0].Value
	}
	return reason, conflicts, nil
}

func clustersOf(targets []*clusterTarget) []*models.NodeCluster {
	out := []*models.NodeCluster{}
	for _, t := range targets {
		out = append(out, t.NodeCluster)
	}
	return out
}

// templateOf is the template of a one-click service type, or nil.
func templateOf(u *apiwrite.Unit, kind string) (*composestore.Template, error) {
	name, ok := strings.CutPrefix(kind, newresource.OneClick)
	if !ok {
		return nil, nil
	}
	template, err := composestore.FindTemplate(u, name)
	if err != nil || template == nil || template.Compose == "" {
		return nil, err
	}
	return template, nil
}

// refusedOn tells why a one-click service cannot run on the selected cluster, or is empty.
func refusedOn(c *webauth.Context, p *places.Place, cluster *models.NodeCluster, kind string) (text string, err error) {
	targets, err := clusterTargets(c, p)
	if err != nil {
		return "", err
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		template, err := templateOf(u, kind)
		if err != nil {
			return err
		}
		if template == nil {
			return webauth.NotFound
		}
		s, err := serviceClustersOf(u, clustersOf(targets))
		if err != nil {
			return err
		}
		reason, conflicts, err := s.reasons(template.Key)
		if err != nil {
			return err
		}
		if reason == nil {
			reason = conflicts.Get(cluster.UUID)
		}
		if reason != nil {
			text = "Not available on this cluster. " + reason.(string)
		}
		return nil
	})
	return text, err
}

func stackUser(c *webauth.Context, p *places.Place) nodestack.User {
	return nodestack.User{ID: &c.User.ID, Actor: p.Access, Sees: resourcepage.ConflictViewer{Context: c}.Sees}
}

func stackURL(c *webauth.Context, p *places.Place, stack *models.NodeStack) string {
	return c.RouteURL("project.cluster-stack.show", append(p.Params(), "stack_uuid", stack.UUID)...)
}

// storeService creates the stack of a one-click service. It asks the registry for the images, so it runs outside of a transaction.
func storeService(c *webauth.Context, p *places.Place, in apiwrite.Input) (*webauth.Response, error) {
	var template *composestore.Template
	if err := c.Write(func(u *apiwrite.Unit) (err error) {
		template, err = templateOf(u, in.Text("type"))
		return err
	}); err != nil {
		return nil, err
	}
	if template == nil {
		return nil, webauth.NotFound
	}
	cluster, node, err := findTarget(c, p.Team, in.Text("target"))
	if err != nil {
		return nil, err
	}
	created, err := nodestack.Create(c, c.Acting(), nodestack.Input{EnvironmentID: p.Environment.ID, ClusterID: cluster, NodeID: node,
		Spread: node == nil && in.Boolean("spread", false), Template: template.Key, Compose: template.Compose, User: stackUser(c, p)})
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		return c.JSON(http.StatusOK, inertia.P("clusterError", inertia.P("title", "The stack could not be created", "message", refusal.Message)))
	}
	if err != nil {
		return nil, webauth.Translated(err)
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", stackURL(c, p, created)))
}
