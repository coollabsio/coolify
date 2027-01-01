package workload

import (
	"encoding/base64"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/isolation"
	"app/internal/noderuntime"
	"app/internal/registrylogins"
	"app/models"
	"github.com/coollabsio/sentinel/protocol/controlv1"
	"github.com/google/uuid"
)

// loadLabels reads the values of the labels that come from other tables.
func (set *desiredSet) loadLabels(u *apiwrite.Unit) error {
	settings, err := models.First[models.InstanceSettings](u.Ctx, "", "id=0")
	if err != nil {
		return err
	}
	if settings != nil {
		if text(settings.InstanceUUID) == "" {
			if err := models.UpdateQuietly(u.Ctx, settings, apiwrite.M("instance_uuid", uuid.New().String())); err != nil {
				return err
			}
		}
		set.instance = text(settings.InstanceUUID)
	}
	for _, e := range set.entries {
		if !e.complete {
			continue
		}
		project, environment, err := location(u.Ctx, e.workload)
		if err != nil {
			return err
		}
		var names [2]string
		if project != nil {
			names[0] = project.UUID
		}
		if environment != nil {
			names[1] = environment.UUID
		}
		set.locations[e.workload.ID] = names
		if e.workload.NodeStackID != nil {
			stack, err := models.Find[models.NodeStack](u.Ctx, *e.workload.NodeStackID)
			if err != nil {
				return err
			}
			set.search[e.workload.ID] = StackSearchDomain(stack.DNSLabel)
		}
	}
	return nil
}

func (set *desiredSet) put(e *entry, login *registrylogins.Secret) (*controlv1.WorkloadSetEntry, error) {
	desired := controlv1.WorkloadDesiredState_WORKLOAD_DESIRED_STATE_RUNNING
	if e.row.DesiredState != running {
		desired = controlv1.WorkloadDesiredState_WORKLOAD_DESIRED_STATE_STOPPED
	}
	container, err := set.container(e, login)
	put := &controlv1.WorkloadSetEntry{
		WorkloadId: e.id, RevisionId: e.revision.UUID, ConfigurationHash: e.revision.ConfigurationHash, DesiredState: desired,
		NetworkRevision: uint64(e.row.NetworkRevision), Deploy: container, Replaces: e.replaces(), OperationId: e.operation,
		EntryHash: e.hash, Redeploy: e.row.Redeploy, StopTimeoutSeconds: e.stopTimeout,
	}
	if len(e.ports) > 0 {
		put.ReplacesContainerIp = e.replacesAddress()
	}
	for _, port := range e.ports {
		put.PublishedPorts = append(put.PublishedPorts, &controlv1.WorkloadPublishedPort{
			Protocol: port.Protocol, HostPort: uint32(port.Host), ContainerPort: uint32(port.Container), SourceCidrs: port.Sources,
		})
	}
	return put, err
}

// containerFiles builds the files of a container from the file mounts and the cluster CA certificate.
func (set *desiredSet) containerFiles(e *entry, mounts []*controlv1.WorkloadVolumeMount) ([]*controlv1.WorkloadFile, error) {
	var files []*controlv1.WorkloadFile
	contents, err := openMap(set.key, e.revision.FileContents)
	if err != nil {
		return nil, err
	}
	if list, ok := e.configuration.Get("file_mounts").([]any); ok {
		for _, item := range list {
			mount, ok := item.(*apiwrite.Map)
			if !ok || mount == nil {
				continue
			}
			path := apiwrite.String(mount.Get("path"))
			encoded, exists := contents.Get(path).(string)
			if !exists {
				return nil, refuse("The revision has no content for the file %s.", path)
			}
			content, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				return nil, err
			}
			files = append(files, &controlv1.WorkloadFile{
				Path: path, Content: content, Mode: apiwrite.String(mount.Get("mode")), Directory: apiwrite.Bool(mount.Get("directory")),
			})
		}
	}
	stackFiles, _ := e.configuration.Get("files").([]any)
	for _, item := range stackFiles {
		file, _ := item.(*apiwrite.Map)
		content, err := base64.StdEncoding.DecodeString(apiwrite.String(file.Get("content_base64")))
		if err != nil {
			return nil, err
		}
		path := apiwrite.String(file.Get("path"))
		if !slices.ContainsFunc(files, func(own *controlv1.WorkloadFile) bool { return own.Path == path }) { // The one of the user wins.
			files = append(files, &controlv1.WorkloadFile{Path: path, Content: content, Mode: apiwrite.String(file.Get("mode")), Directory: apiwrite.Bool(file.Get("directory"))})
		}
	}
	if ca := child(e.configuration, "cluster_ca"); ca != nil {
		if certificate := apiwrite.String(ca.Get("certificate")); certificate != "" {
			const caPath = "/etc/ssl/certs/coolify-ca.crt"
			taken := false
			for _, file := range files {
				taken = taken || file.Path == caPath || strings.HasPrefix(caPath, strings.TrimSuffix(file.Path, "/")+"/")
			}
			for _, mount := range mounts {
				taken = taken || mount.ContainerPath == caPath || strings.HasPrefix(caPath, strings.TrimSuffix(mount.ContainerPath, "/")+"/")
			}
			if !taken {
				files = append(files, &controlv1.WorkloadFile{Path: caPath, Content: []byte(certificate), Mode: "0444"})
			}
		}
	}
	return files, nil
}

// containerSecrets builds the secret files of a container from the revision.
func (set *desiredSet) containerSecrets(e *entry) ([]*controlv1.WorkloadSecret, error) {
	raw, err := openMap(set.key, e.revision.Secrets)
	if err != nil {
		return nil, err
	}
	var secrets []*controlv1.WorkloadSecret
	for _, key := range sortedKeys(raw) {
		entry := &controlv1.WorkloadSecret{Key: key}
		switch value := raw.Get(key).(type) {
		case *apiwrite.Map:
			entry.Value = apiwrite.String(value.Get("value"))
			if value.Get("uid") != nil {
				uid := uint32(apiwrite.Int(value.Get("uid")))
				entry.Uid = &uid
			}
			if value.Get("gid") != nil {
				gid := uint32(apiwrite.Int(value.Get("gid")))
				entry.Gid = &gid
			}
			if value.Get("mode") != nil {
				mode := uint32(apiwrite.Int(value.Get("mode")))
				entry.Mode = &mode
			}
		default:
			entry.Value = apiwrite.String(value)
		}
		secrets = append(secrets, entry)
	}
	return secrets, nil
}

func (set *desiredSet) container(e *entry, login *registrylogins.Secret) (*controlv1.WorkloadDeployRequest, error) {
	environment, err := openMap(set.key, e.revision.Environment)
	if err != nil {
		return nil, err
	}
	labels := apiwrite.M("coolify.managed", "true", "coolify.instance", set.instance, "coolify.workload", e.id, "coolify.replica-of", "",
		"coolify.revision", e.revision.UUID, "coolify.component", "main", "coolify.project", set.locations[e.workload.ID][0],
		"coolify.environment", set.locations[e.workload.ID][1])
	if e.row.Instance > 1 {
		labels.Set("coolify.replica-of", e.workload.UUID)
	}
	request := &controlv1.WorkloadDeployRequest{
		Name: containerName(e.id, e.row.ContainerSlot), Image: *e.revision.Image, PullPolicy: e.row.PullPolicy,
		RestartPolicy: apiwrite.String(e.configuration.Get("restart_policy")), NetworkName: "coolify-" + set.node.UUID,
		NetworkSubnet: text(set.node.WorkloadCIDR), ContainerIp: e.place.address(e.row.ContainerSlot), DnsServer: text(set.node.WireGuardIP),
	}
	if login != nil {
		request.RegistryUsername = login.Username
		request.RegistryPassword = login.Password
	}
	if request.RestartPolicy == "" {
		request.RestartPolicy = "unless-stopped"
	}
	request.Command = arguments(e.configuration)
	if engine := Engine(e.workload); engine != nil {
		if e.configuration.Get("database_config") != nil {
			request.Command = engine.WithConfigFile(request.Command)
		}
		if e.configuration.Get("ssl") != nil {
			request.Command = engine.WithSSL(request.Command, apiwrite.String(child(e.configuration, "ssl").Get("mode")))
		}
	}
	for _, name := range sortedKeys(environment) {
		request.Environment = append(request.Environment, &controlv1.WorkloadEnvironmentVariable{Key: name, Value: apiwrite.String(environment.Get(name))})
	}
	for _, name := range sortedKeys(labels) {
		if value := apiwrite.String(labels.Get(name)); value != "" {
			request.Labels = append(request.Labels, &controlv1.WorkloadLabel{Key: name, Value: value})
		}
	}
	resources := child(e.configuration, "resources")
	request.CpuLimit, request.CpuReservation = limit[float64](resources, "cpu_limit"), limit[float64](resources, "cpu_reservation")
	request.MemoryLimitBytes, request.MemoryReservationBytes = limit[uint64](resources, "memory_limit_bytes"), limit[uint64](resources, "memory_reservation_bytes")
	if volumes, ok := e.configuration.Get("volumes").([]any); ok {
		for _, item := range volumes {
			mount, ok := item.(*apiwrite.Map)
			if !ok || mount == nil {
				continue
			}
			request.Mounts = append(request.Mounts, &controlv1.WorkloadVolumeMount{
				VolumeName: apiwrite.String(mount.Get("volume_name")), ContainerPath: apiwrite.String(mount.Get("container_path")),
				ReadOnly: apiwrite.Bool(mount.Get("read_only")),
			})
		}
	}
	request.ContainerSocketPaths = isolation.Strings(e.configuration.Get("container_socket_paths"))
	request.User = apiwrite.String(e.configuration.Get("user"))
	if domain := set.search[e.workload.ID]; domain != "" {
		request.DnsSearch = []string{domain}
	}
	runtimeOptions(request, child(e.configuration, "runtime_options"))
	userLabels, _ := e.configuration.Get("user_labels").([]any)
	for _, item := range userLabels {
		if label, ok := item.(*apiwrite.Map); ok {
			request.UserLabels = append(request.UserLabels, &controlv1.WorkloadLabel{Key: apiwrite.String(label.Get("key")), Value: apiwrite.String(label.Get("value"))})
		}
	}
	devices, err := noderuntime.EnsureGPU(set.node, child(e.configuration, "gpu"))
	if err != nil {
		return nil, refuse("%s", err.Error())
	}
	request.CdiDevices = devices
	files, err := set.containerFiles(e, request.Mounts)
	if err != nil {
		return nil, err
	}
	request.Files = files
	secrets, err := set.containerSecrets(e)
	if err != nil {
		return nil, err
	}
	request.Secrets = secrets
	if health := healthCheckFromConfiguration(e.configuration); health != nil {
		request.HealthCheck = &controlv1.WorkloadHealthCheck{
			Command: apiwrite.String(health.Get("command")), IntervalSeconds: uint32(apiwrite.Int(health.Get("interval_seconds"))),
			TimeoutSeconds: uint32(apiwrite.Int(health.Get("timeout_seconds"))), Retries: uint32(apiwrite.Int(health.Get("retries"))),
			StartPeriodSeconds: uint32(apiwrite.Int(health.Get("start_period_seconds"))),
		}
	}
	return request, nil
}

// runtimeOptions sets the options of workload.runtime_options.v1 and v2.
func runtimeOptions(request *controlv1.WorkloadDeployRequest, options *apiwrite.Map) {
	if options == nil {
		return
	}
	each := func(key string, add func(*apiwrite.Map)) {
		list, _ := options.Get(key).([]any)
		for _, item := range list {
			if option, ok := item.(*apiwrite.Map); ok {
				add(option)
			}
		}
	}
	request.ShmSizeBytes, request.StopTimeoutSeconds = limit[uint64](options, "shm_size_bytes"), limit[uint32](options, "stop_timeout_seconds")
	request.Tty, request.StdinOpen = apiwrite.Bool(options.Get("tty")), apiwrite.Bool(options.Get("stdin_open"))
	request.ReadOnly, request.NoNewPrivileges = apiwrite.Bool(options.Get("read_only")), apiwrite.Bool(options.Get("no_new_privileges"))
	request.CapAdd, request.CapDrop = isolation.Strings(options.Get("cap_add")), isolation.Strings(options.Get("cap_drop"))
	if options.Has("pids_limit") {
		pids := apiwrite.Int(options.Get("pids_limit"))
		request.PidsLimit = &pids
	}
	request.Init, request.Hostname, request.Entrypoint = apiwrite.Bool(options.Get("init")), apiwrite.String(options.Get("hostname")), isolation.Strings(options.Get("entrypoint"))
	each("extra_hosts", func(host *apiwrite.Map) {
		request.ExtraHosts = append(request.ExtraHosts, &controlv1.WorkloadHost{Name: apiwrite.String(host.Get("name")), Ip: apiwrite.String(host.Get("ip"))})
	})
	each("ulimits", func(ulimit *apiwrite.Map) {
		request.Ulimits = append(request.Ulimits, &controlv1.WorkloadUlimit{Name: apiwrite.String(ulimit.Get("name")), Soft: apiwrite.Int(ulimit.Get("soft")), Hard: apiwrite.Int(ulimit.Get("hard"))})
	})
	each("tmpfs", func(tmpfs *apiwrite.Map) {
		request.Tmpfs = append(request.Tmpfs, &controlv1.WorkloadTmpfs{Path: apiwrite.String(tmpfs.Get("path")), SizeBytes: uint64(apiwrite.Int(tmpfs.Get("size_bytes")))})
	})
	each("sysctls", func(sysctl *apiwrite.Map) {
		request.Sysctls = append(request.Sysctls, &controlv1.WorkloadSysctl{Name: apiwrite.String(sysctl.Get("name")), Value: apiwrite.String(sysctl.Get("value"))})
	})
}

func limit[N float64 | uint32 | uint64](resources *apiwrite.Map, name string) *N {
	value := apiwrite.Float(resources.Get(name))
	if value <= 0 {
		return nil
	}
	n := N(value)
	return &n
}

func sortedKeys(m *apiwrite.Map) []string { return slices.Sorted(slices.Values(m.Keys())) }

// slotPlan is the container of a deployment: its slot, and the slot of the running container that it replaces after it is healthy.
type slotPlan struct{ slot, replaces string }

func planSlots(node *models.Node, id string, current *models.NodeWorkloadSetEntry, containers []*models.NodeContainer, allowRolling bool) slotPlan {
	slot, runs := mainSlot, false
	if current != nil && current.DesiredState == running && text(current.Status) == "healthy" {
		// Newer than the inventory, which follows each minute.
		slot, runs = current.ContainerSlot, true
	} else {
		found := false
		for _, container := range containers { // The newest first. A running one wins.
			own := mainSlot
			switch container.Name {
			case containerName(id, mainSlot):
			case containerName(id, nextSlot):
				own = nextSlot
			default:
				continue
			}
			if runs = container.State == running; runs || !found {
				slot, found = own, true
			}
			if runs {
				break
			}
		}
	}
	if rolling, _ := clusternode.Supports(node, rollingCapability); !rolling || !runs || !allowRolling {
		return slotPlan{slot: slot}
	}
	if slot == mainSlot {
		return slotPlan{slot: nextSlot, replaces: mainSlot}
	}
	return slotPlan{slot: mainSlot, replaces: nextSlot}
}
