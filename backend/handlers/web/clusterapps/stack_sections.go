package clusterapps

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"app/handlers/web/deployments"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodebackup"
	"app/internal/nodebuild"
	"app/internal/nodefailover"
	"app/internal/nodenetwork"
	"app/internal/nodestack"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/workload"
	"app/models"
)

const (
	pollStackPage = 10000 // Milliseconds.
	restartWindow = 5 * time.Minute
)

// stackService is a service of a stack with its row on the pages of the stack.
type stackService struct {
	*page
	row inertia.Props
}

func (s stackService) pick(fields ...string) inertia.Props {
	out := inertia.Props{}
	for _, field := range fields {
		out = out.With(field, s.row.Get(field))
	}
	return out
}

func (p *stackPage) services() ([]stackService, error) {
	workloads, err := nodestack.Services(p.unit.Ctx, p.stack.ID)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(workloads))
	for i, w := range workloads {
		ids[i] = w.ID
	}
	// The running containers come first, and a later one does not replace the first one of a service.
	list, err := models.List[models.NodeContainer](p.unit.Ctx, "CASE WHEN state='running' THEN 0 ELSE 1 END, id", "node_workload_id=ANY($1) AND is_managed", ids)
	if err != nil {
		return nil, err
	}
	containers := map[int64]*models.NodeContainer{}
	for _, container := range list {
		if containers[*container.NodeWorkloadID] == nil {
			containers[*container.NodeWorkloadID] = container
		}
	}
	latest, err := models.List[models.NodeWorkloadRevision](p.unit.Ctx, "id",
		"id IN (SELECT max(id) FROM node_workload_revisions WHERE node_workload_id=ANY($1) GROUP BY node_workload_id)", ids)
	if err != nil {
		return nil, err
	}
	images := map[int64]any{}
	for _, revision := range latest {
		images[revision.NodeWorkloadID] = revision.Image
	}
	waits, out := p.dependencies(), make([]stackService, len(workloads))
	for i, w := range workloads {
		service, name := p.service(w), phpvalue.OrEmpty(w.StackService)
		placed, err := workload.Placements(p.unit.Ctx, w)
		if err != nil {
			return nil, err
		}
		var build any
		if nodebuild.UsesGit(w.SourceType) {
			file := "Dockerfile"
			if stored := phpvalue.OrEmpty(w.DockerfileLocation); stored != "" {
				file = stored
			}
			path := "/" + strings.TrimLeft(strings.Trim(phpvalue.OrEmpty(w.BaseDirectory), "/")+"/"+file, "/")
			if target := phpvalue.OrEmpty(w.BuildTarget); target != "" {
				path += " (target " + target + ")"
			}
			build = path
		}
		domains := []string{}
		for _, route := range nodenetwork.Routes(w) {
			domains = append(domains, route.URL())
		}
		container := containers[w.ID]
		status, kind := containerStatus(w, container, p.unit.Now())
		out[i] = stackService{service, inertia.P("uuid", w.UUID, "service", w.StackService, "title", apiwrite.Headline(name), "isDatabase", service.isDatabase(),
			"image", images[w.ID], "build", build, "placementLabels", strings.Join(replicaLabels(placed), ", "),
			"running", container != nil && container.State == workload.Running, "statusType", kind, "waitsFor", waits[name],
			"href", service.link(showRoute), "domainsHref", service.link(domainsRoute), "storageHref", service.link(storageRoute), "backupsHref", service.link(backupsRoute),
			"status", phpvalue.UCFirst(status), "domains", domains, "hasDomains", len(domains) > 0 || !service.isDatabase())}
	}
	return out, nil
}

func containerStatus(w *models.NodeWorkload, container *models.NodeContainer, now time.Time) (status, kind string) {
	if container == nil {
		return workload.NotDeployed, "neutral"
	}
	wanted, health := w.DesiredState == workload.Running, phpvalue.OrEmpty(container.HealthStatus)
	restarting := wanted && isRestarting(container, now)
	if status = container.State; restarting {
		status = workload.Restarting
	}
	if health != "" && health != workload.Unknown {
		status += " (" + health + ")"
	}
	switch {
	case health == "unhealthy" || restarting:
		return status, "error"
	case container.State == workload.Running && health == "starting":
		return status, "warning"
	case container.State == workload.Running, wanted && container.ExitCode != nil && *container.ExitCode == 0:
		return status, "success"
	}
	return status, "error"
}

func isRestarting(container *models.NodeContainer, now time.Time) bool {
	if container.State == workload.Restarting {
		return true
	}
	return slices.Contains([]string{"running", "initialized", "created", "stopped", "exited"}, container.State) &&
		container.RestartCount != nil && *container.RestartCount > 0 &&
		container.RuntimeStartedAt != nil && container.RuntimeStartedAt.After(now.Add(-restartWindow))
}

// dependencies tells what each service waits for, for example "db (healthy)".
func (p *stackPage) dependencies() map[string]string {
	out := map[string]string{}
	parsed, _ := p.stack.ComposeParsed.Decode().(*apiwrite.Map)
	if parsed == nil {
		return out
	}
	services, _ := parsed.Get("services").(*apiwrite.Map)
	if services == nil {
		return out
	}
	runs := func(name string) bool { // Compose does not start a service with a profile.
		service, _ := services.Get(name).(*apiwrite.Map)
		return service != nil && !(apiwrite.Input{Map: service}).Filled("profiles")
	}
	for _, name := range services.Keys() {
		service, _ := services.Get(name).(*apiwrite.Map)
		if service == nil {
			continue
		}
		waits := []string{}
		add := func(dependency, condition string) {
			if runs(dependency) {
				waits = append(waits, dependency+" ("+strings.ReplaceAll(strings.TrimPrefix(condition, "service_"), "_", " ")+")")
			}
		}
		switch list := service.Get("depends_on").(type) {
		case []any:
			for _, dependency := range list {
				add(apiwrite.String(dependency), "service_started")
			}
		case *apiwrite.Map:
			for _, dependency := range list.Keys() {
				condition := "service_started"
				if options, _ := list.Get(dependency).(*apiwrite.Map); options != nil && options.Get("condition") != nil {
					condition = apiwrite.String(options.Get("condition"))
				}
				add(dependency, condition)
			}
		}
		out[name] = strings.Join(waits, ", ")
	}
	return out
}

func (p *stackPage) general() (inertia.Props, error) {
	update, err := p.may(clusternode.Write)
	if err != nil {
		return nil, err
	}
	deploy, err := p.may(clusternode.Deploy)
	if err != nil {
		return nil, err
	}
	services, err := p.services()
	if err != nil {
		return nil, err
	}
	// The Compose file can have secrets.
	sensitive, err := p.may(clusternode.ReadSensitive)
	if err != nil {
		return nil, err
	}
	var source, git any
	if update && sensitive {
		source = p.stack.ComposeRaw
	}
	if s := p.stack; p.hasGit() {
		options := inertia.P("isGitSubmodulesEnabled", s.IsGitSubmodulesEnabled, "isGitLfsEnabled", s.IsGitLfsEnabled, "isGitShallowCloneEnabled", s.IsGitShallowCloneEnabled)
		if keys := phpvalue.OrEmpty(s.GitSSHKnownHosts); p.usesSSH() || strings.TrimSpace(keys) != "" {
			options = options.With("gitSshKnownHosts", keys)
		}
		git = inertia.P("repository", s.GitRepository, "branch", s.GitBranch,
			"path", "/"+strings.TrimLeft(strings.Trim(phpvalue.OrEmpty(s.BaseDirectory), "/")+phpvalue.OrEmpty(s.ComposeLocation), "/"),
			"commit", phpvalue.OrNil(phpvalue.OrEmpty(s.CommitSha)), "options", options)
	}
	var failover any
	if nodefailover.Enabled {
		failover = p.stack.IsFailoverEnabled
	}
	rows := []inertia.Props{}
	for _, service := range services {
		rows = append(rows, service.pick("uuid", "service", "title", "isDatabase", "image", "build", "placementLabels", "running", "statusType", "waitsFor",
			"href", "domainsHref", "backupsHref", "status", "hasDomains"))
	}
	at := func(name string) string { return p.link("project.cluster-stack.general." + name) }
	return inertia.P("pollInterval", pollStackPage, "canUpdate", update, "canDeploy", deploy, "name", p.stack.Name, "composeRaw", source, "git", git,
		"composeChanges", p.composeChanges(), "isFailoverEnabled", failover, "services", rows,
		"urls", inertia.P("name", at("name"), "compose", at("compose"), "gitOptions", at("git-options"), "failover", at("failover"), "restartService", at("restart-service"))), nil
}

// composeChanges tells what the last change of the Compose file did.
func (p *stackPage) composeChanges() any {
	if p.stack.ComposeChanges == nil {
		return nil
	}
	changes, _ := p.stack.ComposeChanges.Decode().(*apiwrite.Map)
	if changes == nil {
		return nil
	}
	names := func(key string) string {
		list, _ := changes.Get(key).([]any)
		out := make([]string, len(list))
		for i, name := range list {
			out[i] = apiwrite.String(name)
		}
		return strings.Join(out, ", ")
	}
	parts := []string{}
	for _, key := range []string{"added", "changed", "removed"} {
		if list := names(key); list != "" {
			parts = append(parts, key+" "+list)
		}
	}
	commit := apiwrite.String(changes.Get("commit_sha"))
	return inertia.P("commit", phpvalue.OrNil(commit[:min(7, len(commit))]), "summary", strings.Join(parts, "; "), "keptVolumes", names("kept_volumes"))
}

func (p *stackPage) domains() (inertia.Props, error) {
	update, err := p.may(clusternode.Write)
	if err != nil {
		return nil, err
	}
	services, err := p.services()
	if err != nil {
		return nil, err
	}
	rows := []inertia.Props{}
	for _, service := range services {
		rows = append(rows, service.pick("service", "title", "isDatabase", "domains", "domainsHref"))
	}
	return inertia.P("pollInterval", pollStackPage, "canUpdate", update, "dnsLabel", p.stack.DNSLabel, "searchDomain", workload.StackSearchDomain(p.stack.DNSLabel),
		"services", rows, "urls", inertia.P("dnsLabel", p.link("project.cluster-stack.domains.dns-label"))), nil
}

func (p *stackPage) environmentVariables() (inertia.Props, error) {
	workloads, err := nodestack.Services(p.unit.Ctx, p.stack.ID)
	if err != nil {
		return nil, err
	}
	services := []inertia.Props{}
	for _, w := range workloads {
		panel, err := p.service(w).envPanel(fmt.Sprintf("env%d_", w.ID))
		if err != nil {
			return nil, err
		}
		services = append(services, inertia.P("id", "environment-variables-"+*w.StackService, "title", apiwrite.Headline(*w.StackService), "panel", panel))
	}
	return inertia.P("kind", "stack", "services", services), nil
}

func (p *stackPage) storages() (inertia.Props, error) {
	update, err := p.may(clusternode.Write)
	if err != nil {
		return nil, err
	}
	services, err := p.services()
	if err != nil {
		return nil, err
	}
	rows, mounts := []inertia.Props{}, map[int64][]inertia.Props{}
	for _, service := range services {
		mounted, err := workload.MountedVolumes(p.unit, service.workload)
		if err != nil {
			return nil, err
		}
		own := []inertia.Props{}
		for _, volume := range mounted {
			if volume.DetachedAt != nil {
				continue
			}
			own = append(own, inertia.P("name", volume.Name, "path", volume.Path, "readOnly", volume.ReadOnly, "shared", volume.Shared()))
			if volume.Shared() {
				mounts[volume.ID] = append(mounts[volume.ID], inertia.P("service", service.workload.StackService, "path", volume.Path, "readOnly", volume.ReadOnly))
			}
		}
		rows = append(rows, service.pick("uuid", "title", "storageHref").With("mounts", own))
	}
	shared, err := models.ListOwned[models.NodeVolume](p.unit.Ctx, p.stack.TeamID, "id", "node_stack_id=$2", p.stack.ID)
	if err != nil {
		return nil, err
	}
	nodeIDs := []int64{}
	for _, volume := range shared {
		if volume.NodeID != nil {
			nodeIDs = append(nodeIDs, *volume.NodeID)
		}
	}
	nodes, err := models.Related[models.Node](p.unit.Ctx, nodeIDs)
	if err != nil {
		return nil, err
	}
	receiving, err := models.Pluck[models.NodeVolumeCopy, int64](p.unit.Ctx, "node_volume_id", "id",
		"state='receiving' AND node_volume_id IN (SELECT id FROM node_volumes WHERE node_stack_id=$1)", p.stack.ID)
	if err != nil {
		return nil, err
	}
	volumes := []inertia.Props{}
	for _, volume := range shared {
		var node *models.Node
		var server any
		if volume.NodeID != nil {
			if node = nodes[*volume.NodeID]; node != nil {
				server = node.Name
			}
		}
		volumes = append(volumes, inertia.P("uuid", volume.UUID, "name", volume.Name, "server", server, "status", workload.VolumeInventoryStatus(volume, node, p.unit.Now()),
			"receiving", slices.Contains(receiving, volume.ID), "mounts", append([]inertia.Props{}, mounts[volume.ID]...)))
	}
	return inertia.P("pollInterval", pollStackPage, "canUpdate", update, "hasGitSource", p.hasGit(), "services", rows, "volumes", volumes,
		"urls", inertia.P("deleteVolume", p.link("project.cluster-stack.storages.delete-volume"))), nil
}

func (p *stackPage) backups() (inertia.Props, error) {
	services, err := p.services()
	if err != nil {
		return nil, err
	}
	rows := []inertia.Props{}
	for _, service := range services {
		volumes, err := nodebackup.VolumesOfWorkload(p.unit.Ctx, p.stack.TeamID, service.workload.ID)
		if err != nil {
			return nil, err
		}
		schedules, err := nodebackup.VolumeSchedules(p.unit, service.workload, false)
		if err != nil {
			return nil, err
		}
		count := 0
		for _, schedule := range schedules {
			if slices.ContainsFunc(volumes, func(volume *models.NodeVolume) bool { return volume.ID == schedule.BackupableID }) {
				count++
			}
		}
		if service.isDatabase() {
			dumps, err := nodebackup.DatabaseSchedules(p.unit, service.workload)
			if err != nil {
				return nil, err
			}
			count += len(dumps)
		}
		rows = append(rows, service.pick("uuid", "title", "isDatabase", "backupsHref").With("backupSchedules", count))
	}
	return inertia.P("pollInterval", pollStackPage, "services", rows), nil
}

func (p *stackPage) deployments() (inertia.Props, error) {
	list, err := models.List[models.NodeStackDeployment](p.unit.Ctx, "id DESC LIMIT 20", "node_stack_id=$1", p.stack.ID)
	if err != nil {
		return nil, err
	}
	ids := []int64{}
	for _, deployment := range list {
		if deployment.RequestedByID != nil {
			ids = append(ids, *deployment.RequestedByID)
		}
	}
	users, err := models.Related[models.User](p.unit.Ctx, ids)
	if err != nil {
		return nil, err
	}
	rows := []inertia.Props{}
	for _, d := range list {
		kind := map[string]string{nodestack.Deployed: "success", nodestack.Failed: "error"}[d.Status]
		var by, created, duration any
		if d.RequestedByID == nil {
			by = "Automatic"
		} else if user := users[*d.RequestedByID]; user != nil {
			by = user.Name
		}
		if d.CreatedAt != nil {
			created = phptime.Ago(*d.CreatedAt, p.unit.Now())
			if d.FinishedAt != nil {
				duration = phptime.Duration(*d.CreatedAt, *d.FinishedAt)
			}
		}
		commit := phpvalue.OrEmpty(d.CommitSha)
		rows = append(rows, inertia.P("uuid", d.UUID, "status", phpvalue.UCFirst(d.Status), "statusType", or(kind, "warning"),
			"commit", phpvalue.OrNil(commit[:min(7, len(commit))]), "by", by, "createdAt", created, "duration", duration, "error", d.Error))
	}
	return inertia.P("pollInterval", pollStackPage, "deployments", rows), nil
}

func (p *stackPage) webhooks() (inertia.Props, error) {
	settings, err := models.Find[models.InstanceSettings](p.unit.Ctx, 0)
	if err != nil {
		return nil, err
	}
	base, err := deployments.BaseURL(settings)
	if err != nil {
		return nil, err
	}
	return inertia.P("deployWebhook", base+"/api/v1/cluster-stacks/"+p.stack.UUID+"/deploy", "hasGitSource", p.hasGit()), nil
}

func (p *stackPage) logs() (inertia.Props, error) {
	workloads, err := nodestack.Services(p.unit.Ctx, p.stack.ID)
	if err != nil {
		return nil, err
	}
	blocks := []inertia.Props{}
	for _, w := range workloads {
		own, err := p.service(w).logBlocks(*w.StackService)
		if err != nil {
			return nil, err
		}
		blocks = append(blocks, own...)
	}
	if len(blocks) > len(workloads) { // A service has more than one replica, so each viewer names its server.
		for i, block := range blocks {
			blocks[i] = block.With("title", fmt.Sprintf("%s (%s)", block.Get("title"), block.Get("label")))
		}
	}
	return logProps(p.Context, stackKind, p.stack.UUID, blocks), nil
}

func (p *stackPage) danger() (inertia.Props, error) {
	deletes, err := p.may(clusternode.Delete)
	if err != nil {
		return nil, err
	}
	volumes, err := p.hasVolumes()
	if err != nil {
		return nil, err
	}
	checkboxes := []inertia.Props{}
	if volumes {
		checkboxes = append(checkboxes, inertia.P("id", deleteVolumes, "checked", true,
			"label", "Permanently delete the persistent volumes of the services and the shared volumes of this stack, with their retained copies on every server."))
	}
	return inertia.P("label", "stack", "name", p.stack.Name, "canDelete", deletes, "checkboxes", checkboxes, "unreachableServers", []string{},
		"urls", inertia.P("delete", p.link(stackDangerRoute+".delete"), "deleteFromCoolifyOnly", nil)), nil
}

func (p *stackPage) hasVolumes() (bool, error) {
	return models.Exists[models.NodeVolume](p.unit.Ctx,
		"node_stack_id=$1 OR node_workload_id IN (SELECT id FROM node_workloads WHERE node_stack_id=$1)", p.stack.ID)
}
