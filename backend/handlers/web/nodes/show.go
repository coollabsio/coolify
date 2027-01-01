package nodes

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodeadmin"
	"app/internal/nodelink"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/models"
)

const validatePodman = "command -v podman >/dev/null && command -v systemctl >/dev/null && systemctl is-active --quiet podman.socket && test -S /run/podman/podman.sock && podman info --format json"

// Show is NodePageController::show() for Node/General.
func Show(c *webauth.Context) (*webauth.Response, error) {
	// An Inertia partial reload belongs to the team of the page, which can differ from the session team.
	poll := c.R.Header.Get("X-Inertia-Partial-Component") != ""
	node, err := find(c, c.Params["node_uuid"], !poll)
	if err != nil {
		return nil, err
	}
	layout, err := layoutProps(c, node)
	if err != nil {
		return nil, err
	}
	update := admin(c, node.TeamID)
	props := inertia.P("title", phpvalue.Shorten(node.Name, 24)+" | Server | Coolify")
	props = append(props, layout...)
	props = append(props, inertia.P(
		"canUpdate", update, "canManageSentinel", update,
		"timezones", inertia.Lazy(func() (any, error) { return apiwrite.Timezones(), nil }),
		"form", inertia.Lazy(func() (any, error) { return formProps(node), nil }),
		"overview", inertia.Lazy(func() (any, error) { return overviewProps(node), nil }),
		"lastImageCleanup", inertia.Lazy(func() (any, error) { return lastImageCleanup(c, node) }),
		"builds", inertia.Lazy(func() (any, error) { return buildsProps(c, node) }),
		"gpu", inertia.Lazy(func() (any, error) { return gpuProps(node), nil }),
		"actionUrl", c.Path("node.general.actions", "node_uuid", node.UUID, "action", "__action__"),
	)...)
	return c.Render("Node/General", props)
}

// formProps is NodeGeneralData::formValues() with the settings of the connection form.
func formProps(node *models.Node) inertia.Props {
	settings, _ := node.Settings.Decode().(*apiwrite.Map)
	if settings == nil {
		settings = apiwrite.M()
	}
	setting := func(key string, fallback any) any {
		if settings.Has(key) {
			return settings.Get(key)
		}
		return fallback
	}
	var description any
	if node.Description != nil {
		description = *node.Description
	}
	var memory, cpu, cache any
	if node.BuildMemoryLimitBytes != nil {
		memory = phpvalue.Round(float64(*node.BuildMemoryLimitBytes)/(1<<30), 2)
	}
	if node.BuildCPULimitMillis != nil {
		cpu = float64(*node.BuildCPULimitMillis) / 1000
	}
	if node.BuildCacheBytes != nil {
		cache = *node.BuildCacheBytes / (1 << 30)
	}
	return inertia.P(
		"connection", inertia.P(
			"name", node.Name, "description", description, "ip", node.IP, "user", node.User, "port", node.Port,
			"settings", inertia.P(
				"connection_timeout", setting("connection_timeout", int64(10)),
				"server_timezone", setting("server_timezone", "UTC"),
				"wildcard_domain", setting("wildcard_domain", nil),
			),
		),
		"imageCleanup", inertia.P("frequency", node.ImageCleanupFrequency, "threshold", node.ImageCleanupThreshold),
		"buildLimits", inertia.P("concurrent_builds", node.ConcurrentBuilds, "memory_limit_gb", memory, "cpu_limit", cpu, "cache_gb", cache),
		"gpuEnabled", node.IsGPUEnabled,
	)
}

// overviewProps is NodeGeneralData::overview() and the overview part of NodeGeneralPage::props().
func overviewProps(node *models.Node) inertia.Props {
	metadata := clusternode.Metadata(node)
	text := func(key string) string {
		if metadata.Has(key) {
			return apiwrite.String(metadata.Get(key))
		}
		return "Unknown"
	}
	memory := "Unknown"
	if value := metadata.Get("memory_bytes"); value != nil {
		memory = strconv.FormatFloat(phpvalue.Round(apiwrite.Float(value)/1073741824, 1), 'f', -1, 64) + " GB"
	}
	runtime := "Unknown"
	if value := metadata.Get("container_runtime"); apiwrite.Bool(value) {
		runtime = phpvalue.UCFirst(apiwrite.String(value))
		if version := metadata.Get("container_runtime_version"); apiwrite.Bool(version) {
			runtime += " " + apiwrite.String(version)
		}
	}
	var logs any
	if !node.IsUsable && node.ValidationLogs != nil && apiwrite.Filled(*node.ValidationLogs) {
		logs = *node.ValidationLogs
	}
	var privateIP any
	if node.WireGuardIP != nil && apiwrite.Bool(*node.WireGuardIP) {
		privateIP = *node.WireGuardIP
	}
	slow := false
	if value, ok := metadata.Get("runtime_events").(string); ok && value == "unavailable" {
		slow = true
	}
	return inertia.P(
		"isUsable", node.IsUsable,
		"validationLogs", logs,
		"isCrashDetectionSlow", slow,
		"details", inertia.P(
			"Hostname", text("hostname"),
			"Operating system", text("os"),
			"Architecture", text("arch"),
			"Kernel", text("kernel"),
			"CPU cores", text("cpus"),
			"Memory", memory,
			"Container runtime", runtime,
			"Sentinel version", text("sentinel_version"),
			"Up since", text("uptime_since"),
		),
		"privateIp", privateIP,
	)
}

// lastImageCleanup is NodeGeneralData::lastImageCleanup().
func lastImageCleanup(c *webauth.Context, node *models.Node) (any, error) {
	cleanup, err := models.First[models.NodeOperation](c, "id DESC", "node_id=$1 AND command_type=$2", node.ID, nodeadmin.ImageCleanupCommand)
	if err != nil || cleanup == nil {
		return nil, err
	}
	when := ""
	if cleanup.CreatedAt != nil {
		when = phptime.Ago(*cleanup.CreatedAt, c.App.Now())
	}
	details := ""
	if cleanup.Status == clusternode.Succeeded {
		result, _ := cleanup.Result.Decode().(*apiwrite.Map)
		containers, _ := result.Get("removed_containers").([]any)
		details = fmt.Sprintf(" Freed %s, removed %d images and %d build containers, kept %d images.",
			phpvalue.FormatBytes(float64(apiwrite.Int(result.Get("freed_bytes")))),
			apiwrite.Int(result.Get("removed_images_count")),
			len(containers),
			apiwrite.Int(result.Get("kept_images")))
	} else if cleanup.Error != nil && apiwrite.Filled(*cleanup.Error) {
		details = " " + *cleanup.Error
	}
	return fmt.Sprintf("Last cleanup: %s, %s.%s", cleanup.Status, when, details), nil
}

// buildsProps is the builds part of NodeGeneralPage::props().
func buildsProps(c *webauth.Context, node *models.Node) (inertia.Props, error) {
	metadata := clusternode.Metadata(node)
	supported, _ := clusternode.Supports(node, "image.build.concurrent.v1")
	var memory any
	if value := metadata.Get("builder_memory_limit_bytes"); apiwrite.Filled(value) {
		memory = phpvalue.FormatBytes(float64(apiwrite.Int(value)))
	}
	replace, _ := metadata.Get("builder_replace_pending").(bool)
	var sum int64
	if err := c.App.DB.QueryRowContext(c, `SELECT COALESCE(SUM(concurrent_builds),0) FROM nodes`).Scan(&sum); err != nil {
		return nil, err
	}
	return inertia.P("supportsConcurrentBuilds", supported, "memoryLimit", memory, "isReplacePending", replace, "hasManyBuildSlots", sum >= 3), nil
}

// gpuProps is the gpu part of NodeGeneralPage::props().
func gpuProps(node *models.Node) inertia.Props {
	metadata := clusternode.Metadata(node)
	devices := []any{}
	if value := metadata.Get("gpu_cdi_devices"); value != nil {
		switch list := value.(type) {
		case []any:
			devices = list
		case *apiwrite.Map:
			for _, key := range list.Keys() {
				devices = append(devices, list.Get(key))
			}
		default:
			devices = append(devices, value)
		}
	}
	return inertia.P("check", metadata.Get("gpu_cdi_check"), "devices", devices)
}

// GeneralAction is the action() method of NodeGeneralPage for the actions that Go serves.
func GeneralAction(c *webauth.Context) (*webauth.Response, error) {
	node, err := find(c, c.Params["node_uuid"], false)
	if err != nil {
		return nil, err
	}
	if !admin(c, node.TeamID) {
		return nil, webauth.Forbidden
	}
	switch c.Params["action"] {
	case "connection":
		return saveConnection(c, node)
	case "validate":
		return validateNode(c, node)
	case "refresh":
		return refreshNode(c, node)
	case "image-cleanup":
		return saveImageCleanup(c, node)
	case "cleanup-images":
		return cleanupImagesNow(c, node)
	case "build-limits":
		return saveBuildLimits(c, node)
	case "gpu":
		return saveGpu(c, node)
	}
	return nil, webauth.NotFound
}

func actionAnswer(c *webauth.Context, succeeded bool, toasts ...resources.Toast) (*webauth.Response, error) {
	return resources.Toasts(c, inertia.P("succeeded", succeeded), toasts...)
}

func successToast(text string) resources.Toast {
	return resources.Toast{Type: "success", Title: "Success", Text: phpvalue.EscapeHTML(text)}
}

func errorToast(text string) resources.Toast {
	return resources.Toast{Type: "error", Title: "Error", Text: phpvalue.EscapeHTML(text)}
}

func actionError(c *webauth.Context, err error) (*webauth.Response, error) {
	var failure *nodelink.Failure
	switch {
	case errors.Is(err, nodelink.ErrUnsupported):
		return actionAnswer(c, false, errorToast("Upgrade Sentinel on this server and try again."))
	case errors.Is(err, nodelink.ErrOffline), errors.Is(err, nodelink.ErrOutcomeUnknown), errors.Is(err, context.DeadlineExceeded):
		return actionAnswer(c, false, errorToast("Sentinel on this server does not answer. Try again."))
	case errors.As(err, &failure):
		return actionAnswer(c, false, errorToast(failure.Message))
	}
	if text, ok := webaction.Message(err); ok {
		return actionAnswer(c, false, errorToast(text))
	}
	return nil, err
}

// saveConnection is NodePageActions::saveConnection().
func saveConnection(c *webauth.Context, node *models.Node) (*webauth.Response, error) {
	in := c.Form()
	errs := in.Validate(nil,
		apiwrite.F("connection.name", "required", "string", "max:255"),
		apiwrite.F("connection.description", "nullable", "string", "max:255"),
		apiwrite.F("connection.ip", "required", "string", apiwrite.RuleFunc(apiwrite.ValidServerIP)),
		apiwrite.F("connection.user", "required", "string", "regex:/^[a-z_][a-z0-9_-]*[$]?$/i", "max:255"),
		apiwrite.F("connection.port", "required", "integer", "min:1", "max:65535"),
		apiwrite.F("connection.settings.connection_timeout", "required", "integer", "min:1", "max:300"),
		apiwrite.F("connection.settings.server_timezone", "required", "timezone:all"),
		apiwrite.F("connection.settings.wildcard_domain", "nullable", "url:http,https", "max:255"),
	)
	if errs.Any() {
		return nil, webauth.Errors(errs)
	}
	connection, _ := in.Get("connection").(*apiwrite.Map)
	inputSettings, _ := connection.Get("settings").(*apiwrite.Map)
	err := c.Write(func(u *apiwrite.Unit) error {
		current, err := models.Lock[models.Node](u.Ctx, node.ID)
		if err != nil {
			return err
		}
		if current == nil || current.TeamID != node.TeamID {
			return webauth.Missing("Node")
		}
		settings := apiwrite.M()
		if old, ok := current.Settings.Decode().(*apiwrite.Map); ok {
			for _, key := range old.Keys() {
				settings.Set(key, old.Get(key))
			}
		}
		for _, key := range []string{"connection_timeout", "server_timezone", "wildcard_domain"} {
			if inputSettings.Has(key) {
				settings.Set(key, inputSettings.Get(key))
			}
		}
		changes := apiwrite.M(
			"name", connection.Get("name"),
			"ip", strings.Trim(apiwrite.String(connection.Get("ip")), "[]"),
			"user", connection.Get("user"),
			"port", apiwrite.Int(connection.Get("port")),
			"settings", settings,
		)
		if connection.Has("description") {
			changes.Set("description", connection.Get("description"))
		}
		return models.Update(u.Ctx, current, changes)
	})
	if err != nil {
		return actionError(c, err)
	}
	return actionAnswer(c, true, successToast("Connection settings saved."))
}

// validateNode reads Podman over SSH. The connection of Sentinel decides if the server is reachable, so this does not change that.
func validateNode(c *webauth.Context, node *models.Node) (*webauth.Response, error) {
	script := validatePodman
	if node.User != "root" {
		script = "printf %s " + remote.Quote(base64.StdEncoding.EncodeToString([]byte(validatePodman))) + " | base64 -d | bash"
	}
	out, err := c.Acting().Remote.Run(c, clusternode.SSH(node), []string{script}, remote.Opts{IgnoreErrors: true})
	if err != nil {
		return actionError(c, err)
	}
	if out.Null {
		return actionAnswer(c, false, errorToast("Podman does not answer on this server, or Coolify cannot connect to it over SSH."))
	}
	var parsed any
	usable := json.Unmarshal([]byte(out.Text), &parsed) == nil && parsed != nil
	var logs any
	if !usable {
		logs = "Podman or its API socket is not available."
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		current, err := models.Lock[models.Node](u.Ctx, node.ID)
		if err != nil {
			return err
		}
		if current == nil || current.TeamID != node.TeamID {
			return webauth.Missing("Node")
		}
		return models.Update(u.Ctx, current, apiwrite.M("is_usable", usable, "validation_logs", logs))
	})
	if err != nil {
		return actionError(c, err)
	}
	if !usable {
		return actionAnswer(c, false, errorToast(fmt.Sprint(logs)))
	}
	return actionAnswer(c, true, successToast("Server validation completed."))
}

// refreshNode is NodePageActions::refreshInformation().
func refreshNode(c *webauth.Context, node *models.Node) (*webauth.Response, error) {
	ctx, cancel := context.WithTimeout(c, 12*time.Second)
	defer cancel()
	if err := clusternode.RefreshInformation(ctx, c.Acting(), clusternode.Link(), node); err != nil {
		return actionError(c, err)
	}
	return actionAnswer(c, true, successToast("Server details refreshed."))
}

// saveImageCleanup is NodePageActions::saveImageCleanup().
func saveImageCleanup(c *webauth.Context, node *models.Node) (*webauth.Response, error) {
	in := c.Form()
	if err := webaction.Validate(in, nil,
		apiwrite.F("imageCleanup.frequency", "required", "string", "max:100"),
		apiwrite.F("imageCleanup.threshold", "required", "integer", "min:1", "max:100"),
	); err != nil {
		return nodeActionError(c, err)
	}
	imageCleanup, _ := in.Get("imageCleanup").(*apiwrite.Map)
	if imageCleanup == nil {
		imageCleanup = apiwrite.M()
	}
	frequency := apiwrite.String(imageCleanup.Get("frequency"))
	if !apiwrite.ValidateCron(frequency) {
		return nodeActionError(c, nodeadmin.Refusal("The image cleanup frequency is not a valid cron expression."))
	}
	threshold := apiwrite.Int(imageCleanup.Get("threshold"))
	err := c.Write(func(u *apiwrite.Unit) error {
		current, err := models.Lock[models.Node](u.Ctx, node.ID)
		if err != nil {
			return err
		}
		if current == nil || current.TeamID != node.TeamID {
			return webauth.Missing("Node")
		}
		return models.Update(u.Ctx, current, apiwrite.M("image_cleanup_frequency", frequency, "image_cleanup_threshold", threshold))
	})
	if err != nil {
		return nodeActionError(c, err)
	}
	return actionAnswer(c, true, successToast("Image cleanup settings saved."))
}

// cleanupImagesNow is NodePageActions::cleanupImages().
func cleanupImagesNow(c *webauth.Context, node *models.Node) (*webauth.Response, error) {
	var operation *models.NodeOperation
	var created bool
	err := c.Write(func(u *apiwrite.Unit) error {
		var err error
		operation, created, err = nodeadmin.QueueImageCleanup(u, node, &c.User.ID, "manual")
		if err != nil {
			return err
		}
		if created {
			u.Dispatch(nodeadmin.ImageCleanupJob(operation.ID))
		}
		return nil
	})
	if err != nil {
		return nodeActionError(c, err)
	}
	text := "Image cleanup queued."
	if !created {
		text = "An image cleanup is already queued or running."
	}
	return actionAnswer(c, true, successToast(text))
}

// saveBuildLimits is NodePageActions::saveBuildLimits().
func saveBuildLimits(c *webauth.Context, node *models.Node) (*webauth.Response, error) {
	in := c.Form()
	limits, _ := in.Get("buildLimits").(*apiwrite.Map)
	if limits == nil {
		limits = apiwrite.M()
	}
	err := c.Write(func(u *apiwrite.Unit) error {
		_, _, errs, err := nodeadmin.SetBuildLimits(u, node, apiwrite.Input{Map: limits})
		if err != nil {
			return err
		}
		if errs != nil && errs.Any() {
			return webaction.InvalidForm{Errors: errs}
		}
		return nil
	})
	if err != nil {
		return nodeActionError(c, err)
	}
	return actionAnswer(c, true, successToast("Build settings saved."))
}

// saveGpu is NodePageActions::saveGpu().
func saveGpu(c *webauth.Context, node *models.Node) (*webauth.Response, error) {
	enabled := c.Form().Boolean("gpuEnabled", false)
	err := c.Write(func(u *apiwrite.Unit) error {
		current, err := models.Lock[models.Node](u.Ctx, node.ID)
		if err != nil {
			return err
		}
		if current == nil || current.TeamID != node.TeamID {
			return webauth.Missing("Node")
		}
		return models.Update(u.Ctx, current, apiwrite.M("is_gpu_enabled", enabled))
	})
	if err != nil {
		return nodeActionError(c, err)
	}
	text := "GPU workloads are allowed on this server."
	if !enabled {
		text = "GPU workloads are not allowed on this server. Running GPU containers keep running until their next deploy."
	}
	return actionAnswer(c, true, successToast(text))
}
