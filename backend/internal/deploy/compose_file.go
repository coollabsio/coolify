package deploy

import (
	"encoding/base64"
	"net/netip"
	"regexp"
	"strings"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/composestore"
	"app/internal/dns"
	"app/internal/dockerconf"
	"app/internal/storages"
)

// generateComposeFile is generate_compose_file(): the Compose file of an application that is not a Compose application.
func (d *deployment) generateComposeFile() {
	d.checkForCancellation()
	d.createWorkdir()
	app, name, network := d.application, d.containerName, d.destination.Text("network")
	mounts, names := d.volumeMounts()
	labels := d.containerLabels()

	// The Dockerfile of a pull request must not change the health check of the application.
	if d.pullRequest == 0 && (app.Text("build_pack") == "dockerfile" || php.Truthy(app.Text("dockerfile"))) {
		const key = "dockerfile_from_repo"
		d.run(command{text: d.inHelper("cat " + d.workdir + d.dockerfileLocation), hidden: true, save: key, ignoreErrors: true})
		d.tx(func(u *apiwrite.Unit) error { return application.ReadHealthcheck(u, app, d.saved[key], false) })
	}
	aliases := php.List(name)
	// A preview runs the code of a pull request, so it must not answer to the aliases of the application.
	if own, ok := php.DecodeJSON(apiwrite.String(app.Raw("custom_network_aliases"))).(*php.Array); ok && d.pullRequest == 0 {
		aliases = aliases.Merge(own)
	}
	service := php.Map("image", d.productionImageName, "container_name", name, "restart", "unless-stopped")
	if ports := d.exposedPorts(); ports != nil {
		service.Set("expose", ports)
	}
	service.Set("networks", php.Map(network, php.Map("aliases", aliases)))
	for _, limit := range [][2]string{
		{"mem_limit", "limits_memory"}, {"memswap_limit", "limits_memory_swap"}, {"mem_swappiness", "limits_memory_swappiness"},
		{"mem_reservation", "limits_memory_reservation"}, {"cpus", "limits_cpus"}, {"cpu_shares", "limits_cpu_shares"},
	} {
		value := phpNumber(app.Get(limit[1]))
		if limit[0] == "cpus" {
			value = php.Float(value)
		}
		service.Set(limit[0], value)
	}
	// Always use the .env file.
	service.Set("env_file", php.List(".env"))
	if period := d.setting.Get("stop_grace_period"); period != nil {
		seconds := apiwrite.Int(period)
		if seconds < 1 || seconds > 3600 {
			seconds = 30
		}
		service.Set("stop_grace_period", php.String(int(seconds))+"s")
	}
	// An enabled health check of Coolify replaces the one of the image. A disabled one keeps it.
	if app.Get("health_check_enabled") != false {
		if check := d.healthcheckCommand(); check != "" {
			service.Set("healthcheck", php.Map(
				"test", php.List("CMD-SHELL", check),
				"interval", app.Text("health_check_interval")+"s",
				"timeout", app.Text("health_check_timeout")+"s",
				"retries", phpNumber(app.Get("health_check_retries")),
				"start_period", app.Text("health_check_start_period")+"s",
			))
		}
	}
	services := php.Map(name, service)
	file := php.Map("services", services, "networks", php.Map(network, dockerconf.ExternalNetwork(network)))
	// data_set() and data_get() of PHP read a dot in a container name as a level.
	path := append([]string{"services"}, strings.Split(name, ".")...)
	if cpus := app.Get("limits_cpuset"); cpus != nil {
		setPath(file, phpNumber(cpus), append(path, "cpuset")...)
	}
	if d.mainServer.swarm() {
		d.deployToSwarm(file, path, service, labels)
	} else {
		service.Set("labels", php.Strings(labels...))
		d.addReplicas(service)
	}
	if d.mainServer.settings.Raw("logdrain_type") != nil && yes(d.setting, "is_log_drain_enabled") {
		service.Set("logging", composestore.LogDrain(d.mainServer.settings))
	}
	hasGPU := yes(d.setting, "is_gpu_enabled")
	if hasGPU {
		options, valid := gpuOptions(d.setting.Text("gpu_options"))
		setPath(service, php.List(d.gpuReservation(options)), "deploy", "resources", "reservations", "devices")
		if !valid {
			d.line("GPU options are not a valid key=value list or YAML mapping. They are ignored.")
		}
	}
	if ports := app.Raw("ports_mappings"); ports != nil && d.pullRequest == 0 {
		service.Set("ports", php.Strings(strings.Split(apiwrite.String(ports), ",")...))
	}
	addMounts := func(mounts []string) {
		if len(mounts) == 0 {
			return
		}
		if section, _ := getPath(file, append(path, "volumes")...).(*php.Array); section == nil || section.Len() == 0 {
			service.Set("volumes", php.NewArray())
		}
		service.Set("volumes", service.Array("volumes").Merge(php.Strings(mounts...)))
	}
	addMounts(mounts)
	addMounts(d.fileMounts())
	if names.Len() > 0 {
		file.Set("volumes", names)
	}
	if d.pullRequest == 0 {
		d.addRunOptions(services, network, hasGPU)
	}
	if d.replicas() > 1 {
		value := services.Get(name)
		services.Delete(name)
		services.Set(d.replicaServiceName(), value)
	}
	d.generatedCompose = yaml.Dump(file, yaml.Options{Inline: 10, Indent: 4})
}

// writeComposeFileToWorkdir is write_compose_file_to_workdir(). It runs after the build, because the workdir is the
// build context, and the file has the proxy labels.
func (d *deployment) writeComposeFileToWorkdir() {
	d.writeInHelper(d.workdir+"/docker-compose.yaml", d.generatedCompose)
}

// phpNumber gives a column value the type of a PHP array value.
func phpNumber(value any) any {
	if number, ok := value.(int64); ok {
		return int(number)
	}
	return value
}

// setPath is data_set().
func setPath(array *php.Array, value any, path ...string) {
	for _, segment := range path[:len(path)-1] {
		next := array.Array(segment)
		if next == nil {
			next = php.NewArray()
			array.Set(segment, next)
		}
		array = next
	}
	array.Set(path[len(path)-1], value)
}

// getPath is data_get().
func getPath(array *php.Array, path ...string) any {
	for _, segment := range path[:len(path)-1] {
		if array = array.Array(segment); array == nil {
			return nil
		}
	}
	return array.Get(path[len(path)-1])
}

// exposedPorts is main_port(), nil without ports.
func (d *deployment) exposedPorts() *php.Array {
	if yes(d.setting, "is_static") {
		return php.List(80)
	}
	ports := d.application.Raw("ports_exposes")
	if ports == nil {
		return nil
	}
	return php.Strings(strings.Split(apiwrite.String(ports), ",")...)
}

// deployToSwarm gives the service the deploy section of a Swarm service instead of the options of a container.
func (d *deployment) deployToSwarm(file *php.Array, path []string, service *php.Array, labels []string) {
	if parent, ok := getPath(file, path...).(*php.Array); ok {
		for _, key := range []string{"container_name", "expose", "restart", "mem_limit", "memswap_limit", "mem_swappiness", "mem_reservation", "cpus", "cpuset", "cpu_shares"} {
			parent.Delete(key)
		}
	}
	resources := func() *php.Array {
		return php.Map("cpus", phpNumber(d.application.Get("limits_cpus")), "memory", phpNumber(d.application.Get("limits_memory")))
	}
	replicas := phpNumber(d.application.Get("swarm_replicas"))
	section := php.Map(
		"mode", "replicated",
		"replicas", replicas,
		"update_config", php.Map("order", "start-first"),
		"rollback_config", php.Map("order", "start-first"),
		"labels", php.Strings(labels...),
		"resources", php.Map("limits", resources(), "reservations", resources()),
	)
	if constraints := d.application.Text("swarm_placement_constraints"); php.Truthy(constraints) {
		decoded, _ := base64.StdEncoding.DecodeString(constraints)
		parsed, err := yaml.Parse(string(decoded), yaml.DefaultMaxAliases)
		if err != nil {
			throw(&exception{class: `Symfony\Component\Yaml\Exception\ParseException`, message: err.Error()})
		}
		own, ok := parsed.(*php.Array)
		if !ok {
			throw(&exception{class: "TypeError", message: "The placement constraints are not a YAML mapping."})
		}
		section = section.Merge(own)
	}
	if yes(d.setting, "is_swarm_only_worker_nodes") {
		placement := section.Array("placement")
		if placement == nil {
			placement = php.NewArray()
			section.Set("placement", placement)
		}
		list := placement.Array("constraints")
		if list == nil {
			list = php.NewArray()
			placement.Set("constraints", list)
		}
		list.Append("node.role == worker")
	}
	if d.pullRequest != 0 {
		section.Set("replicas", 1)
	}
	service.Set("deploy", section)
}

// addReplicas sets the replicas of the service, or tells why there is only one container.
func (d *deployment) addReplicas(service *php.Array) {
	replicas := d.replicas()
	wanted := apiwrite.Int(d.application.Get("replicas"))
	if replicas <= 1 && (d.pullRequest != 0 || wanted <= 1) {
		return
	}
	var notice, reason string
	d.tx(func(u *apiwrite.Unit) error {
		app, err := application.Open(u, d.application)
		if err != nil {
			return err
		}
		if replicas > 1 {
			notice, err = app.BalancerNotice()
		} else {
			reason, err = app.ReplicasUnavailable()
		}
		return err
	})
	if replicas <= 1 {
		d.line("%s", "Starting one container instead of "+php.String(int(wanted))+" replicas. "+reason)
		return
	}
	service.Delete("container_name")
	setPath(service, int(replicas), "deploy", "replicas")
	if notice != "" {
		d.line("%s", notice)
	}
}

// addRunOptions adds the custom docker run options, and gives the service its consistent name.
func (d *deployment) addRunOptions(services *php.Array, network string, hasGPU bool) {
	custom := d.application.Text("custom_docker_run_options")
	options := dockerconf.RunOptions(custom)
	if hasGPU && options.Has("deploy") {
		getPath(options, "deploy", "resources", "reservations").(*php.Array).Delete("devices")
		d.line("GPU access is enabled in the GPU settings, so --gpus in Custom Docker Options is ignored.")
	}
	if unsupported := dockerconf.UnsupportedRunOptions(custom); len(unsupported) > 0 {
		d.warn("%s", "Warning: These custom Docker options are not supported and were not applied: "+strings.Join(unsupported, ", ")+". See https://coolify.io/docs/applications/builds/custom-docker-options for the supported options.")
	}
	name, service := d.containerName, services.Array(d.containerName)
	consistent := yes(d.setting, "is_consistent_container_name_enabled")
	if consistent {
		name = d.application.UUID()
		services.Delete(d.containerName)
		services.Set(name, service)
	}
	if options.Len() == 0 {
		return
	}
	addresses := php.NewArray()
	for _, pair := range [][2]string{{"ip", "ipv4_address"}, {"ip6", "ipv6_address"}} {
		if list := options.Array(pair[0]); list != nil && php.Truthy(list.Get(0)) {
			addresses.Set(pair[1], list.Get(0))
		}
		options.Delete(pair[0])
	}
	if addresses.Len() > 0 {
		// Without a consistent name, the fixed address replaces the network with its aliases.
		if !consistent {
			service.Delete("networks")
		}
		for _, key := range addresses.StringKeys() {
			setPath(service, addresses.Get(key), "networks", network, key)
		}
	}
	services.Set(name, dockerconf.MergeRecursive(service, options))
}

// volumeMounts is generate_local_persistent_volumes(), and the volumes key of the Compose file.
func (d *deployment) volumeMounts() (mounts []string, names *php.Array) {
	names = php.NewArray()
	d.tx(func(u *apiwrite.Unit) error {
		volumes, err := d.volumes(u)
		for _, volume := range volumes {
			own, host := volume.Text("name"), volume.Text("host_path")
			suffixed := func(name string) string {
				if enabled := volume.Raw("is_preview_suffix_enabled"); enabled == nil || apiwrite.Bool(enabled) {
					return withPreviewSuffix(name, d.pullRequest)
				}
				return name
			}
			source := host
			if source == "" {
				source = own
			}
			mounts = append(mounts, suffixed(source)+":"+volume.Text("mount_path"))
			if !php.Truthy(host) {
				name := suffixed(own)
				names.Set(name, php.Map("name", name, "external", yes(volume, "is_external") && name == own))
			}
		}
		return err
	})
	return mounts, names
}

func (d *deployment) fileMounts() (mounts []string) {
	for _, volume := range d.fileStorages() {
		source := volume.Text("fs_path")
		if d.pullRequest != 0 {
			source = dockerconf.PreviewStoragePath(storages.Workdir(d.application), volume, d.fileStoragePullRequest())
		}
		mounts = append(mounts, source+":"+volume.Text("mount_path"))
	}
	return mounts
}

// gpuReservation is gpuDeviceReservation().
func (d *deployment) gpuReservation(options *php.Array) *php.Array {
	device := php.Map("capabilities", php.List("gpu"))
	if driver := trim(d.setting.Text("gpu_driver")); driver != "" {
		device.Set("driver", driver)
	}
	var ids []string
	for id := range strings.SplitSeq(d.setting.Text("gpu_device_ids"), ",") {
		if id = trim(id); id != "" {
			ids = append(ids, id)
		}
	}
	if count := trim(d.setting.Text("gpu_count")); count == "all" {
		device.Set("count", count)
	} else if count != "" {
		device.Set("count", php.Int(count))
	} else if len(ids) > 0 {
		device.Set("device_ids", php.Strings(ids...))
	}
	if options.Len() > 0 {
		device.Set("options", options)
	}
	return device
}

// gpuOptions is parseGpuOptions(). It gives false for options that are not a list of key=value lines or a YAML mapping.
func gpuOptions(text string) (options *php.Array, valid bool) {
	options = php.NewArray()
	if text = trim(text); text == "" {
		return options, true
	}
	parsed, err := yaml.Parse(text, yaml.DefaultMaxAliases)
	if mapping, ok := parsed.(*php.Array); ok && err == nil && mapping.Len() > 0 && !mapping.IsList() {
		for _, key := range mapping.Keys() {
			value := mapping.Get(key)
			switch value := value.(type) {
			case bool:
				options.Set(php.String(key), map[bool]string{true: "true", false: "false"}[value])
				continue
			}
			if !php.IsScalar(value) {
				return php.NewArray(), false
			}
			options.Set(php.String(key), php.String(value))
		}
		return options, true
	}
	for _, line := range strings.Split(anyBreak.Replace(text), "\n") {
		if line = trim(line); line == "" {
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found || trim(key) == "" {
			return php.NewArray(), false
		}
		options.Set(trim(key), trim(value))
	}
	return options, true
}

var (
	labelLine   = regexp.MustCompile(`\r\n|\n|\r`)
	bracketHost = regexp.MustCompile("Host\\(`\\[([0-9A-Fa-f:.]+)\\]`\\)")
)

// containerLabels are the proxy labels and the labels of Coolify. It also saves the custom labels as PHP does.
func (d *deployment) containerLabels() []string {
	app := d.application
	var labels []string
	var primary string // The network of the main destination.
	open := func(read func(opened *application.Application) error) {
		d.tx(func(u *apiwrite.Unit) error {
			opened, err := application.Open(u, app)
			if err != nil {
				return err
			}
			primary = opened.Destination.Text("network")
			return read(opened)
		})
	}
	generated := func(preview *apiwrite.Record) (labels []string) {
		open(func(opened *application.Application) (err error) {
			labels, err = opened.LabelsFor(preview)
			return err
		})
		return labels
	}
	open(func(*application.Application) error { return nil })
	if stored := app.Text("custom_labels"); php.Truthy(stored) {
		text, ok := dns.DecodeLabels(stored)
		if !ok {
			if text = stored; isBase64(stored) {
				text = strings.Join(generated(nil), "\n")
			}
		}
		for _, label := range labelLine.Split(text, -1) {
			if !strings.HasPrefix(label, "coolify.") {
				labels = append(labels, label)
			}
		}
		d.saveCustomLabels(text)
		d.saveCustomLabels(strings.Join(labels, "\n"))
	} else if yes(d.setting, "is_container_label_readonly_enabled") {
		labels = generated(d.preview)
	} else if d.pullRequest == 0 {
		throw(&exception{class: "ErrorException", message: "Undefined variable $labels"})
	}
	if d.pullRequest != 0 {
		labels = append(generated(d.preview), previewLabels(app.Text("custom_labels"))...)
	}
	network := d.destination.Text("network")
	for i, label := range labels {
		if label == "caddy_ingress_network="+primary {
			label = "caddy_ingress_network=" + network
		}
		label = bracketHost.ReplaceAllStringFunc(label, func(host string) string {
			address := bracketHost.FindStringSubmatch(host)[1]
			if parsed, err := netip.ParseAddr(address); err != nil || !parsed.Is6() {
				return host
			}
			return "Host(`" + address + "`)"
		})
		if yes(d.setting, "is_container_label_escape_enabled") {
			label = strings.ReplaceAll(label, "$", "$$")
		}
		labels[i] = label
	}
	var project, environment string
	d.check(d.DB.QueryRowContext(d.ctx, "SELECT p.name,e.name FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1", app.Raw("environment_id")).Scan(&project, &environment))
	return append(labels, compose.DefaultLabels(d.Instance.Version, app.UUID(), project, app.Text("name"), environment, int(d.pullRequest))...)
}

func (d *deployment) saveCustomLabels(text string) {
	d.check(d.application.Set("custom_labels", encode(text)))
	d.tx(func(u *apiwrite.Unit) error { return u.Save(d.application) })
}

// isBase64 is isBase64Encoded().
func isBase64(text string) bool {
	decoded, err := base64.StdEncoding.DecodeString(text)
	return err == nil && encode(string(decoded)) == text
}

// previewLabels is previewCustomLabels(): the labels of the user that do not configure the proxy or Coolify.
func previewLabels(stored string) (labels []string) {
	if php.Blank(stored) {
		return nil
	}
	text, ok := dns.DecodeLabels(stored)
	if !ok {
		text = stored
	}
	for _, label := range labelLine.Split(text, -1) {
		label = trim(label)
		if key := php.StrTrim(variableName(label)); key != "" && !reservedLabel(key) {
			labels = append(labels, label)
		}
	}
	return labels
}
