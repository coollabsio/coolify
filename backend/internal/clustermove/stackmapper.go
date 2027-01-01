package clustermove

import (
	"context"
	"database/sql"
	"errors"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clustermovedata"
	"app/internal/clusternode"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/domains"
	"app/internal/envvars"
	"app/internal/nodebuild"
	"app/internal/nodenetwork"
	"app/internal/nodestack"
	"app/internal/workload"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
)

var stackServicePort = regexp.MustCompile(`(?i)(?:SERVICE_FQDN|SERVICE_URL)_[A-Za-z0-9_]+_([0-9]+)$`)

func stackSupports(source *apiwrite.Record) bool {
	return source != nil && (source.Model.Type == "service" || (source.Model.Type == "application" && source.Text("build_pack") == "dockercompose"))
}

// stackCompose is the Compose file and the repository directory of a v4 stack source. For an application from Git it
// reads the file through the same path that the cluster stack uses.
func stackCompose(ctx context.Context, u *apiwrite.Unit, source *apiwrite.Record) (string, *nodestack.Git, *nodestack.Source, error) {
	if source.Model.Type == "service" {
		raw := source.Text("docker_compose_raw")
		if strings.TrimSpace(raw) == "" {
			return "", nil, nil, errors.New("The service has no Compose file.")
		}
		return raw, nil, nil, nil
	}
	repository, gitSource, err := v4GitSource(u, source)
	if err != nil {
		return "", nil, nil, err
	}
	location := strings.TrimSpace(source.Text("docker_compose_location"))
	if location == "" {
		location = "/docker-compose.yaml"
	}
	base := strings.TrimSpace(source.Text("base_directory"))
	filePath, ok := cleanRepoPath(base + "/" + location)
	if !ok {
		return "", nil, nil, errors.New("Enter the location of the Compose file in the repository.")
	}
	if err := u.Commit(); err != nil {
		return "", nil, nil, err
	}
	team, err := teamOfSource(u, source)
	if err != nil {
		return "", nil, nil, err
	}
	file, err := nodebuild.ReadFile(ctx, u.Service, team, nodebuild.GitSource{Repository: repository, Branch: source.Text("git_branch"), Source: gitSource}, filePath)
	if err != nil {
		return "", nil, nil, err
	}
	gitDir := path.Dir(filePath)
	if gitDir == "." || gitDir == "/" {
		gitDir = ""
	}
	sourceGit := &nodestack.Source{
		GitSource:     nodebuild.GitSource{Repository: repository, Branch: source.Text("git_branch"), Commit: file.Commit, HostKeys: file.HostKeys, Source: gitSource},
		BaseDirectory: base, ComposeLocation: location,
	}
	return file.Content, &nodestack.Git{Directory: strings.TrimLeft(gitDir, "/")}, sourceGit, nil
}

func cleanRepoPath(value string) (string, bool) {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\\", "/"))
	if value == "" || strings.HasPrefix(value, "/") {
		return "", false
	}
	clean := path.Clean(value)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", false
	}
	return clean, true
}

func clusterMembers(u *apiwrite.Unit, cluster *models.NodeCluster) ([]*models.Node, error) {
	return models.List[models.Node](u.Ctx, "id", "node_cluster_id=$1", cluster.ID)
}

func stackFeatures(members []*models.Node) nodestack.Features {
	return nodestack.Features{
		UnderscoreNames:  nodenetwork.SupportsUnderscoreNames(members),
		PublishedPorts:   nodenetwork.Supported(members, protocol.CapabilityFirewallPublishedPorts),
		ContainerSocket:  nodenetwork.Supported(members, protocol.CapabilityWorkloadContainerSocket),
		User:             nodenetwork.Supported(members, protocol.CapabilityWorkloadUser),
		RuntimeOptions:   nodenetwork.Supported(members, protocol.CapabilityWorkloadRuntimeOptions),
		RuntimeOptionsV2: nodenetwork.Supported(members, protocol.CapabilityWorkloadRuntimeOptionsV2),
	}
}

func stackVariablesOf(u *apiwrite.Unit, source *apiwrite.Record) (map[string]string, error) {
	result := map[string]string{}
	owner, err := envvarsOwner(u, source)
	if err != nil {
		return result, err
	}
	variables, err := owner.List(false)
	if err != nil {
		return result, err
	}
	server, err := destinationServer(u, source)
	if err != nil {
		return result, err
	}
	for _, variable := range variables {
		key := variable.Key
		value, err := owner.RealValue(variable, envvars.Everything)
		if err != nil {
			return result, err
		}
		text := ""
		if value != nil {
			text = *value
		}
		if stackServicePort.MatchString(key) || strings.HasPrefix(key, "SERVICE_FQDN_") || strings.HasPrefix(key, "SERVICE_URL_") {
			if isGeneratedDomain(server, text) {
				continue
			}
		}
		result[key] = text
	}
	return result, nil
}

func envvarsOwner(u *apiwrite.Unit, source *apiwrite.Record) (*envvars.Owner, error) {
	return envvars.OwnerOf(u, source)
}

// stackCheck checks a v4 Compose application or service against the rules of a cluster.
func stackCheck(ctx context.Context, u *apiwrite.Unit, source *apiwrite.Record, cluster *models.NodeCluster, targetNode *models.Node, requester *int64, actor clusternode.Actor) ([]string, error) {
	compose, gitDir, _, err := stackCompose(ctx, u, source)
	if err != nil {
		return []string{err.Error()}, nil
	}
	file, err := nodestack.Parse(compose)
	if err != nil {
		return []string{err.Error()}, nil
	}
	members, err := clusterMembers(u, cluster)
	if err != nil {
		return nil, err
	}
	if reason := file.Unavailable(stackFeatures(members), gitDir); reason != "" {
		return []string{"This resource cannot run on Nodes. " + reason}, nil
	}
	if reason := file.AdminOnly(); reason != "" {
		team, err := teamOfSource(u, source)
		if err != nil {
			return nil, err
		}
		admin, err := workload.IsAdmin(u, requester, team)
		if err != nil {
			return nil, err
		}
		if !admin {
			return []string{reason}, nil
		}
	}
	reasons := []string{}
	variables, err := stackVariablesOf(u, source)
	if err != nil {
		return nil, err
	}
	if generatedDomainBase(cluster, members) == "" && (strings.Contains(compose, "SERVICE_URL_") || strings.Contains(compose, "SERVICE_FQDN_")) {
		reasons = append(reasons, "Turn on ingress for a server of the cluster to generate the domains of this resource.")
	}
	services, err := file.Services(variables, gitDir, nil)
	if err != nil {
		reasons = append(reasons, err.Error())
	} else {
		var ports []workload.ServicePorts
		for _, service := range services {
			if len(service.Ports) > 0 {
				ports = append(ports, workload.ServicePorts{Service: service.Name, Ports: service.Ports})
			}
		}
		if conflict, err := workload.PortConflict(u, cluster, ports, nil); err != nil {
			return nil, err
		} else if conflict != "" {
			reasons = append(reasons, "This resource cannot run on Nodes. "+conflict)
		}
	}
	if len(reasons) > 0 {
		return reasons, nil
	}
	// Placement: CPU architectures of the images and of the builders, then the capability of the
	// target Node to receive copied volumes.
	architectures, err := stackArchitectures(ctx, u, services, cluster)
	if err != nil {
		if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
			return append(reasons, refusal.Message), nil
		}
		return nil, err
	}
	var nodeID *int64
	if targetNode != nil {
		nodeID = &targetNode.ID
	}
	selected, err := workload.SelectNode(u, cluster, nodeID, actor, architectures)
	if err != nil {
		if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
			return []string{refusal.Message}, nil
		}
		return nil, err
	}
	hasData, err := stackHasData(u, source)
	if err != nil {
		return nil, err
	}
	if hasData {
		supported, _ := clusternode.Supports(selected, VolumeImport)
		if !supported {
			reasons = append(reasons, "The server "+selected.Name+" cannot receive the data of the volumes. Upgrade Sentinel on the server to a version with "+VolumeImport+".")
		}
	}
	return reasons, nil
}

// stackArchitectures are the CPU architectures that every service of the stack can run on, like CreateClusterStack::architectures().
func stackArchitectures(ctx context.Context, u *apiwrite.Unit, services []*nodestack.Service, cluster *models.NodeCluster) ([]string, error) {
	var images []string
	builds := false
	for _, service := range services {
		if service.Build != nil {
			builds = true
			continue
		}
		if service.Image != "" && !containsString(images, service.Image) {
			images = append(images, service.Image)
		}
	}
	var builderArchs []string
	var err error
	if builds {
		builderArchs, err = nodebuild.BuilderArchitectures(ctx, cluster.ID)
		if err != nil {
			return nil, err
		}
	}
	var known map[string][]string
	if len(images) > 0 {
		// The registry lookup is network work: commit the reads first so no transaction stays open.
		if err := u.Commit(); err != nil {
			return nil, err
		}
		if known, err = workload.Architectures(ctx, u.Service, images); err != nil {
			return nil, err
		}
	}
	var common []string
	set := false
	for _, service := range services {
		var own []string
		if service.Build != nil {
			own = builderArchs
		} else {
			own = known[service.Image]
		}
		if len(own) == 0 {
			continue
		}
		if !set {
			common, set = append([]string{}, own...), true
			continue
		}
		kept := common[:0]
		for _, name := range common {
			if containsString(own, name) {
				kept = append(kept, name)
			}
		}
		common = kept
		if len(common) == 0 {
			names := make([]string, 0, len(services))
			for _, service := range services {
				names = append(names, service.Name)
			}
			return nil, &workload.Refusal{Message: "The images of the services " + strings.Join(names, ", ") + " have no CPU architecture in common, so they cannot run on one server."}
		}
	}
	return common, nil
}

// stackHasData tells whether the v4 stack has a volume or directory mount that moves.
func stackHasData(u *apiwrite.Unit, source *apiwrite.Record) (bool, error) {
	owners, err := stackOwnerRecords(u, source)
	if err != nil {
		return false, err
	}
	for _, owner := range owners {
		exists, err := u.Exists("local_persistent_volumes WHERE resource_type=$1 AND resource_id=$2", owner.Model.Class, owner.ID())
		if err != nil {
			return false, err
		}
		if exists {
			return true, nil
		}
		exists, err = u.Exists("local_file_volumes WHERE resource_type=$1 AND resource_id=$2 AND is_directory", owner.Model.Class, owner.ID())
		if err != nil {
			return false, err
		}
		if exists {
			return true, nil
		}
	}
	return false, nil
}

// stackOwnerRecords are the v4 records whose volumes the stack takes: the application, or the parts of a service.
func stackOwnerRecords(u *apiwrite.Unit, source *apiwrite.Record) ([]*apiwrite.Record, error) {
	if source.Model.Type != "service" {
		return []*apiwrite.Record{source}, nil
	}
	out := []*apiwrite.Record{}
	apps, err := u.List("service_application", "id", "service_id=$1 AND deleted_at IS NULL", source.ID())
	if err != nil {
		return nil, err
	}
	out = append(out, apps...)
	dbs, err := u.List("service_database", "id", "service_id=$1 AND deleted_at IS NULL", source.ID())
	if err != nil {
		return nil, err
	}
	out = append(out, dbs...)
	if source.Raw("environment_id") == nil {
		for _, part := range out {
			if part.Raw("application_id") != nil {
				app, err := u.List("application", "id", "id=$1", part.Raw("application_id"))
				if err != nil {
					return nil, err
				}
				if len(app) > 0 && app[0].Raw("environment_id") != nil {
					source.Set("environment_id", app[0].Raw("environment_id"))
					break
				}
			}
		}
	}
	return out, nil
}

// generatedDomainBase is the host part of the generated domains of the cluster, or "".
func generatedDomainBase(cluster *models.NodeCluster, members []*models.Node) string {
	_, host := nodenetwork.GeneratedDomain(cluster, members)
	return host
}

// stackCreate creates the stopped stack on one Node with the v4 variables, tags, grants and tasks.
func stackCreate(ctx context.Context, s *apiwrite.Service, source *apiwrite.Record, environment *models.Environment, cluster *models.NodeCluster, targetNode *models.Node, requester *int64, actor clusternode.Actor) (*models.NodeStack, error) {
	var compose string
	var gitDir *nodestack.Git
	var gitSource *nodestack.Source
	var variables map[string]string
	if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		compose, gitDir, gitSource, err = stackCompose(ctx, u, source)
		if err != nil {
			return err
		}
		variables, err = stackVariablesOf(u, source)
		return err
	}); err != nil {
		return nil, err
	}
	var nodeID *int64
	if targetNode != nil {
		nodeID = &targetNode.ID
	}
	template := ""
	if source.Model.Type == "service" {
		template = source.Text("service_type")
	}
	in := nodestack.Input{
		EnvironmentID: environment.ID, ClusterID: cluster.ID, NodeID: nodeID, Compose: compose,
		Name: source.Text("name"), Template: template, Source: gitSource, Spread: false,
		User: nodestack.User{ID: requester, Actor: actor, Sees: seer(actor)},
	}
	// The file in Source was already read at its commit; Create uses it and does not read it again.
	stack, err := nodestack.Create(ctx, s, in)
	if err != nil {
		return nil, err
	}
	// Everything else is written in a short transaction after the create.
	err = s.InTx(ctx, func(tx *apiwrite.Unit) error {
		locked, err := models.Lock[models.NodeStack](tx.Ctx, stack.ID)
		if err != nil || locked == nil {
			return err
		}
		stack = locked
		workloads, err := nodestack.Services(tx.Ctx, stack.ID)
		if err != nil {
			return err
		}
		if err := applyStackVariables(tx, stack, workloads, variables, gitDir); err != nil {
			return err
		}
		for _, workload := range workloads {
			if workload.DomainRoutes != nil || workload.Domains != nil {
				if err := models.Update(tx.Ctx, workload, apiwrite.M("domains", nil, "domain_routes", nil)); err != nil {
					return err
				}
			}
		}
		var placedNode int64
		if len(workloads) > 0 {
			err = tx.Tx.QueryRowContext(tx.Ctx, "SELECT node_id FROM node_workload_nodes WHERE node_workload_id=$1 ORDER BY node_id LIMIT 1", workloads[0].ID).Scan(&placedNode)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		if placedNode != 0 {
			if _, err := tx.Tx.ExecContext(tx.Ctx, "UPDATE node_volumes SET node_id=$1 WHERE node_stack_id=$2 AND node_id IS NULL", placedNode, stack.ID); err != nil {
				return err
			}
			for _, workload := range workloads {
				if _, err := tx.Tx.ExecContext(tx.Ctx, "UPDATE node_volumes SET node_id=$1 WHERE node_workload_id=$2 AND node_id IS NULL", placedNode, workload.ID); err != nil {
					return err
				}
			}
		}
		byService := map[string]*models.NodeWorkload{}
		for _, workload := range workloads {
			if workload.StackService != nil {
				byService[*workload.StackService] = workload
			}
		}
		if err := copyScheduledTasks(tx, source, byService); err != nil {
			return err
		}
		if err := copyTags(tx, source, stack.ID, `App\Models\NodeStack`); err != nil {
			return err
		}
		if err := copyResourceGrants(tx, source.UUID(), stack.UUID, stack.TeamID); err != nil {
			return err
		}
		if _, err := nodenetwork.Queue(tx, cluster.ID); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return stack, err
	}
	fresh, err := models.First[models.NodeStack](s.Context(ctx), "", "id=$1", stack.ID)
	if err != nil {
		return stack, err
	}
	if fresh == nil {
		return stack, nil
	}
	return fresh, nil
}

// sortedMapKeys orders map keys for stable JSON.
func sortedMapKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// seer tells whether the actor can see a resource that already has a domain.
func seer(actor clusternode.Actor) func(domains.Place) (bool, error) {
	if actor == nil {
		return func(domains.Place) (bool, error) { return true, nil }
	}
	return func(place domains.Place) (bool, error) {
		return actor.Allows(clusternode.Read, place.Project, place.Environment, place.Resource), nil
	}
}

// applyStackVariables keeps the values of the v4 variables in the stack and in each service of the
// stack, so copied data keeps its passwords and domains work.
func applyStackVariables(u *apiwrite.Unit, stack *models.NodeStack, workloads []*models.NodeWorkload, existing map[string]string, git *nodestack.Git) error {
	merged := map[string]string{}
	if stack.Variables != nil {
		if raw, err := stack.Variables.Open(u.Crypt); err == nil && raw != "" {
			if decoded, err := apiwrite.Decode([]byte(raw)); err == nil {
				if m, ok := decoded.(*apiwrite.Map); ok {
					for _, key := range m.Keys() {
						merged[key] = apiwrite.String(m.Get(key))
					}
				}
			}
		}
	}
	for key, value := range existing {
		merged[key] = value
	}
	values := apiwrite.M()
	for _, key := range sortedMapKeys(merged) {
		values.Set(key, merged[key])
	}
	if err := models.Update(u.Ctx, stack, apiwrite.M("variables", values)); err != nil {
		return err
	}
	file, err := nodestack.Parse(stack.ComposeRaw)
	if err != nil {
		return err
	}
	services, err := file.Services(merged, git, nil)
	if err != nil {
		return err
	}
	envByService := map[string]map[string]string{}
	for _, service := range services {
		envByService[service.Name] = service.Environment
	}
	for _, workload := range workloads {
		if workload.StackService == nil {
			continue
		}
		env := envByService[*workload.StackService]
		if env == nil {
			continue
		}
		rec, err := models.Record(u.Ctx, workload)
		if err != nil {
			return err
		}
		owner, err := envvars.OwnerOf(u, rec)
		if err != nil {
			return err
		}
		variables, err := owner.List(false)
		if err != nil {
			return err
		}
		for _, variable := range variables {
			value, ok := env[variable.Key]
			if !ok {
				continue
			}
			if err := owner.Update(variable, apiwrite.M("value", value)); err != nil {
				return err
			}
		}
	}
	return nil
}

// mappedStackServices maps the Compose file of a stack with its stored variables.
func mappedStackServices(u *apiwrite.Unit, stack *models.NodeStack) ([]*nodestack.Service, error) {
	file, err := nodestack.Parse(stack.ComposeRaw)
	if err != nil {
		return nil, err
	}
	variables := map[string]string{}
	if stack.Variables != nil {
		raw, err := stack.Variables.Open(u.Crypt)
		if err != nil {
			return nil, err
		}
		if decoded, err := apiwrite.Decode([]byte(raw)); err == nil {
			if m, ok := decoded.(*apiwrite.Map); ok {
				for _, key := range m.Keys() {
					variables[key] = apiwrite.String(m.Get(key))
				}
			}
		}
	}
	var git *nodestack.Git
	if stack.GitRepository != nil && strings.TrimSpace(*stack.GitRepository) != "" {
		base := ""
		if stack.BaseDirectory != nil {
			base = *stack.BaseDirectory
		}
		location := ""
		if stack.ComposeLocation != nil {
			location = *stack.ComposeLocation
		}
		dir := composeDirectory(base, location)
		git = &nodestack.Git{Directory: dir}
	}
	return file.Services(variables, git, nil)
}

func composeDirectory(base, location string) string {
	joined, ok := cleanRepoPath(strings.Trim(base, "/") + "/" + strings.Trim(location, "/"))
	if !ok {
		return ""
	}
	dir := path.Dir(joined)
	if dir == "." || dir == "/" {
		return ""
	}
	return dir
}

// stackRoutesByService gives the v4 domains of each stack service, and for generated v4 domains the generated domain of the cluster.
func stackRoutesByService(u *apiwrite.Unit, source *apiwrite.Record, stack *models.NodeStack) (map[string][]Route, error) {
	server, err := destinationServer(u, source)
	if err != nil {
		return nil, err
	}
	cluster, err := models.First[models.NodeCluster](u.Ctx, "", "id=$1", stack.NodeClusterID)
	if err != nil {
		return nil, err
	}
	members, err := models.List[models.Node](u.Ctx, "id", "node_cluster_id=$1", cluster.ID)
	if err != nil {
		return nil, err
	}
	generatedBase := generatedDomainBase(cluster, members)
	services, err := mappedStackServices(u, stack)
	if err != nil {
		return nil, err
	}
	domains, err := v4StackDomains(u, source)
	if err != nil {
		return nil, err
	}
	routes := map[string][]Route{}
	for _, service := range services {
		entry, ok := domains[service.Name]
		if !ok || strings.TrimSpace(entry.urls) == "" {
			continue
		}
		defaultPort := 80
		if entry.port != nil {
			defaultPort = *entry.port
		} else if len(service.Routes) > 0 && service.Routes[0].Port > 0 {
			defaultPort = int(service.Routes[0].Port)
		} else if port := v4ComposeFirstPort(source, service.Name); port > 0 {
			defaultPort = port
		}
		list := urlRoutes(entry.urls, server, defaultPort, entry.overrides, entry.noindex)
		hadGenerated := false
		for _, raw := range strings.Split(entry.urls, ",") {
			if isGeneratedDomain(server, strings.TrimSpace(raw)) {
				hadGenerated = true
				break
			}
		}
		if hadGenerated && generatedBase != "" {
			for _, route := range service.Routes {
				if !strings.HasSuffix(route.Host, "."+generatedBase) {
					continue
				}
				port := route.Port
				if entry.port != nil {
					port = int64(*entry.port)
				}
				list = append(list, Route{Scheme: route.Scheme, Host: route.Host, Port: port, Path: route.Path, NoIndex: route.NoIndex})
			}
		}
		if len(list) > 0 {
			routes[service.Name] = dedupeRoutes(list)
		}
	}
	return routes, nil
}

type v4DomainEntry struct {
	urls      string
	port      *int
	overrides map[string]any
	noindex   []string
}

func v4StackDomains(u *apiwrite.Unit, source *apiwrite.Record) (map[string]v4DomainEntry, error) {
	out := map[string]v4DomainEntry{}
	if source.Model.Type == "service" {
		rows, err := models.List[models.ServiceApplication](u.Ctx, "id", "service_id=$1 AND deleted_at IS NULL", source.ID())
		if err != nil {
			return nil, err
		}
		var loaded *composestore.Service
		for _, row := range rows {
			urls := ""
			if row.FQDN != nil {
				urls = *row.FQDN
			}
			var port *int
			if loaded == nil {
				loaded, _ = composestore.LoadService(u, source)
			}
			if loaded != nil {
				part := findComposePart(loaded.State.Parts, row.Name)
				if part != nil {
					port = compose.RequiredPort(loaded.State, part)
				}
			}
			out[row.Name] = v4DomainEntry{urls: urls, port: port, overrides: jsonMap(row.DomainPortOverrides), noindex: jsonStrings(row.NoindexDomains)}
		}
		return out, nil
	}
	raw := source.Text("docker_compose_domains")
	if strings.TrimSpace(raw) == "" {
		return out, nil
	}
	decoded, err := apiwrite.Decode([]byte(raw))
	if err != nil {
		return out, nil
	}
	if m, ok := decoded.(*apiwrite.Map); ok {
		for _, service := range m.Keys() {
			value := m.Get(service)
			urls := ""
			switch v := value.(type) {
			case string:
				urls = v
			case *apiwrite.Map:
				urls = apiwrite.String(v.Get("domain"))
			}
			out[service] = v4DomainEntry{urls: urls, overrides: overridesOf(source), noindex: noindexOf(source)}
		}
	}
	return out, nil
}

func findComposePart(parts []*compose.Part, name string) *compose.Part {
	for _, part := range parts {
		if part.Name == name && !part.IsDatabase {
			return part
		}
	}
	return nil
}

func jsonMap(value *models.JSON) map[string]any {
	if value == nil {
		return nil
	}
	return anyMap(value.Decode())
}

func jsonStrings(value *models.JSON) []string {
	if value == nil {
		return nil
	}
	list, _ := value.Decode().([]any)
	out := []string{}
	for _, item := range list {
		out = append(out, apiwrite.String(item))
	}
	return out
}

// v4ComposeFirstPort is firstDockerComposeServicePort(): the first TCP target port of expose or ports.
func v4ComposeFirstPort(source *apiwrite.Record, serviceName string) int {
	if source.Model.Type == "service" {
		return v4ServiceFirstPort(source, serviceName)
	}
	raw := source.Text("docker_compose_raw")
	if strings.TrimSpace(raw) == "" {
		return 0
	}
	document, err := compose.ParseDocument(raw)
	if err != nil {
		return 0
	}
	top, _ := document.(*php.Array)
	if top == nil {
		return 0
	}
	services, _ := top.Get("services").(*php.Array)
	if services == nil {
		return 0
	}
	service, _ := services.Get(serviceName).(*php.Array)
	return firstServicePort(service)
}

func firstServicePort(service *php.Array) int {
	if service == nil {
		return 0
	}
	for _, key := range []string{"expose", "ports"} {
		list := service.Array(key)
		if list == nil {
			continue
		}
		for _, definition := range list.Values() {
			protocol := "tcp"
			port := ""
			if m, ok := definition.(*php.Array); ok {
				if p := php.String(m.Get("protocol")); p != "" {
					protocol = p
				}
				port = php.String(m.Get("target"))
			} else {
				text := php.String(definition)
				if before, after, found := strings.Cut(text, "/"); found {
					text, protocol = before, after
				}
				parts := strings.Split(text, ":")
				port = parts[len(parts)-1]
			}
			if strings.ToLower(protocol) != "tcp" {
				continue
			}
			if n, err := strconv.Atoi(strings.TrimSpace(port)); err == nil && n >= 1 && n <= 65535 {
				return n
			}
		}
	}
	return 0
}

func v4ServiceFirstPort(source *apiwrite.Record, serviceName string) int {
	// A service declares its port in SERVICE_FQDN_<NAME>_<PORT> or in the Compose file of the service.
	raw := source.Text("docker_compose_raw")
	if strings.TrimSpace(raw) != "" {
		if document, err := compose.ParseDocument(raw); err == nil {
			if top, _ := document.(*php.Array); top != nil {
				if services, _ := top.Get("services").(*php.Array); services != nil {
					if service, _ := services.Get(serviceName).(*php.Array); service != nil {
						if env, _ := service.Get("environment").(*php.Array); env != nil {
							for _, key := range env.StringKeys() {
								if match := stackServicePort.FindStringSubmatch(key); match != nil {
									if n, err := strconv.Atoi(match[1]); err == nil {
										return n
									}
								}
							}
						}
						if port := firstServicePort(service); port > 0 {
							return port
						}
					}
				}
			}
		}
	}
	return 0
}

// stackDataPairs gives each volume of the stack and the v4 data that it receives.
func stackDataPairs(u *apiwrite.Unit, source *apiwrite.Record, stack *models.NodeStack) ([]clustermovedata.VolumePair, error) {
	services, err := mappedStackServices(u, stack)
	if err != nil {
		return nil, err
	}
	workloads, err := nodestack.Services(u.Ctx, stack.ID)
	if err != nil {
		return nil, err
	}
	byService := map[string]*models.NodeWorkload{}
	for _, workload := range workloads {
		if workload.StackService != nil {
			byService[*workload.StackService] = workload
		}
	}
	owners, err := stackOwnerRecords(u, source)
	if err != nil {
		return nil, err
	}
	recordSet, err := v4DataRecords(u, owners)
	if err != nil {
		return nil, err
	}
	pairs := []clustermovedata.VolumePair{}
	seen := map[int64]bool{}
	uuid := source.UUID()
	for _, service := range services {
		w := byService[service.Name]
		if w == nil {
			continue
		}
		mounts := []struct {
			volume nodestack.Volume
			shared bool
		}{}
		for _, volume := range service.Volumes {
			mounts = append(mounts, struct {
				volume nodestack.Volume
				shared bool
			}{volume, false})
		}
		for _, volume := range service.Shared {
			mounts = append(mounts, struct {
				volume nodestack.Volume
				shared bool
			}{volume, true})
		}
		for _, mount := range mounts {
			normalized, ok := workload.NormalizeMountPath(mount.volume.Path)
			if !ok {
				continue
			}
			var target *models.NodeVolume
			if mount.shared {
				var volumeID int64
				err := u.Tx.QueryRowContext(u.Ctx, `SELECT v.id FROM node_volume_mounts m JOIN node_volumes v ON v.id=m.node_volume_id
 WHERE m.node_workload_id=$1 AND m.mount_path=$2 LIMIT 1`, w.ID, normalized).Scan(&volumeID)
				if err != nil {
					continue
				}
				target, err = models.First[models.NodeVolume](u.Ctx, "", "id=$1", volumeID)
				if err != nil || target == nil {
					continue
				}
			} else {
				var err error
				target, err = models.First[models.NodeVolume](u.Ctx, "", "node_workload_id=$1 AND mount_path=$2 AND detached_at IS NULL", w.ID, normalized)
				if err != nil || target == nil {
					continue
				}
			}
			if seen[target.ID] {
				continue
			}
			sourceVolume := v4StackSource(source, recordSet, mount.volume.Key, normalized, uuid)
			if sourceVolume == nil {
				continue
			}
			seen[target.ID] = true
			pairs = append(pairs, clustermovedata.VolumePair{Source: *sourceVolume, Volume: target})
		}
	}
	return pairs, nil
}

type v4DataRecordSet struct {
	volumes     []*models.LocalPersistentVolume
	directories []*models.LocalFileVolume
}

func v4DataRecords(u *apiwrite.Unit, owners []*apiwrite.Record) (*v4DataRecordSet, error) {
	set := &v4DataRecordSet{}
	for _, owner := range owners {
		volumes, err := models.List[models.LocalPersistentVolume](u.Ctx, "id", "resource_type=$1 AND resource_id=$2", owner.Model.Class, owner.ID())
		if err != nil {
			return nil, err
		}
		set.volumes = append(set.volumes, volumes...)
		directories, err := models.List[models.LocalFileVolume](u.Ctx, "id", "resource_type=$1 AND resource_id=$2 AND is_directory", owner.Model.Class, owner.ID())
		if err != nil {
			return nil, err
		}
		set.directories = append(set.directories, directories...)
	}
	return set, nil
}

func v4StackSource(source *apiwrite.Record, records *v4DataRecordSet, key, mountPath, uuid string) *clustermovedata.VolumeSource {
	if !strings.HasPrefix(key, "named:") && !strings.HasPrefix(key, "relative:") && !strings.HasPrefix(key, "host:") {
		return nil // An anonymous volume starts empty.
	}
	kind, value, _ := strings.Cut(key, ":")
	if kind == "named" {
		for _, volume := range records.volumes {
			if volume.HostPath != nil && strings.TrimSpace(*volume.HostPath) != "" {
				continue
			}
			if volume.Name == uuid+"_"+value || volume.Name == value {
				return &clustermovedata.VolumeSource{Name: volume.Name, Source: volume.Name, HostPath: false, MountPath: mountPath}
			}
		}
		return nil
	}
	pathValue := ""
	base := "/data/coolify/services/"
	if source.Model.Type == "application" {
		base = "/data/coolify/applications/"
	}
	switch kind {
	case "relative":
		pathValue = base + uuid + "/" + value
	case "host":
		pathValue = value
	}
	known := false
	for _, volume := range records.volumes {
		if volume.HostPath != nil && strings.TrimRight(*volume.HostPath, "/") == strings.TrimRight(pathValue, "/") {
			known = true
			break
		}
	}
	if !known {
		for _, directory := range records.directories {
			if strings.TrimRight(directory.FsPath, "/") == strings.TrimRight(pathValue, "/") {
				known = true
				break
			}
		}
	}
	if !known {
		return nil
	}
	return &clustermovedata.VolumeSource{Name: pathValue, Source: pathValue, HostPath: true, MountPath: mountPath}
}

// stackTakeV4Domains saves the v4 domains of a service or Compose application for Move back, and clears them.
func stackTakeV4Domains(u *apiwrite.Unit, source *apiwrite.Record) (any, error) {
	if source.Model.Type == "service" {
		rows, err := models.List[models.ServiceApplication](u.Ctx, "id", "service_id=$1 AND deleted_at IS NULL AND fqdn IS NOT NULL", source.ID())
		if err != nil {
			return nil, err
		}
		saved := map[string]any{}
		for _, row := range rows {
			if row.FQDN != nil && *row.FQDN != "" {
				saved[strconv.FormatInt(row.ID, 10)] = *row.FQDN
			}
		}
		if _, err := u.Tx.ExecContext(u.Ctx, "UPDATE service_applications SET fqdn=NULL WHERE service_id=$1 AND deleted_at IS NULL", source.ID()); err != nil {
			return nil, err
		}
		return apiwrite.M("service_applications", saved), nil
	}
	value := source.Text("docker_compose_domains")
	if _, err := u.Tx.ExecContext(u.Ctx, "UPDATE applications SET docker_compose_domains=NULL WHERE id=$1", source.ID()); err != nil {
		return nil, err
	}
	return apiwrite.M("docker_compose_domains", value), nil
}

// stackRestoreV4Domains gives the v4 resource its domains back.
func stackRestoreV4Domains(u *apiwrite.Unit, source *apiwrite.Record, saved any) error {
	m := anyMapFromDecoded(saved)
	if source.Model.Type == "service" {
		entries, _ := m["service_applications"]
		for idText, fqdn := range anyMap(entries) {
			id, err := strconv.ParseInt(idText, 10, 64)
			if err != nil {
				continue
			}
			if _, err := u.Tx.ExecContext(u.Ctx, "UPDATE service_applications SET fqdn=$1 WHERE service_id=$2 AND id=$3", apiwrite.String(fqdn), source.ID(), id); err != nil {
				return err
			}
		}
		return nil
	}
	if value, ok := m["docker_compose_domains"]; ok {
		var stored any
		if text := apiwrite.String(value); text != "" {
			stored = text
		}
		_, err := u.Tx.ExecContext(u.Ctx, "UPDATE applications SET docker_compose_domains=$1 WHERE id=$2", stored, source.ID())
		return err
	}
	return nil
}

func anyMapFromDecoded(value any) map[string]any {
	out := anyMap(value)
	if len(out) == 0 {
		if rec, ok := value.(*apiwrite.Map); ok {
			for _, key := range rec.Keys() {
				out[key] = rec.Get(key)
			}
		}
	}
	return out
}

// stackLostSettings lists the lost settings of a service or Compose application.
func stackLostSettings(u *apiwrite.Unit, source *apiwrite.Record) ([]string, error) {
	server, err := destinationServer(u, source)
	if err != nil {
		return nil, err
	}
	table := source.Model.Table
	lost := lostSettingsOf(table, source)
	if source.Model.Type == "service" {
		apps, err := models.List[models.ServiceApplication](u.Ctx, "id", "service_id=$1 AND deleted_at IS NULL", source.ID())
		if err != nil {
			return nil, err
		}
		for _, app := range apps {
			rec, err := models.Record(u.Ctx, app)
			if err != nil {
				return nil, err
			}
			for _, label := range lostSettingsOf("service_applications", rec) {
				lost = append(lost, app.Name+": "+label)
			}
		}
		dbs, err := models.List[models.ServiceDatabase](u.Ctx, "id", "service_id=$1 AND deleted_at IS NULL", source.ID())
		if err != nil {
			return nil, err
		}
		for _, db := range dbs {
			rec, err := models.Record(u.Ctx, db)
			if err != nil {
				return nil, err
			}
			for _, label := range lostSettingsOf("service_databases", rec) {
				lost = append(lost, db.Name+": "+label)
			}
		}
		if len(dbs) > 0 {
			var ids []any
			for _, db := range dbs {
				ids = append(ids, db.ID)
			}
			exists, err := u.Exists("scheduled_database_backups WHERE database_type=$1 AND database_id=ANY($2)", `App\Models\ServiceDatabase`, ids)
			if err != nil {
				return nil, err
			}
			if exists {
				lost = append(lost, "Database backups of the service (set them up again on the cluster)")
			}
		}
	} else {
		settings, err := firstRecord(u, "application_setting", "application_id=$1", source.ID())
		if err != nil {
			return nil, err
		}
		if settings != nil {
			lost = append(lost, lostSettingsOf("application_settings", settings)...)
		}
		if overrides := activeComposeImageOverrides(u, source); len(overrides) > 0 {
			lost = append(lost, "Image overrides of security updates (change the images in the Compose file)")
		}
	}
	domains, err := v4StackDomains(u, source)
	if err != nil {
		return nil, err
	}
	hasGenerated := false
	for _, entry := range domains {
		for _, raw := range strings.Split(entry.urls, ",") {
			if isGeneratedDomain(server, strings.TrimSpace(raw)) {
				hasGenerated = true
				break
			}
		}
	}
	if hasGenerated {
		lost = append(lost, "Generated sslip.io domains of the v4 server (the cluster generates new ones)")
	}
	return unique(lost), nil
}

func activeComposeImageOverrides(u *apiwrite.Unit, source *apiwrite.Record) map[string]any {
	raw := source.Get("docker_compose_image_overrides")
	overrides := anyMap(raw)
	if len(overrides) == 0 {
		return nil
	}
	composeText := source.Text("docker_compose_raw")
	document, err := compose.ParseDocument(composeText)
	if err != nil {
		return overrides
	}
	top, _ := document.(*php.Array)
	if top == nil {
		return overrides
	}
	services, _ := top.Get("services").(*php.Array)
	active := map[string]any{}
	for service, value := range overrides {
		entry := anyMap(value)
		from, _ := entry["from"].(string)
		to, _ := entry["to"].(string)
		if from == "" || to == "" || services == nil {
			continue
		}
		definition, _ := services.Get(service).(*php.Array)
		if definition == nil {
			continue
		}
		image := php.String(definition.Get("image"))
		if strings.TrimSpace(image) == strings.TrimSpace(from) {
			active[service] = map[string]any{"from": from, "to": to}
		}
	}
	return active
}
