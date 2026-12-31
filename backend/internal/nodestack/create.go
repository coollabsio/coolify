package nodestack

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/compose/php"
	"app/internal/domains"
	"app/internal/envvars"
	"app/internal/nodebuild"
	"app/internal/nodenetwork"
	"app/internal/workload"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
)

const maxDescription = 255

// User is the person or token behind a change. Without an Actor, for example after a push, the change is trusted.
type User struct {
	ID    *int64
	Actor clusternode.Actor
	// Sees tells whether the user may see the resource that already has a domain. Nil hides its name.
	Sees func(domains.Place) (bool, error)
}

func (p User) sees(place domains.Place) (bool, error) {
	if p.Sees == nil {
		return false, nil
	}
	return p.Sees(place)
}

// Input is a new stack. The IDs come from rows that the caller loaded with the team of the user.
type Input struct {
	EnvironmentID int64
	ClusterID     int64
	NodeID        *int64 // Nil selects one server for all services.
	Spread        bool   // Selects a server for each service. Services that share a volume stay together.
	Compose       string
	Name          string // Empty takes it from the template or the repository.
	Template      string
	Source        *Source // The Compose file is in a repository.
	User          User
}

// Source is the repository of the Compose file. The caller checked that the user may use it, and read the file at the commit.
type Source struct {
	nodebuild.GitSource
	BaseDirectory, ComposeLocation string
}

func (s *Source) columns() *apiwrite.Map {
	if s == nil {
		return apiwrite.M()
	}
	return apiwrite.M("git_repository", s.Repository, "git_branch", s.Branch, "github_app_id", s.Source.GithubApp, "gitlab_app_id", s.Source.GitlabApp,
		"gitea_app_id", s.Source.GiteaApp, "private_key_id", s.Source.PrivateKey, "base_directory", repositoryPath(s.BaseDirectory),
		"compose_location", "/"+repositoryPath(s.ComposeLocation), "commit_sha", s.Commit, "git_ssh_known_hosts", optional(s.HostKeys))
}

func (s *Source) git() *Git {
	if s == nil {
		return nil
	}
	return &Git{Directory: composeDirectory(s.BaseDirectory, s.ComposeLocation)}
}

func repositoryPath(path string) string {
	clean, _ := cleanPath(path)
	return clean
}

// composeDirectory is the directory of the Compose file in the repository. A build context is relative to it.
func composeDirectory(base, location string) string {
	directory := repositoryPath(base + "/" + location)
	at := strings.LastIndex(directory, "/")
	return directory[:max(at, 0)]
}

// gitOf is nil for a stack without a repository.
func gitOf(stack *models.NodeStack) *Git {
	if text(stack.GitRepository) == "" {
		return nil
	}
	return &Git{Directory: composeDirectory(text(stack.BaseDirectory), text(stack.ComposeLocation))}
}

// Create stores a stack with one stopped application for each service of the Compose file. It runs after Deploy.
//
// The caller checks that the user may create resources in the environment. Errors for the user are a *workload.Refusal.
func Create(ctx context.Context, s *apiwrite.Service, in Input) (*models.NodeStack, error) {
	if in.Spread && in.NodeID != nil {
		return nil, refuse("Select the cluster, not one server, to spread the stack across the cluster.")
	}
	name := cmp.Or(strings.TrimSpace(in.Name), in.Template, in.Source.name(), "stack")
	if len([]rune(name)) > 255 {
		return nil, refuse("The name can have at most 255 characters.")
	}
	file, err := Parse(in.Compose)
	if err != nil {
		return nil, err
	}
	var cluster *models.NodeCluster
	var members []*models.Node
	if err := s.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		if cluster, _, err = workload.Target(u.Ctx, in.ClusterID, in.EnvironmentID); err != nil {
			return err
		}
		if members, err = membersOf(u.Ctx, cluster.ID); err != nil {
			return err
		}
		return file.check(u, "This stack", members, in.Source.git(), in.User.ID, cluster.TeamID)
	}); err != nil {
		return nil, err
	}
	architectures, err := file.architectures(ctx, s, nil, in.Source.git(), cluster.ID)
	if err != nil {
		return nil, err
	}
	workload.RefreshNodes(ctx, s, cluster, members)

	var stack *models.NodeStack
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		return workload.LockDomains(u, func() (err error) {
			stack, err = create(u, in, file, name, architectures)
			return err
		})
	})
	if err != nil {
		return nil, err
	}
	return stack, nil
}

func (s *Source) name() string {
	if s == nil {
		return ""
	}
	return nodebuild.DefaultName(s.Repository)
}

func create(u *apiwrite.Unit, in Input, file *File, name string, architectures map[string][]string) (*models.NodeStack, error) {
	cluster, environment, err := workload.Target(u.Ctx, in.ClusterID, in.EnvironmentID)
	if err != nil {
		return nil, err
	}
	if cluster, err = models.Lock[models.NodeCluster](u.Ctx, cluster.ID); err != nil {
		return nil, err
	}
	label, err := uniqueLabel(u.Ctx, cluster.ID, name)
	if err != nil {
		return nil, err
	}
	columns := in.Source.columns()
	for key, value := range map[string]any{"team_id": cluster.TeamID, "project_id": environment.ProjectID, "environment_id": environment.ID,
		"node_cluster_id": cluster.ID, "name": name, "dns_label": label, "template": optional(in.Template), "compose_raw": in.Compose,
		"compose_mapping_version": int64(mappingVersion), "variables": apiwrite.M()} {
		columns.Set(key, value)
	}
	if err := file.store(columns); err != nil {
		return nil, err
	}
	stack, err := models.Create[models.NodeStack](u.Ctx, columns)
	if err != nil {
		return nil, err
	}
	variables, err := generate(u, cluster, stack, file, nil)
	if err != nil {
		return nil, err
	}
	if err := models.Update(u.Ctx, stack, apiwrite.M("variables", stringMap(variables))); err != nil {
		return nil, err
	}
	services, err := file.Services(variables, in.Source.git(), nil)
	if err != nil {
		return nil, err
	}
	if err := checkPorts(u, cluster, "This stack", services, nil, in.User.Actor); err != nil {
		return nil, err
	}

	created := map[string]*models.NodeWorkload{}
	units := [][]*Service{services}
	if in.Spread {
		units = placementUnits(services)
	}
	for _, unit := range units {
		common, err := commonArchitectures(unit, architectures)
		if err != nil {
			return nil, err
		}
		node, err := workload.SelectNode(u, cluster, in.NodeID, in.User.Actor, common)
		if err != nil {
			if refusal, ok := refused(err); ok && in.Spread {
				if len(unit) > 1 {
					refusal.Message = "The services " + names(unit) + " share a volume and must run on one server, but no server can take them. " + refusal.Message
				} else {
					refusal.Message = "No server can take the service " + names(unit) + ". " + refusal.Message
				}
			}
			return nil, err
		}
		for _, service := range unit {
			if created[service.Name], err = createService(u, stack, cluster, node, service, in.User); err != nil {
				return nil, explain(service.Name, err)
			}
		}
	}
	if err := mountShared(u, stack, services, created, map[string]int64{}); err != nil {
		return nil, err
	}
	return stack, queueNetwork(u, cluster.ID, slices.ContainsFunc(services, func(s *Service) bool { return len(s.Ports) > 0 }))
}

func queueNetwork(u *apiwrite.Unit, cluster int64, ports bool) error {
	if ports {
		return workload.QueueCluster(u, cluster)
	}
	_, err := nodenetwork.Queue(u, cluster)
	return err
}

func membersOf(ctx context.Context, cluster int64) ([]*models.Node, error) {
	return models.List[models.Node](ctx, "id", "node_cluster_id=$1", cluster)
}

// check refuses a file that cannot run in the cluster or that the user may not use. subject starts the text of the error.
func (f *File) check(u *apiwrite.Unit, subject string, members []*models.Node, git *Git, user *int64, team int64) error {
	supports := func(capability string) bool { return nodenetwork.Supported(members, capability) }
	features := Features{
		UnderscoreNames: nodenetwork.SupportsUnderscoreNames(members), PublishedPorts: supports(protocol.CapabilityFirewallPublishedPorts),
		ContainerSocket: supports(protocol.CapabilityWorkloadContainerSocket), User: supports(protocol.CapabilityWorkloadUser),
		RuntimeOptions: supports(protocol.CapabilityWorkloadRuntimeOptions), RuntimeOptionsV2: supports(protocol.CapabilityWorkloadRuntimeOptionsV2),
	}
	if reason := f.Unavailable(features, git); reason != "" {
		return refuse("%s is not available on Nodes. %s", subject, reason)
	}
	if err := f.mayUse(u, user, team); err != nil {
		return err
	}
	if cycle := f.cycle(); cycle != nil {
		return refuse("The services %s depend on each other in a cycle.", strings.Join(cycle, " -> "))
	}
	// The generated values do not matter for these checks.
	services, err := f.Services(f.Variables(nil, "stack", DomainBase{"http", "example.com"}), git, nil)
	if err != nil {
		return err
	}
	for _, service := range services {
		if service.Replicas > 1 {
			return refuse("The service %s wants %d replicas (deploy.replicas). This version of Coolify cannot run more than one replica in a cluster yet.", service.Name, service.Replicas)
		}
		seen := map[string]string{}
		for _, volume := range service.Shared {
			if other, twice := seen[volume.Key]; twice {
				return refuse("The service %s mounts the shared volume %s at two paths: %s and %s. Mount it at one path.", service.Name, volume.Name, other, volume.Path)
			}
			seen[volume.Key] = volume.Path
		}
	}
	return nil
}

// mayUse refuses a user who is not an admin of the team when a service gets control of its server.
func (f *File) mayUse(u *apiwrite.Unit, user *int64, team int64) error {
	reason := f.AdminOnly()
	if reason == "" {
		return nil
	}
	if admin, err := workload.IsAdmin(u, user, team); err != nil || admin {
		return err
	}
	return &workload.Refusal{Message: reason, Denied: true}
}

// architectures gives the CPU architectures of the images of the services, except those in known, and with the key "" those of the
// builders. Call it without an open transaction.
func (f *File) architectures(ctx context.Context, s *apiwrite.Service, known map[string]bool, git *Git, cluster int64) (map[string][]string, error) {
	services, err := f.Services(f.Variables(nil, "stack", DomainBase{"http", "example.com"}), git, nil)
	if err != nil {
		return nil, err
	}
	var images []string
	builds := false
	for _, service := range services {
		if known[service.Name] {
			continue
		}
		if service.Build != nil {
			builds = true
		} else if !slices.Contains(images, service.Image) {
			images = append(images, service.Image)
		}
	}
	found, err := workload.Architectures(ctx, s, images)
	if err != nil {
		return nil, err
	}
	if builds {
		if found[""], err = nodebuild.BuilderArchitectures(s.Context(ctx), cluster); err != nil {
			return nil, err
		}
	}
	return found, nil
}

// commonArchitectures are the CPU architectures that every service can run on. Nil means that none is known.
func commonArchitectures(services []*Service, known map[string][]string) ([]string, error) {
	var common []string
	for _, service := range services {
		own := known[service.Image]
		switch {
		case len(own) == 0:
		case common == nil:
			common = slices.Clone(own)
		default:
			if common = slices.DeleteFunc(common, func(name string) bool { return !slices.Contains(own, name) }); len(common) == 0 {
				return nil, refuse("The images of the services %s have no CPU architecture in common, so they cannot run on one server.", names(services))
			}
		}
	}
	return common, nil
}

// placementUnits are the services that must run on one server: those that share a volume, also through another service.
func placementUnits(services []*Service) [][]*Service {
	var units [][]*Service
	for _, service := range services {
		unit := []*Service{service}
		var others [][]*Service
		for _, other := range units {
			if slices.ContainsFunc(other, service.sharesWith) {
				unit = append(slices.Clone(other), unit...)
			} else {
				others = append(others, other)
			}
		}
		units = append(others, unit)
	}
	return units
}

func (s *Service) sharesWith(other *Service) bool {
	return slices.ContainsFunc(s.Shared, func(a Volume) bool {
		return slices.ContainsFunc(other.Shared, func(b Volume) bool { return a.Key == b.Key })
	})
}

func names(services []*Service) string {
	list := make([]string, len(services))
	for i, service := range services {
		list[i] = service.Name
	}
	return strings.Join(list, ", ")
}

// checkPorts refuses ports that the services cannot publish. replaced are the workloads whose ports the lists replace.
func checkPorts(u *apiwrite.Unit, cluster *models.NodeCluster, subject string, services []*Service, replaced []int64, actor clusternode.Actor) error {
	var ports []workload.ServicePorts
	for _, service := range services {
		if len(service.Ports) > 0 {
			ports = append(ports, workload.ServicePorts{Service: service.Name, Ports: service.Ports})
		}
	}
	if len(ports) == 0 {
		return nil
	}
	conflict, err := workload.PortConflict(u, cluster, ports, replaced)
	if err != nil {
		return err
	}
	if conflict != "" {
		return refuse("%s is not available on Nodes. %s", subject, conflict)
	}
	return workload.MayOpenPorts(u, cluster, actor)
}

// generate gives the SERVICE_* values of the stack. The existing ones stay.
func generate(u *apiwrite.Unit, cluster *models.NodeCluster, stack *models.NodeStack, file *File, existing map[string]string) (map[string]string, error) {
	members, err := membersOf(u.Ctx, cluster.ID)
	if err != nil {
		return nil, err
	}
	scheme, host := nodenetwork.GeneratedDomain(cluster, members)
	if host == "" && file.UsesDomains() {
		return nil, refuse("Turn on ingress for a server of the cluster to generate the domains of this stack.")
	}
	return file.Variables(existing, stack.UUID, DomainBase{scheme, host}), nil
}

func stored(u *apiwrite.Unit, stack *models.NodeStack) (map[string]string, error) {
	raw, err := stack.Variables.Open(u.Crypt)
	if err != nil || raw == "" {
		return map[string]string{}, err
	}
	decoded, err := apiwrite.Decode([]byte(raw))
	values := map[string]string{}
	if list, ok := decoded.(*apiwrite.Map); ok && list != nil {
		for _, key := range list.Keys() {
			values[key] = apiwrite.String(list.Get(key))
		}
	}
	return values, err
}

func stringMap(values map[string]string) *apiwrite.Map {
	out := apiwrite.M()
	for _, key := range sortedKeys(values) {
		out.Set(key, values[key])
	}
	return out
}

func sortedKeys[T any](values map[string]T) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

// store sets the column compose_parsed, which only the PHP version reads.
func (f *File) store(columns *apiwrite.Map) error {
	services := php.NewArray()
	for _, service := range f.services {
		services.Set(service.name, service.Array)
	}
	parsed := php.NewArray()
	parsed.Set("services", services)
	value, err := apiwrite.Decode([]byte(php.EncodeJSON(parsed)))
	columns.Set("compose_parsed", value)
	return err
}

// variable is an environment variable that the Compose file sets.
type variable struct {
	Value          string
	Runtime, Build bool
}

func (v variable) columns() *apiwrite.Map {
	return apiwrite.M("value", v.Value, "is_runtime", v.Runtime, "is_buildtime", v.Build)
}

func (s *Service) variables() map[string]variable {
	list := map[string]variable{}
	if s.Build != nil {
		for key, value := range s.Build.Args {
			list[key] = variable{Value: value, Build: true}
		}
	}
	for key, value := range s.Environment {
		list[key] = variable{Value: value, Runtime: true, Build: list[key].Build}
	}
	return list
}

func (s *Service) description() any {
	var unique []string
	for _, note := range s.Notes {
		if !slices.Contains(unique, note) {
			unique = append(unique, note)
		}
	}
	return optional(clusternode.Limit(strings.Join(unique, " "), maxDescription))
}

// buildColumns are the columns of the build of the service in the repository of the stack.
func (s *Service) buildColumns() *apiwrite.Map {
	return apiwrite.M("base_directory", optional(s.Build.Context), "dockerfile_location", s.Build.Dockerfile, "build_target", optional(s.Build.Target))
}

var sourceColumns = []string{"git_repository", "git_branch", "github_app_id", "gitlab_app_id", "gitea_app_id", "private_key_id", "git_ssh_known_hosts"}

// sourceOf are the source columns of a service that the cluster builds.
func sourceOf(stack *models.NodeStack, service *Service) *apiwrite.Map {
	columns := service.buildColumns()
	for column, value := range map[string]any{"source_type": nodebuild.Dockerfile, "git_repository": stack.GitRepository, "git_branch": stack.GitBranch,
		"github_app_id": stack.GitHubAppID, "gitlab_app_id": stack.GitLabAppID, "gitea_app_id": stack.GiteaAppID, "private_key_id": stack.PrivateKeyID, "git_ssh_known_hosts": stack.GitSSHKnownHosts} {
		columns.Set(column, value)
	}
	return columns
}

func createService(u *apiwrite.Unit, stack *models.NodeStack, cluster *models.NodeCluster, node *models.Node, service *Service, user User) (*models.NodeWorkload, error) {
	columns := apiwrite.M("source_type", "image")
	if service.Build != nil {
		columns = sourceOf(stack, service)
	}
	for column, value := range map[string]any{"team_id": stack.TeamID, "project_id": stack.ProjectID, "node_stack_id": stack.ID, "stack_service": service.Name,
		"stack_health_check": orNil(service.HealthCheck), "description": service.description()} {
		columns.Set(column, value)
	}
	created, err := workload.CreateService(u, *stack.EnvironmentID, clusternode.Limit(stack.Name, 100)+"-"+service.Name, service.Image, columns, service.Configuration())
	if err != nil {
		return nil, err
	}
	owner, err := workload.Variables(u, created)
	if err != nil {
		return nil, err
	}
	variables := service.variables()
	for _, key := range sortedKeys(variables) {
		if err := createVariable(owner, key, variables[key]); err != nil {
			return nil, err
		}
	}
	paths := map[string]bool{} // A volume of the stack takes its path first.
	for _, volume := range service.Shared {
		paths[volume.Path] = true
	}
	for _, volume := range service.Volumes {
		if paths[volume.Path] {
			continue
		}
		paths[volume.Path] = true
		if _, err := workload.CreateVolume(u, created.ID, volume.Name, volume.Path); err != nil {
			return nil, err
		}
	}
	if len(service.Routes) > 0 {
		if err := workload.SetDomains(u, created, service.Routes, user.sees); err != nil {
			return nil, err
		}
	}
	if err := workload.ReplacePorts(u, cluster.ID, created.ID, service.Ports); err != nil {
		return nil, err
	}
	return created, workload.Place(u, cluster.ID, created.ID, node)
}

func createVariable(owner *envvars.Owner, key string, value variable) error {
	columns := value.columns()
	columns.Set("key", key)
	columns.Set("is_literal", true)
	columns.Set("is_preview", false)
	_, err := owner.Create(columns)
	return err
}

// mountShared mounts the volumes of the stack. volumes has the existing ones by key. A new one gets its server at its first deployment.
func mountShared(u *apiwrite.Unit, stack *models.NodeStack, services []*Service, workloads map[string]*models.NodeWorkload, volumes map[string]int64) error {
	used, err := models.Pluck[models.NodeVolume, string](u.Ctx, "name", "id", "node_stack_id=$1", stack.ID)
	if err != nil {
		return err
	}
	for _, service := range services {
		for _, mount := range service.Shared {
			if volumes[mount.Key] == 0 {
				name := mount.Name
				for suffix := 2; slices.Contains(used, name); suffix++ {
					name = fmt.Sprintf("%s-%d", mount.Name, suffix)
				}
				used = append(used, name)
				volume, err := models.Create[models.NodeVolume](u.Ctx, apiwrite.M("team_id", stack.TeamID, "node_stack_id", stack.ID, "name", name))
				if err != nil {
					return err
				}
				volumes[mount.Key] = volume.ID
			}
			id := workloads[service.Name].ID
			exists, err := models.Exists[models.NodeVolumeMount](u.Ctx, "node_volume_id=$1 AND node_workload_id=$2", volumes[mount.Key], id)
			if err != nil {
				return err
			}
			if exists {
				continue
			}
			if _, err := models.Create[models.NodeVolumeMount](u.Ctx, apiwrite.M("node_volume_id", volumes[mount.Key], "node_workload_id", id,
				"mount_path", mount.Path, "read_only", mount.ReadOnly)); err != nil {
				return err
			}
		}
	}
	return nil
}
