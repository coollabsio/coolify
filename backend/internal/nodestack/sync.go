package nodestack

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/envvars"
	"app/internal/handoff"
	"app/internal/nodebuild"
	"app/internal/nodenetwork"
	"app/internal/workload"
	"app/models"
)

func init() { workload.OnStackDomains = domainsChanged }

// Changes tells what a new Compose file changed.
type Changes struct {
	Commit                  string
	Added, Changed, Removed []string
	KeptVolumes             []string // "<service>: <path>" of the volumes that left the file. Their data stays.
}

// Columns is the stored and shown form.
func (c *Changes) Columns(u *apiwrite.Unit) *apiwrite.Map {
	return apiwrite.M("commit_sha", optional(c.Commit), "synced_at", u.Now().UTC().Format("2006-01-02T15:04:05+00:00"), "added", list(c.Added), "changed", list(c.Changed),
		"removed", list(c.Removed), "kept_volumes", list(c.KeptVolumes))
}

func list(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

// Edit gives a stack without a repository a new Compose file. The next deployment starts the changed services. The result is nil when the
// file is the same.
//
// The caller loads the stack with the team of the user and checks clusternode.AllowsStack with the level Write. It calls this without an
// open transaction. Errors for the user are a *workload.Refusal.
func Edit(ctx context.Context, s *apiwrite.Service, id int64, source string, user User) (*Changes, error) {
	return sync(ctx, s, id, source, "", user)
}

// sync makes the services match a new Compose file. The three-way rule decides each value: a value that is still the one of the previous
// file gets the new one, and a value that the user changed stays.
func sync(ctx context.Context, s *apiwrite.Service, id int64, source, commit string, user User) (*Changes, error) {
	subject := "The new Compose file"
	if commit != "" {
		subject = "The Compose file at " + commit[:min(len(commit), 7)]
	}
	file, err := Parse(source)
	if err != nil {
		return nil, err
	}
	var stack *models.NodeStack
	var cluster *models.NodeCluster
	var members []*models.Node
	same, existing := false, map[string]bool{}
	if err := s.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		if stack, err = models.First[models.NodeStack](u.Ctx, "", "id=$1", id); err != nil {
			return err
		}
		if stack == nil {
			return errGone
		}
		if commit == "" && gitOf(stack) != nil {
			return refuse("This stack reads its Compose file from Git at each deploy. Change the file in the repository.")
		}
		if cluster, err = models.First[models.NodeCluster](u.Ctx, "", "id=$1", stack.NodeClusterID); err != nil || cluster == nil {
			return err
		}
		services, err := Services(u.Ctx, id)
		if err != nil {
			return err
		}
		for _, service := range services {
			existing[*service.StackService] = true
		}
		same = source == stack.ComposeRaw && stack.ComposeMappingVersion != nil && *stack.ComposeMappingVersion >= mappingVersion && file.has(existing)
		if same {
			return nil
		}
		if members, err = membersOf(u.Ctx, cluster.ID); err != nil {
			return err
		}
		return file.check(u, subject, members, gitOf(stack), user.ID, stack.TeamID)
	}); err != nil || same {
		return nil, err
	}
	architectures, err := file.architectures(ctx, s, existing, gitOf(stack), cluster.ID)
	if err != nil {
		return nil, err
	}
	if !file.has(existing) {
		workload.RefreshNodes(ctx, s, cluster, members)
	}
	var changes *Changes
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		return workload.LockDomains(u, func() (err error) {
			changes, err = (&change{Unit: u, user: user, subject: subject}).run(id, source, commit, file, architectures)
			return err
		})
	})
	return changes, err
}

// has tells whether each service that runs exists.
func (f *File) has(existing map[string]bool) bool {
	return !slices.ContainsFunc(f.running(), func(d definition) bool { return !existing[d.name] })
}

// change is the work on one stack in the transaction with its locks.
type change struct {
	*apiwrite.Unit
	user    User
	subject string
	stack   *models.NodeStack
	cluster *models.NodeCluster

	workloads      []*models.NodeWorkload
	by             map[string]*models.NodeWorkload
	previous, next map[string]*Service
	services       []*Service // next in the order of the file.
	routes         map[string][]nodenetwork.Route
	kept           []string
}

func (c *change) load(id int64) (err error) {
	found, err := models.First[models.NodeStack](c.Ctx, "", "id=$1", id)
	if err != nil {
		return err
	}
	if found == nil {
		return errGone
	}
	if c.cluster, err = models.Lock[models.NodeCluster](c.Ctx, found.NodeClusterID); err != nil {
		return err
	}
	if c.stack, err = models.Lock[models.NodeStack](c.Ctx, id); err != nil {
		return err
	}
	if c.stack == nil {
		return errGone
	}
	return nil
}

func (c *change) lockServices() (err error) {
	if c.workloads, err = Services(c.Ctx, c.stack.ID); err != nil {
		return err
	}
	c.by = map[string]*models.NodeWorkload{}
	for i, w := range c.workloads {
		if c.workloads[i], err = models.Lock[models.NodeWorkload](c.Ctx, w.ID); err != nil {
			return err
		}
		if c.workloads[i] != nil {
			c.by[*w.StackService] = c.workloads[i]
		}
	}
	c.workloads = slices.DeleteFunc(c.workloads, func(w *models.NodeWorkload) bool { return w == nil })
	return nil
}

// mapFiles maps the stored file and the new one. A volume whose data is in a volume of the stack stays there, also when only one service
// still mounts it.
func (c *change) mapFiles(before, after *File, old, values map[string]string) error {
	git := gitOf(c.stack)
	type mount struct {
		Service string `db:"stack_service"`
		Path    string `db:"mount_path"`
	}
	rows, err := models.Select[mount](c.Ctx, `SELECT w.stack_service, m.mount_path FROM node_volume_mounts m JOIN node_volumes v ON v.id=m.node_volume_id
 JOIN node_workloads w ON w.id=m.node_workload_id WHERE v.node_stack_id=$1 AND w.stack_service IS NOT NULL`, c.stack.ID)
	if err != nil {
		return err
	}
	mounted, shared := map[mount]bool{}, map[string]bool{}
	for _, row := range rows {
		mounted[*row] = true
	}
	for _, side := range []struct {
		file   *File
		values map[string]string
	}{{before, old}, {after, values}} {
		services, err := side.file.Services(side.values, git, nil)
		if err != nil {
			return err
		}
		for _, service := range services {
			for _, volume := range slices.Concat(service.Volumes, service.Shared) {
				if mounted[mount{service.Name, volume.Path}] {
					shared[volume.Key] = true
				}
			}
		}
	}
	previous, err := before.Services(old, git, shared)
	if err != nil {
		return err
	}
	if c.services, err = after.Services(values, git, shared); err != nil {
		return err
	}
	c.previous, c.next = byName(previous), byName(c.services)
	return nil
}

func byName(services []*Service) map[string]*Service {
	list := map[string]*Service{}
	for _, service := range services {
		list[service.Name] = service
	}
	return list
}

func (c *change) run(id int64, source, commit string, file *File, architectures map[string][]string) (*Changes, error) {
	if err := c.load(id); err != nil {
		return nil, err
	}
	old, err := stored(c.Unit, c.stack)
	if err != nil {
		return nil, err
	}
	values, err := generate(c.Unit, c.cluster, c.stack, file, old)
	if err != nil {
		return nil, err
	}
	before, err := Parse(c.stack.ComposeRaw)
	if err != nil {
		return nil, err
	}
	if err := c.lockNodes(); err != nil {
		return nil, err
	}
	if err := c.lockServices(); err != nil {
		return nil, err
	}
	if err := c.mapFiles(before, file, old, values); err != nil {
		return nil, err
	}
	changes := &Changes{Commit: commit}
	ports, portsChanged, err := c.ports()
	if err != nil {
		return nil, err
	}

	for _, w := range c.workloads {
		name := *w.StackService
		if c.next[name] != nil {
			continue
		}
		volumes, err := models.Exists[models.NodeVolume](c.Ctx, "node_workload_id=$1", w.ID)
		if err != nil {
			return nil, err
		}
		if volumes {
			return nil, refuse("The service %s is not in the Compose file any more. It has volumes; delete it on its page to delete its data, or add it back.", name)
		}
		changes.Removed = append(changes.Removed, name)
		c.Dispatch(deleteService(w.ID, c.user.ID))
	}

	touched := map[string]bool{}
	c.routes = map[string][]nodenetwork.Route{}
	for _, service := range c.services {
		w := c.by[service.Name]
		if w == nil {
			changes.Added = append(changes.Added, service.Name)
			continue
		}
		if touched[service.Name], err = c.update(w, c.previous[service.Name], service); err != nil {
			return nil, explain(service.Name, err)
		}
	}
	if err := c.saveRoutes(); err != nil {
		return nil, err
	}
	volumes, err := c.sharedVolumes(touched)
	if err != nil {
		return nil, err
	}
	if err := c.add(architectures, volumes); err != nil {
		return nil, err
	}
	if err := mountShared(c.Unit, c.stack, c.services, c.by, volumes); err != nil {
		return nil, err
	}
	if err := c.oneNodePerVolume(); err != nil {
		return nil, err
	}
	// First every port of the stack that changes becomes free, so that two services can swap theirs.
	for _, w := range c.workloads {
		if _, changed := ports[*w.StackService]; changed {
			if err := workload.ReplacePorts(c.Unit, c.cluster.ID, w.ID, nil); err != nil {
				return nil, err
			}
		}
	}
	for _, w := range c.workloads {
		name := *w.StackService
		if list, changed := ports[name]; changed {
			touched[name] = true
			if err := workload.ReplacePorts(c.Unit, c.cluster.ID, w.ID, list); err != nil {
				return nil, err
			}
		}
	}
	for _, service := range c.services {
		if touched[service.Name] {
			changes.Changed = append(changes.Changed, service.Name)
		}
	}
	changes.KeptVolumes = c.kept

	columns := apiwrite.M("compose_raw", source, "compose_mapping_version", int64(mappingVersion), "variables", stringMap(values), "compose_changes", changes.Columns(c.Unit))
	if err := file.store(columns); err != nil {
		return nil, err
	}
	if err := models.Update(c.Ctx, c.stack, columns); err != nil {
		return nil, err
	}
	return changes, queueNetwork(c.Unit, c.cluster.ID, portsChanged)
}

func deleteService(id int64, requester *int64) handoff.Job {
	args := handoff.Args{"workloadId": id, "leftStack": true}
	if requester != nil {
		args["requestedById"] = *requester
	}
	return handoff.Job{Class: `App\Jobs\DeleteNodeWorkloadJob`, Args: args}
}

// lockNodes locks the servers before the services, in the order of every other writer.
func (c *change) lockNodes() error {
	members, err := membersOf(c.Ctx, c.cluster.ID)
	for _, node := range members {
		if _, err := models.Lock[models.Node](c.Ctx, node.ID); err != nil {
			return err
		}
	}
	return err
}

// ports gives the new list of each existing service whose ports change, also of a removed one. It refuses ports that are not free.
func (c *change) ports() (changed map[string][]workload.PortSpec, any bool, err error) {
	changed = map[string][]workload.PortSpec{}
	var ids []int64
	var final []*Service
	opened := false
	for _, w := range c.workloads {
		name := *w.StackService
		ids = append(ids, w.ID)
		current, err := workload.Ports(c.Ctx, w.ID)
		if err != nil {
			return nil, false, err
		}
		next := c.next[name]
		if next == nil {
			if len(current) > 0 {
				changed[name] = nil
			}
			continue
		}
		// The whole list is one value: a user who changed one port keeps the whole list.
		wanted := next.Ports
		if previous := c.previous[name]; previous != nil && !samePorts(current, previous.Ports) {
			wanted = current
		}
		if !samePorts(wanted, current) {
			changed[name] = wanted
			opened = opened || len(wanted) > 0
		}
		final = append(final, &Service{Name: name, Ports: wanted})
	}
	any = len(changed) > 0
	for _, service := range c.services {
		if c.by[service.Name] == nil && len(service.Ports) > 0 {
			final = append(final, service)
			any, opened = true, true
		}
	}
	actor := c.user.Actor
	if !opened {
		actor = nil // The user opens nothing new.
	}
	return changed, any, checkPorts(c.Unit, c.cluster, c.subject, final, ids, actor)
}

func samePorts(a, b []workload.PortSpec) bool {
	keys := func(ports []workload.PortSpec) []string {
		list := make([]string, len(ports))
		for i, port := range ports {
			list[i] = fmt.Sprint(port.Protocol, port.Host, ":", port.Container, port.Sources)
		}
		slices.Sort(list)
		return list
	}
	return slices.Equal(keys(a), keys(b))
}

// take is the three-way rule.
func take[T any](current, previous, next T) T {
	if same(current, previous) {
		return next
	}
	return current
}

// same compares the JSON of two values with the keys in any order. Nothing, an empty list and an empty map are equal.
func same(a, b any) bool { return canonical(a) == canonical(b) }

func canonical(value any) string {
	raw, err := apiwrite.Encode(value)
	if err != nil {
		return fmt.Sprintf("%#v", value)
	}
	var decoded any
	if json.Unmarshal(raw, &decoded) == nil {
		raw, _ = json.Marshal(decoded) // It sorts the keys.
	}
	switch text := string(raw); text {
	case "[]", "{}":
		return "null"
	default:
		return text
	}
}

// revisionKeys are the settings of a revision that the file gives. A user can change them, except the runtime options.
var revisionKeys = []string{"command", "restart_policy", "files", "container_socket_paths", "user", "resources", "runtime_options"}

// update changes a service. previous is nil when the stored file did not have it; then every value of the new file is taken. The routes
// wait in c.routes for saveRoutes.
func (c *change) update(w *models.NodeWorkload, previous, next *Service) (changed bool, err error) {
	if previous == nil {
		previous = next
	}
	first := c.previous[next.Name] == nil
	pick := func(current, before, after any) any {
		if first {
			return after
		}
		return take(current, before, after)
	}
	if changed, err = c.updateVariables(w, previous, next, first); err != nil {
		return false, err
	}

	latest, configuration, err := workload.Revision(c.Unit, w.ID)
	if err != nil {
		return false, err
	}
	built := nodebuild.Builds(w)
	if latest == nil { // A service from PHP before its first build.
		if _, err := workload.FirstRevision(c.Unit, w.ID, next.Image, next.Configuration()); err != nil {
			return false, err
		}
		changed = true
	} else {
		before, after, wanted := previous.Configuration(), next.Configuration(), apiwrite.M()
		for _, key := range configuration.Keys() {
			wanted.Set(key, configuration.Get(key))
		}
		for _, key := range revisionKeys {
			value := after.Get(key)
			if key != "runtime_options" {
				value = pick(configuration.Get(key), before.Get(key), value)
			}
			if value == nil {
				wanted.Delete(key)
			} else {
				wanted.Set(key, value)
			}
		}
		image := text(latest.Image)
		switch {
		case next.Build != nil: // The image stays until the next build.
		case built || first || previous.Image == "":
			image = next.Image
		default:
			image = take(image, previous.Image, next.Image)
		}
		if image != text(latest.Image) || !same(wanted, configuration) {
			if err := workload.Revise(c.Unit, latest, image, wanted); err != nil {
				return false, err
			}
			changed = true
		}
	}

	current, columns := current(w), apiwrite.M("stack_health_check", orNil(next.HealthCheck))
	columns.Set("replicas", pick(current.Get("replicas"), max(1, previous.Replicas), max(1, next.Replicas)))
	columns.Set("description", pick(current.Get("description"), previous.description(), next.description()))
	switch {
	case next.Build != nil && !built:
		source := sourceOf(c.stack, next)
		for _, column := range source.Keys() {
			columns.Set(column, source.Get(column))
		}
	case next.Build == nil && built:
		columns.Set("source_type", "image")
		for _, column := range append(slices.Clone(sourceColumns), "base_directory", "dockerfile_location", "build_target") {
			columns.Set(column, nil)
		}
	case next.Build != nil:
		after := next.buildColumns()
		for _, column := range after.Keys() {
			value := after.Get(column)
			if previous.Build != nil {
				value = pick(current.Get(column), previous.buildColumns().Get(column), value)
			}
			columns.Set(column, value)
		}
	}
	for _, column := range columns.Keys() {
		if known := slices.Contains(current.Keys(), column); known && same(current.Get(column), columns.Get(column)) {
			columns.Delete(column)
		}
	}
	if columns.Len() > 0 {
		if err := models.Update(c.Ctx, w, columns); err != nil {
			return false, err
		}
		changed = true
	}

	if routes := nodenetwork.Routes(w); (first || slices.Equal(routes, previous.Routes)) && !slices.Equal(routes, next.Routes) {
		c.routes[next.Name] = next.Routes
		changed = true
	}
	added, err := c.updateVolumes(w, previous, next, first)
	return changed || added, err
}

// current has the columns that the file can change, except those of the source.
func current(w *models.NodeWorkload) *apiwrite.Map {
	var health any
	if w.StackHealthCheck != nil {
		health = w.StackHealthCheck.Decode()
	}
	return apiwrite.M("stack_health_check", health, "description", w.Description, "replicas", w.Replicas, "base_directory", w.BaseDirectory,
		"dockerfile_location", w.DockerfileLocation, "build_target", w.BuildTarget)
}

// updateVariables uses the three-way rule for the value and for each flag. A variable that the user added or deleted stays that way.
func (c *change) updateVariables(w *models.NodeWorkload, previous, next *Service, first bool) (changed bool, err error) {
	owner, err := workload.Variables(c.Unit, w)
	if err != nil {
		return false, err
	}
	rows, err := owner.List(false)
	if err != nil {
		return false, err
	}
	type existing struct {
		variable
		row *models.EnvironmentVariable
	}
	now := map[string]existing{}
	for _, row := range rows {
		value, err := envvars.Value(c.Unit, row)
		if err != nil {
			return false, err
		}
		now[row.Key] = existing{variable{text(value), row.IsRuntime, row.IsBuildtime}, row}
	}
	before, after := previous.variables(), next.variables()
	all := maps.Clone(before)
	maps.Copy(all, after)
	for _, key := range sortedKeys(all) {
		current, exists := now[key]
		old, was := before[key]
		if first {
			old, was = current.variable, exists
		}
		wanted, wants := after[key]
		old.Value, wanted.Value = compose.WithoutEdgeLineBreaks(old.Value), compose.WithoutEdgeLineBreaks(wanted.Value)
		switch {
		case !exists:
			if was || !wants {
				continue // The user deleted it.
			}
			err = createVariable(owner, key, wanted)
		case !was:
			continue // The user added it.
		case !wants:
			if current.variable != old {
				continue
			}
			err = owner.Delete(current.row)
		default:
			merged := variable{take(current.Value, old.Value, wanted.Value), take(current.Runtime, old.Runtime, wanted.Runtime), take(current.Build, old.Build, wanted.Build)}
			if merged == current.variable {
				continue
			}
			err = owner.Update(current.row, merged.columns())
		}
		if err != nil {
			return false, err
		}
		changed = true
	}
	return changed, nil
}

// updateVolumes adds the new volumes of the service. A volume that left the file keeps its data.
func (c *change) updateVolumes(w *models.NodeWorkload, previous, next *Service, first bool) (changed bool, err error) {
	own, err := c.ownPaths(w)
	if err != nil {
		return false, err
	}
	at := func(volumes []Volume, path string) bool {
		return slices.ContainsFunc(volumes, func(v Volume) bool { return v.Path == path })
	}
	for _, volume := range next.Volumes {
		if at(next.Shared, volume.Path) || slices.Contains(own, volume.Path) || !first && at(previous.Volumes, volume.Path) {
			continue // Also when the user removed it.
		}
		own = append(own, volume.Path)
		if _, err := workload.CreateVolume(c.Unit, w.ID, volume.Name, volume.Path); err != nil {
			return false, err
		}
		changed = true
	}
	for _, volume := range previous.Volumes {
		if !at(next.Volumes, volume.Path) && !at(next.Shared, volume.Path) && slices.Contains(own, volume.Path) {
			c.kept = append(c.kept, next.Name+": "+volume.Path)
		}
	}
	return changed, nil
}

func (c *change) ownPaths(w *models.NodeWorkload) ([]string, error) {
	return models.Pluck[models.NodeVolume, string](c.Ctx, "mount_path", "id", "node_workload_id=$1 AND detached_at IS NULL AND mount_path IS NOT NULL", w.ID)
}

// saveRoutes first makes every domain that changes free, so that a domain can move to another service.
func (c *change) saveRoutes() error {
	for _, name := range sortedKeys(c.routes) {
		if err := models.Update(c.Ctx, c.by[name], apiwrite.M("domains", nil, "domain_routes", nil)); err != nil {
			return err
		}
	}
	for _, name := range sortedKeys(c.routes) {
		if err := workload.SetDomains(c.Unit, c.by[name], c.routes[name], c.user.sees); err != nil {
			return explain(name, err)
		}
	}
	return nil
}

// sharedVolumes changes the existing mounts of the volumes of the stack, and gives these volumes by their key in the new file. mountShared
// adds the others.
func (c *change) sharedVolumes(touched map[string]bool) (map[string]int64, error) {
	mounts := map[string][]*models.NodeVolumeMount{}
	for name, w := range c.by {
		list, err := models.List[models.NodeVolumeMount](c.Ctx, "id", "node_workload_id=$1", w.ID)
		if err != nil {
			return nil, err
		}
		mounts[name] = list
	}
	// The volume of a key is the one that a service mounts now at the path of the previous file.
	volumes := map[string]int64{}
	for _, name := range sortedKeys(c.previous) {
		for _, mount := range c.previous[name].Shared {
			at := slices.IndexFunc(mounts[name], func(m *models.NodeVolumeMount) bool { return m.MountPath == mount.Path })
			if at >= 0 && volumes[mount.Key] == 0 {
				volumes[mount.Key] = mounts[name][at].NodeVolumeID
			}
		}
	}
	for _, service := range c.services {
		w := c.by[service.Name]
		if w == nil {
			continue
		}
		own, err := c.ownPaths(w)
		if err != nil {
			return nil, err
		}
		kept := map[int64]bool{}
		for _, wanted := range service.Shared {
			if slices.Contains(own, wanted.Path) {
				return nil, refuse("The volume at %s of the service %s becomes a volume that services share. Coolify cannot move its data to a shared volume. Change the Compose file back, or delete the service on its page and deploy again.", wanted.Path, service.Name)
			}
			at := slices.IndexFunc(mounts[service.Name], func(m *models.NodeVolumeMount) bool { return m.NodeVolumeID == volumes[wanted.Key] })
			if at < 0 {
				touched[service.Name] = true
				continue
			}
			mount := mounts[service.Name][at]
			kept[mount.ID] = true
			if mount.MountPath != wanted.Path || mount.ReadOnly != wanted.ReadOnly {
				touched[service.Name] = true
				if err := models.Update(c.Ctx, mount, apiwrite.M("mount_path", wanted.Path, "read_only", wanted.ReadOnly)); err != nil {
					return nil, err
				}
			}
		}
		for _, mount := range mounts[service.Name] {
			if kept[mount.ID] {
				continue
			}
			if slices.ContainsFunc(service.Volumes, func(v Volume) bool { return v.Path == mount.MountPath }) {
				return nil, refuse("The shared volume at %s of the service %s becomes a volume of the service only. Coolify cannot move its data. Change the Compose file back.", mount.MountPath, service.Name)
			}
			touched[service.Name] = true
			if err := models.Delete(c.Ctx, mount); err != nil {
				return nil, err
			}
		}
	}
	return volumes, nil
}

// add creates the services that do not exist: on the server of a volume that they share, or else on the one of the first service.
func (c *change) add(architectures map[string][]string, volumes map[string]int64) error {
	for _, service := range c.services {
		if c.by[service.Name] != nil {
			continue
		}
		wanted, err := c.nodeOfVolumes(service, volumes)
		if err != nil {
			return err
		}
		fixed := wanted != nil
		if !fixed && len(c.workloads) > 0 {
			if wanted, err = c.nodeOf(c.workloads[0]); err != nil {
				return err
			}
		}
		known := architectures[service.Image]
		node, err := workload.SelectNode(c.Unit, c.cluster, wanted, c.user.Actor, known)
		if _, ok := refused(err); ok && !fixed && wanted != nil {
			node, err = workload.SelectNode(c.Unit, c.cluster, nil, c.user.Actor, known)
		}
		if err != nil {
			if refusal, ok := refused(err); ok {
				return &workload.Refusal{Message: "No server can take the new service " + service.Name + ". " + refusal.Message, Denied: refusal.Denied}
			}
			return err
		}
		created, err := createService(c.Unit, c.stack, c.cluster, node, service, c.user)
		if err != nil {
			return explain(service.Name, err)
		}
		c.by[service.Name] = created
	}
	return nil
}

func (c *change) nodeOf(w *models.NodeWorkload) (*int64, error) {
	list, err := models.Select[int64](c.Ctx, "SELECT node_id FROM node_workload_nodes WHERE node_workload_id=$1 ORDER BY node_id LIMIT 1", w.ID)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

// nodeOfVolumes is the server of a volume or a service that this service shares a volume with, or nil.
func (c *change) nodeOfVolumes(service *Service, volumes map[string]int64) (*int64, error) {
	for _, mount := range service.Shared {
		if id := volumes[mount.Key]; id != 0 {
			volume, err := models.First[models.NodeVolume](c.Ctx, "", "id=$1 AND node_id IS NOT NULL", id)
			if err != nil {
				return nil, err
			}
			if volume != nil {
				return volume.NodeID, nil
			}
		}
	}
	for _, other := range c.services {
		if w := c.by[other.Name]; w != nil && service.sharesWith(other) {
			if node, err := c.nodeOf(w); err != nil || node != nil {
				return node, err
			}
		}
	}
	return nil, nil
}

// oneNodePerVolume refuses services on different servers that share a volume, because a volume is on one server.
func (c *change) oneNodePerVolume() error {
	type row struct {
		Volume  int64  `db:"id"`
		Service string `db:"stack_service"`
		Node    int64  `db:"node_id"`
		Own     *int64 `db:"volume_node"`
	}
	rows, err := models.Select[row](c.Ctx, `SELECT v.id, w.stack_service, p.node_id, v.node_id AS volume_node FROM node_volumes v JOIN node_volume_mounts m ON m.node_volume_id=v.id
 JOIN node_workloads w ON w.id=m.node_workload_id JOIN node_workload_nodes p ON p.node_workload_id=w.id WHERE v.node_stack_id=$1 ORDER BY v.id, w.id`, c.stack.ID)
	if err != nil {
		return err
	}
	for _, a := range rows {
		for _, b := range rows {
			if a.Volume == b.Volume && (a.Node != b.Node || a.Own != nil && *a.Own != a.Node) {
				services := a.Service
				if a.Service != b.Service {
					services += ", " + b.Service
				}
				return refuse("The services %s share a volume, but they run on different servers. A volume lives on one server. Move the services to one server first, or change the Compose file back.", services)
			}
		}
	}
	return nil
}

// domainsChanged gives the SERVICE_URL and SERVICE_FQDN values of the stack the new domains of a service, and each service that uses them
// its new variables. The next deployment starts the services with them.
func domainsChanged(u *apiwrite.Unit, service *models.NodeWorkload, previous []nodenetwork.Route) error {
	if service.StackService == nil {
		return nil
	}
	stack, err := models.Lock[models.NodeStack](u.Ctx, *service.NodeStackID)
	if err != nil || stack == nil {
		return err
	}
	c := &change{Unit: u, stack: stack, routes: map[string][]nodenetwork.Route{}}
	old, err := stored(u, stack)
	if err != nil {
		return err
	}
	file, err := Parse(stack.ComposeRaw)
	if err != nil {
		return err
	}
	values := maps.Clone(old)
	file.VariablesForRoutes(*service.StackService, values, previous, nodenetwork.Routes(service))
	if maps.Equal(values, old) {
		return nil
	}
	if err := c.lockServices(); err != nil {
		return err
	}
	if err := c.mapFiles(file, file, old, values); err != nil {
		return err
	}
	for _, next := range c.services {
		if w := c.by[next.Name]; w != nil && c.previous[next.Name] != nil {
			if _, err := c.update(w, c.previous[next.Name], next); err != nil {
				return explain(next.Name, err)
			}
		}
	}
	if err := c.saveRoutes(); err != nil {
		return err
	}
	return models.Update(u.Ctx, stack, apiwrite.M("variables", stringMap(values)))
}
