package services

import (
	"errors"
	"net"
	"net/http"
	"slices"
	"strings"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/activity"
	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/composestore"
	"app/internal/config"
	"app/internal/containerlogs"
	"app/internal/dbstart"
	"app/internal/dns"
	"app/internal/domains"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/redaction"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/sqltext"
	"app/internal/stopping"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

// PartAction is the handler of an action on the part of the service in the route.
func PartAction(run func(*resources.Page, *apiwrite.Record) (*webauth.Response, error)) webauth.Handler {
	return resources.Action("", func(p *resources.Page) (*webauth.Response, error) {
		part, err := partOf(p)
		if err != nil {
			return nil, err
		}
		return run(p, part)
	})
}

// partOf finds the application or the database of the service in the route.
func partOf(p *resources.Page) (*apiwrite.Record, error) {
	for _, kind := range []string{"service_application", "service_database"} {
		parts, err := p.Unit.List(kind, "id", "service_id=$1 AND uuid=$2", p.Record.ID(), p.Params["stack_service_uuid"])
		if err != nil {
			return nil, err
		}
		if len(parts) > 0 {
			return parts[0], nil
		}
	}
	return nil, webauth.Missing("ServiceDatabase")
}

func isDatabase(part *apiwrite.Record) bool { return part.Model.Type == "service_database" }

// authorizePart is the policy of a part. It drops the reason of the policy of the service.
func authorizePart(p *resources.Page, ability string) error {
	allowed, err := p.Can(ability)
	if err == nil && !allowed {
		return webauth.Forbidden
	}
	return err
}

// statusText is formatContainerStatus().
func statusText(status string) string {
	if strings.HasPrefix(status, "Proxy") {
		return apiwrite.Headline(status)
	}
	parts := strings.Split(status, ":")
	name := apiwrite.Headline(parts[0])
	switch {
	case strings.HasSuffix(status, ":excluded") && len(parts) == 3:
		return name + " (" + parts[1] + ", excluded)"
	case strings.HasSuffix(status, ":excluded"):
		return name + " (excluded)"
	case len(parts) >= 2:
		return name + " (" + parts[1] + ")"
	}
	return name
}

func statusType(status string) string {
	switch {
	case strings.Contains(status, "running") && !strings.Contains(status, "starting") && !strings.Contains(status, "unhealthy"):
		return "success"
	case strings.Contains(status, "running"), strings.Contains(status, "starting"), strings.Contains(status, "degraded"):
		return "warning"
	}
	return "error"
}

// partForm is ServiceStackResourceController::formState(). fqdn is not a field of the dialog.
func partForm(part *apiwrite.Record) *apiwrite.Map {
	flag := func(field string, fallback bool) bool {
		if value := part.Get(field); value != nil {
			return apiwrite.Bool(value)
		}
		return fallback
	}
	form := apiwrite.M("humanName", part.Get("human_name"), "description", part.Get("description"), "image", part.Get("image"),
		"excludeFromStatus", flag("exclude_from_status", false), "publicPort", nil, "publicPortTimeout", 3600, "isPublic", false,
		"isLogDrainEnabled", flag("is_log_drain_enabled", false), "maxRestartCount", 0, "fqdn", nil, "isGzipEnabled", false, "isStripprefixEnabled", false,
		"certificateResolverMode", "server", "certificateResolverName", nil)
	if isDatabase(part) {
		form.Set("publicPort", part.Get("public_port"))
		form.Set("publicPortTimeout", part.Get("public_port_timeout"))
		form.Set("isPublic", flag("is_public", false))
		return form
	}
	if urls := composestore.EditableURLs(part); urls != nil {
		form.Set("fqdn", *urls)
	}
	form.Set("isGzipEnabled", flag("is_gzip_enabled", true))
	form.Set("isStripprefixEnabled", flag("is_stripprefix_enabled", true))
	switch resolver := part.Get("traefik_certificate_resolver"); {
	case apiwrite.Blank(resolver):
	case resolver == "none":
		form.Set("certificateResolverMode", "none")
	default:
		form.Set("certificateResolverMode", "custom")
		form.Set("certificateResolverName", resolver)
	}
	if limit := part.Get("max_restart_count"); limit != nil {
		form.Set("maxRestartCount", limit)
	}
	return form
}

var specificServices = []string{"quay.io/minio/minio", "minio/minio", "ghcr.io/coollabsio/minio", "coollabsio/minio", "pgsty/silo", "docker.io/pgsty/silo", "svhd/logto", "dxflrs/garage"}

// partsProps are the containers of the service, applications first, with their settings dialogs.
func partsProps(p *resources.Page) ([]inertia.Props, error) {
	applications, databases, err := serviceParts(p)
	if err != nil {
		return nil, err
	}
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	deploy, err := p.Can("deploy")
	if err != nil {
		return nil, err
	}
	remove, err := p.Can("delete")
	if err != nil {
		return nil, err
	}
	server, err := resourcepage.Of(p).Server(p.Unit)
	if err != nil {
		return nil, err
	}
	traefik, resolver, zone := false, "none", "UTC"
	if server != nil {
		state, err := serverstate.Load(p.Unit.Ctx, p.Unit.Tx, server.ID)
		if err != nil {
			return nil, err
		}
		traefik = state != nil && state.ProxyType() == "TRAEFIK"
		settings, err := models.SettingsOf(p.Unit.Ctx, server.ID)
		if err != nil {
			return nil, err
		}
		if settings != nil {
			if own := phpvalue.OrEmpty(settings.TraefikCertificateResolver); phpvalue.Filled(own) {
				resolver = own
			}
			if own := settings.ServerTimezone; own != "" {
				zone = own
			}
		}
	}
	member := p.User.TeamByID(p.TeamID)
	list := []inertia.Props{}
	for _, part := range slices.Concat(applications, databases) {
		application := !isDatabase(part)
		link := func(name string) string { return p.Link("stack."+name, "stack_service_uuid", part.UUID()) }
		status, kind, name := part.Text("status"), "database", part.Text("name")
		if application {
			kind = "application"
		}
		if apiwrite.Bool(part.Get("human_name")) {
			name = part.Text("human_name")
		}
		var limit, backups, manage any
		if application && strings.HasPrefix(status, "exited") && apiwrite.Bool(part.Get("restart_limit_reached")) {
			limit = max(apiwrite.Int(part.Get("restart_count")), apiwrite.Int(part.Get("max_restart_count")))
		}
		if !application && (hasBackups(part) || apiwrite.Bool(part.Get("is_migrated"))) {
			backups = p.Link("volume-backups.index")
		}
		if application && apiwrite.Bool(part.Get("fqdn")) && update {
			manage = p.Link("domains")
		}
		form := partForm(part)
		count := 0
		if application {
			for domain := range strings.SplitSeq(apiwrite.String(form.Get("fqdn")), ",") {
				if apiwrite.Bool(strings.TrimSpace(domain)) {
					count++
				}
			}
		}
		shown := inertia.Props{}
		for _, field := range form.Keys() {
			if field != "fqdn" && !(application && slices.Contains([]string{"publicPort", "publicPortTimeout", "isPublic"}, field)) {
				shown = append(shown, inertia.P(field, form.Get(field))...)
			}
		}
		image, _, _ := strings.Cut(part.Text("image"), ":")
		legacy := slices.Contains(specificServices, image) && apiwrite.Int(p.Record.Get("compose_parsing_version")) < 3
		var public, logs any
		if !application && apiwrite.Bool(part.Get("is_public")) {
			address, err := publicAddress(p, server)
			if err != nil {
				return nil, err
			}
			public = address + ":" + part.Text("public_port")
			if server != nil {
				logs = inertia.P("container", part.UUID()+"-proxy", "timezone", zone, "maxLines", containerlogs.MaxViewerLines, "canExportRawLogs", member != nil && member.Admin(),
					"urls", inertia.P("logs", link("proxy-logs"), "copy", link("proxy-logs.copy"), "download", link("proxy-logs.download")))
			}
		}
		list = append(list, inertia.P("id", part.ID(), "uuid", part.UUID(), "type", kind, "name", apiwrite.Headline(name), "confirmationName", apiwrite.Headline(part.Text("name")),
			"image", part.Get("image"), "status", statusText(status), "statusType", statusType(status), "isRunning", strings.Contains(status, "running"),
			"isRemovedFromCompose", apiwrite.Bool(part.Get("is_removed_from_compose")), "configurationRequired", apiwrite.Bool(part.Get("configuration_required")),
			"description", part.Get("description"), "restartLimit", limit, "backupsUrl", backups, "domainsUrl", manage, "canRestart", deploy,
			"settings", inertia.P("form", shown, "canUpdate", update, "canDelete", remove, "imageRequired", !apiwrite.Blank(part.Get("image")),
				"showDomainSummary", application && !legacy, "domainCount", count, "domainsUrl", p.Link("domains")+"?stack_service_uuid="+part.UUID(),
				"gzipLocked", application && strings.Contains(part.Text("image"), "pocketbase"), "showCertificateResolver", application && traefik,
				"serverCertificateResolver", resolver, "publicUrl", public, "proxyLogs", logs),
			"urls", inertia.P("save", link("save"), "restart", link("restart"), "publicAccess", link("public-access"), "delete", link("delete"), "convert", link("convert"))))
	}
	return list, nil
}

// hasBackups is ServiceDatabase::isBackupSolutionAvailable().
func hasBackups(part *apiwrite.Record) bool {
	if !apiwrite.Blank(part.Get("custom_type")) {
		return true
	}
	kind := compose.DatabaseTypeOfImage(part.Text("image"))
	return slices.ContainsFunc([]string{"mysql", "postgres", "postgis", "mariadb", "mongo", "cassandra"}, func(name string) bool { return strings.Contains(kind, name) })
}

// publicAddress is the host of getServiceDatabaseUrl().
func publicAddress(p *resources.Page, server *models.Server) (string, error) {
	address := ""
	if server != nil {
		address = server.IP
	}
	if config.Get().Local() {
		address = "localhost"
	} else if server != nil && server.ID == 0 {
		err := p.Unit.Tx.QueryRowContext(p.Unit.Ctx, "SELECT COALESCE(NULLIF(public_ipv4,''),NULLIF(public_ipv6,''),'localhost') FROM instance_settings WHERE id=0").Scan(&address)
		if err != nil {
			return "", err
		}
	}
	if ip := net.ParseIP(address); ip != nil && ip.To4() == nil {
		address = "[" + address + "]"
	}
	return address, nil
}

func RestartPart(p *resources.Page, part *apiwrite.Record) (*webauth.Response, error) {
	if err := p.Authorize("deploy"); err != nil {
		return nil, err
	}
	server, err := serviceServer(p)
	if err != nil {
		return nil, err
	}
	commands := []string{"docker restart " + remote.Quote(part.Text("name")+"-"+p.Record.UUID())}
	if isDatabase(part) {
		if _, err := activity.Start(p.Unit, server, commands, activity.Options{}); err != nil {
			return nil, err
		}
		return resources.Success(p.Context, "Service database restarted successfully.")
	}
	if _, err := p.Unit.Remote.Run(p.Unit.Ctx, server, commands, remote.Opts{}); err != nil {
		if message, ok := resourcepage.Shown(err); ok {
			return resources.Error(p.Context, phpvalue.EscapeHTML(message))
		}
		return nil, err
	}
	return resources.Success(p.Context, "Service application restarted successfully.")
}

func validatePart(data apiwrite.Input, imageRequired bool, only ...string) error {
	image := "nullable"
	if imageRequired {
		image = "required"
	}
	rules := []apiwrite.FieldRules{
		apiwrite.F("humanName", "nullable"), apiwrite.F("description", "nullable"), apiwrite.F("excludeFromStatus", "required|boolean"),
		apiwrite.F("publicPort", "nullable|required_if:isPublic,true|integer|min:1|max:65535"), apiwrite.F("publicPortTimeout", "nullable|integer|min:1"),
		apiwrite.F("isPublic", "required|boolean"), apiwrite.F("isLogDrainEnabled", "required|boolean"), apiwrite.F("maxRestartCount", "integer|min:0"),
		apiwrite.F("fqdn", "nullable"), apiwrite.F("isGzipEnabled", "nullable|boolean"), apiwrite.F("isStripprefixEnabled", "nullable|boolean"),
		apiwrite.F("certificateResolverMode", "required|in:server,none,custom"),
		apiwrite.F("image", image),
	}
	if data.Get("certificateResolverMode") == "custom" {
		rules = slices.Insert(rules, len(rules)-1, apiwrite.F("certificateResolverName", "required", "string", "max:255", "regex:/^[A-Za-z0-9_-]+$/", "not_in:none"))
	}
	if len(only) > 0 {
		rules = slices.DeleteFunc(rules, func(rule apiwrite.FieldRules) bool { return !slices.Contains(only, rule.Name) })
	}
	errs := data.Validate(apiwrite.Messages{"publicPort.required_if": "The Public Port is required when the database is public.",
		"attributes.certificateResolverMode": "certificate resolver", "attributes.certificateResolverName": "certificate resolver name"}, rules...)
	if errs.Any() {
		return webauth.Errors(errs)
	}
	return nil
}

func SavePart(p *resources.Page, part *apiwrite.Record) (*webauth.Response, error) {
	data, in := partForm(part), p.Form()
	for _, field := range data.Keys() {
		if field != "fqdn" && in.Has(field) {
			data.Set(field, in.Get(field))
		}
	}
	if isDatabase(part) {
		return saveDatabasePart(p, part, apiwrite.Input{Map: data})
	}
	return saveApplicationPart(p, part, apiwrite.Input{Map: data}, in)
}

// parsePart is generateDockerCompose(): the parse after a save. Its error is one more toast.
func parsePart(p *resources.Page) ([]resources.Toast, error) {
	if err := p.Authorize("update"); err != nil {
		return refused(err)
	}
	var unwritten *composestore.FilesError
	err := p.Unit.Savepoint(func() error {
		if _, err := composestore.ParseService(p.Unit, p.Record); !errors.As(err, &unwritten) {
			return err
		}
		return nil // PHP keeps the rows of the parse.
	})
	if unwritten != nil {
		err = unwritten.Err
	}
	return refused(err)
}

func refused(err error) ([]resources.Toast, error) {
	if err == nil {
		return nil, nil
	}
	if message, ok := resourcepage.Refusal(err); ok {
		return []resources.Toast{resourcepage.Failure(phpvalue.EscapeHTML(message))}, nil
	}
	return nil, err
}

func saveApplicationPart(p *resources.Page, part *apiwrite.Record, data, in apiwrite.Input) (*webauth.Response, error) {
	imageRequired := !apiwrite.Blank(part.Get("image"))
	records := dns.New(p.Unit).Resource(p.Record, p.TeamID, resourcepage.UsesTeamCredentials(p))
	own := dns.HostnamesOf(part)
	hostnames, err := records.Hostnames()
	if err != nil {
		return nil, err
	}
	toasts := []resources.Toast{}
	fail := func(err error) (*webauth.Response, error) {
		more, err := refused(err)
		if err != nil {
			return nil, err
		}
		return resourcepage.Answer(p.Context, nil, append(toasts, more...)...)
	}
	if err := authorizePart(p, "update"); err != nil {
		return fail(err)
	}
	if errs := data.Validate(nil, apiwrite.F("fqdn", apiwrite.RulesOf("applicationDomainRules()")...)); errs.Any() {
		return fail(webauth.Errors(errs))
	}
	if err := validatePart(data, imageRequired, "certificateResolverMode", "certificateResolverName"); err != nil {
		return fail(err)
	}
	fqdn := compose.NormalizeDomains(data.Text("fqdn"))
	warned := fqdn != nil && resourcepage.SslipWarned(*fqdn)
	if warned {
		toasts = append(toasts, resources.Toast{Type: "warning", Title: "Warning", Text: resourcepage.SslipWarning})
	}
	composestore.SetEditableURLs(part, fqdn)
	var resolver any
	switch data.Text("certificateResolverMode") {
	case "none":
		resolver = "none"
	case "custom":
		resolver = data.Get("certificateResolverName")
	}
	if apiwrite.Int(part.Get("max_restart_count")) != apiwrite.Int(data.Get("maxRestartCount")) || part.Get("max_restart_count") == nil {
		if err := part.Set("restart_limit_reached", false); err != nil {
			return nil, err
		}
	}
	if !in.Boolean("forceSaveDomains", false) {
		var wanted []string
		if text := part.Text("fqdn"); !apiwrite.Blank(text) {
			wanted = strings.Split(text, ",")
		}
		conflicts, err := domains.ResourceConflicts(p.Unit, wanted, part, p.TeamID, resourcepage.ConflictViewer{Context: p.Context})
		if err != nil {
			return nil, err
		}
		if len(conflicts) > 0 {
			return resourcepage.Answer(p.Context, inertia.P("domainConflicts", conflicts), toasts...)
		}
	}
	// The dialog cannot change the domains, so no port of them needs a confirmation (portRequiresConfirmation()).
	if err := validatePart(data, imageRequired); err != nil {
		return fail(err)
	}
	for _, pair := range [][2]any{{"human_name", data.Get("humanName")}, {"description", data.Get("description")}, {"image", data.Get("image")},
		{"exclude_from_status", data.Get("excludeFromStatus")}, {"is_log_drain_enabled", data.Get("isLogDrainEnabled")}, {"is_gzip_enabled", data.Get("isGzipEnabled")},
		{"is_stripprefix_enabled", data.Get("isStripprefixEnabled")}, {"traefik_certificate_resolver", resolver}, {"max_restart_count", data.Get("maxRestartCount")}} {
		if err := part.Set(pair[0].(string), pair[1]); err != nil {
			return nil, err
		}
	}
	if err := resourcepage.StorePart(p, part); err != nil {
		return nil, err
	}
	if err := records.QueueReleaseOfRemoved(part, own, p.TeamID); err != nil {
		return nil, err
	}
	if _, err := records.QueueAutomatic(hostnames); err != nil {
		return nil, err
	}
	if err := resourcepage.UpdatePartCompose(p, part); err != nil {
		return fail(err)
	}
	if strings.Contains(part.Text("fqdn"), ",") {
		toasts = append(toasts, resources.Toast{Type: "warning", Title: "Warning", Text: resourcepage.ManyDomains})
	} else if !warned {
		toasts = append(toasts, resourcepage.Success("Service saved."))
	}
	more, err := parsePart(p)
	if err != nil {
		return nil, err
	}
	return resourcepage.Answer(p.Context, inertia.P("saved", true), append(toasts, more...)...)
}

func orNothing(value any) any {
	if apiwrite.Bool(value) {
		return value
	}
	return nil
}

func saveDatabasePart(p *resources.Page, part *apiwrite.Record, data apiwrite.Input) (*webauth.Response, error) {
	err := authorizePart(p, "update")
	if err == nil {
		err = validatePart(data, !apiwrite.Blank(part.Get("image")))
	}
	if err == nil {
		taken, err := p.PortTaken(part, apiwrite.Bool(data.Get("isPublic")), data.Get("publicPort"))
		if err != nil {
			return nil, err
		}
		if taken {
			return resources.Error(p.Context, resources.PortInUse(data.Get("publicPort")))
		}
		for _, pair := range [][2]any{{"human_name", data.Get("humanName")}, {"description", data.Get("description")}, {"image", data.Get("image")},
			{"exclude_from_status", data.Get("excludeFromStatus")}, {"public_port", orNothing(data.Get("publicPort"))}, {"public_port_timeout", orNothing(data.Get("publicPortTimeout"))},
			{"is_public", data.Get("isPublic")}, {"is_log_drain_enabled", data.Get("isLogDrainEnabled")}} {
			if err := part.Set(pair[0].(string), pair[1]); err != nil {
				return nil, err
			}
		}
		if err := resourcepage.StorePart(p, part); err != nil {
			return nil, err
		}
		err = resourcepage.UpdatePartCompose(p, part)
	}
	toasts, err := refused(err)
	if err != nil {
		return nil, err
	}
	if len(toasts) == 0 {
		toasts = append(toasts, resourcepage.Success("Database saved."))
	}
	more, err := parsePart(p)
	if err != nil {
		return nil, err
	}
	return resourcepage.Answer(p.Context, inertia.P("saved", true), append(toasts, more...)...)
}

// setPublic is UpdateServiceDatabasePublicAccess.
func setPublic(p *resources.Page, part *apiwrite.Record, public bool, port, timeout any) error {
	if err := part.Fill(apiwrite.M("is_public", public, "public_port", orNothing(port), "public_port_timeout", orNothing(timeout))); err != nil {
		return err
	}
	if err := resourcepage.StorePart(p, part, "is_public", public, "public_port", part.Get("public_port")); err != nil {
		return err
	}
	return p.Unit.Commit()
}

func PublishPart(p *resources.Page, part *apiwrite.Record) (*webauth.Response, error) {
	if !isDatabase(part) {
		return nil, webauth.NotFound
	}
	if err := authorizePart(p, "update"); err != nil {
		return nil, err
	}
	in, err := resourcepage.Validate(p.Context, apiwrite.F("isPublic", "required|boolean"), apiwrite.F("publicPort", "nullable"), apiwrite.F("publicPortTimeout", "nullable"))
	if err != nil {
		return nil, err
	}
	public, port, timeout := in.Boolean("isPublic", false), in.Get("publicPort"), part.Get("public_port_timeout")
	if public {
		if !apiwrite.Bool(port) {
			return resources.Error(p.Context, "Public port is required.")
		}
		if !strings.HasPrefix(part.Text("status"), "running") {
			return resources.Error(p.Context, "Database must be started to be publicly accessible.")
		}
		taken, err := p.PortTaken(part, public, port)
		if err != nil {
			return nil, err
		}
		if taken {
			return resources.Error(p.Context, resources.PortInUse(port))
		}
	}
	env, err := resourcepage.Environment(p.Context)
	if err != nil {
		return nil, err
	}
	if err := setPublic(p, part, public, port, timeout); err != nil {
		return nil, err
	}
	message := "Database is no longer publicly accessible."
	if public {
		message = "Database is now publicly accessible."
		proxy, loadErr := dbstart.LoadServiceDatabase(p, dbstart.Deps{Env: env}, part.ID())
		if loadErr != nil {
			return nil, loadErr
		}
		if err = (dbstart.Deps{Env: env}).StartProxy(p, proxy); err == nil && !apiwrite.Bool(proxy.Get("is_public")) {
			return resources.Error(p.Context, resources.PortInUse(port))
		}
	} else {
		err = stopPartProxy(p, env, part)
	}
	if err != nil {
		text, ok := resourcepage.Shown(err)
		if !ok {
			text = err.Error()
		}
		if err := setPublic(p, part, !public, port, timeout); err != nil {
			return nil, err
		}
		return resources.Error(p.Context, phpvalue.EscapeHTML(text))
	}
	return resources.Success(p.Context, message)
}

// A deleted server is absent from the service relation, even while its settings still say it is usable.
func partServer(p *resources.Page, env *serverstate.Env) (*stopping.Server, error) {
	if p.Record.Raw("server_id") == nil {
		return nil, nil
	}
	server, err := stopping.LoadServer(p, env.DB, apiwrite.Int(p.Record.Raw("server_id")), false)
	if server != nil && server.TeamID != p.TeamID {
		return nil, webauth.NotFound
	}
	return server, err
}

// stopPartProxy is StopDatabaseProxy.
func stopPartProxy(p *resources.Page, env *serverstate.Env, part *apiwrite.Record) error {
	server, err := partServer(p, env)
	if err != nil {
		return err
	}
	if server == nil {
		return resourcepage.ErrServerGone
	}
	return stopping.Deps{Env: env}.DatabaseProxy(p, part.UUID(), server)
}

func servicePage(p *resources.Page) string { return p.Link("configuration") }

// removePartContainer is DeleteService::removeSubresourceContainer(). It tells whether the container is gone.
func removePartContainer(p *resources.Page, part *apiwrite.Record) (bool, error) {
	env, err := resourcepage.Environment(p.Context)
	if err != nil {
		return false, err
	}
	server, err := partServer(p, env)
	if err != nil || server == nil || !env.Functional(server.Server) {
		return false, err
	}
	kind := "application"
	if isDatabase(part) {
		kind = "database"
	}
	typed := "label=coolify.service.subType=" + kind
	script := "container_ids=$({ " + strings.Join(stopping.OwnerCommands("service", p.Record.UUID(), []string{"label=coolify.service.subUuid=" + part.UUID(), typed},
		[]string{"label=com.docker.compose.service=" + part.Text("name"), typed}, "{{.ID}}"), "; ") + `; } | sort -u); [ -z "$container_ids" ] || docker rm -f $container_ids`
	commands := []string{"sh -c " + remote.Quote(script)}
	if isDatabase(part) {
		commands = append(commands, stopping.RemoveCommand(part.UUID()+"-proxy"))
	}
	if _, err := p.Unit.Remote.Run(p.Unit.Ctx, server.Server.Server, commands, remote.Opts{}); err != nil {
		p.Unit.Remote.Log.Warn("Could not remove the container of a service part; it is removed when the service starts again.",
			"service_uuid", p.Record.UUID(), "subresource_uuid", part.UUID(), "server_uuid", server.UUID, "error", remote.Redact(err.Error(), nil, nil))
		return false, p.Unit.Ctx.Err()
	}
	if isDatabase(part) {
		stopping.Deps{Env: env}.RemoveProxyFolders(p.Unit.Ctx, server.Server, p.Record.UUID(), part.UUID())
	}
	return true, nil
}

func DeletePart(p *resources.Page, part *apiwrite.Record) (*webauth.Response, error) {
	if err := authorizePart(p, "delete"); err != nil {
		return nil, err
	}
	password, _ := p.Form().Get("password").(string)
	if err := p.EnsurePassword(password); err != nil {
		return nil, err
	}
	removed, err := removePartContainer(p, part)
	if err != nil {
		return nil, err
	}
	if err := p.Unit.Delete(part); err != nil {
		return nil, err
	}
	if err := resourcepage.AuditPart(p, "deleted", part, "container_removed", removed); err != nil {
		return nil, err
	}
	label := "Application"
	if isDatabase(part) {
		label = "Database"
	}
	shown := webshell.HtmlToast("success", label+" deleted.")
	if !removed {
		shown = webshell.HtmlToast("warning", label+" deleted from Coolify. The server does not respond, so its container is removed when the service starts again.")
	}
	return p.JSON(http.StatusOK, inertia.P("toast", shown, "redirect", servicePage(p)))
}

func ConvertPart(p *resources.Page, part *apiwrite.Record) (*webauth.Response, error) {
	if err := authorizePart(p, "update"); err != nil {
		return nil, err
	}
	target, table, message := "service_database", sqltext.SQL("service_databases"), "A database with this name already exists."
	if isDatabase(part) {
		target, table, message = "service_application", "service_applications", "An application with this name already exists."
	}
	taken, err := p.Unit.Exists(table+" WHERE service_id=$1 AND name=$2 AND deleted_at IS NULL", p.Record.ID(), part.Text("name"))
	if err != nil {
		return nil, err
	}
	if taken {
		return p.JSON(http.StatusUnprocessableEntity, inertia.P("message", message))
	}
	if isDatabase(part) {
		env, err := resourcepage.Environment(p.Context)
		if err != nil {
			return nil, err
		}
		if apiwrite.Bool(part.Get("is_public")) {
			if err := stopPartProxy(p, env, part); err != nil {
				if text, ok := resourcepage.Shown(err); ok {
					return p.JSON(http.StatusUnprocessableEntity, inertia.P("message", text))
				}
				return nil, err
			}
		}
		// A private database can have proxy files from the time when it was public.
		server, err := partServer(p, env)
		if err != nil {
			return nil, err
		}
		if server != nil && env.Functional(server.Server) {
			stopping.Deps{Env: env}.RemoveProxyFolders(p, server.Server, p.Record.UUID(), part.UUID())
		}
	}
	converted, err := p.Unit.Create(target, apiwrite.M("name", part.Get("name"), "human_name", part.Get("human_name"), "description", part.Get("description"),
		"exclude_from_status", part.Get("exclude_from_status"), "is_log_drain_enabled", part.Get("is_log_drain_enabled"), "image", part.Get("image"),
		"service_id", p.Record.ID(), "is_migrated", true))
	if err != nil {
		return nil, err
	}
	if err := p.Unit.Delete(part); err != nil {
		return nil, err
	}
	if err := resourcepage.AuditPart(p, "converted_to_"+strings.TrimPrefix(target, "service_"), part, target+"_uuid", converted.UUID()); err != nil {
		return nil, err
	}
	return p.JSON(http.StatusOK, inertia.P("redirect", servicePage(p)))
}

// logServer is the server of the proxy logs of a database. It is nil when it does not work.
func logServer(p *resources.Page, part *apiwrite.Record) (*serverstate.Server, error) {
	if !isDatabase(part) {
		return nil, webauth.NotFound
	}
	if err := p.Authorize("update"); err != nil {
		return nil, err
	}
	server, err := serverstate.Load(p, p.Unit.Tx, apiwrite.Int(p.Record.Raw("server_id")))
	if err != nil {
		return nil, err
	}
	if server == nil || server.TeamID != p.TeamID {
		return nil, webauth.NotFound
	}
	env, err := resourcepage.Environment(p.Context)
	if err != nil || !env.Functional(server) {
		return nil, err
	}
	return server, nil
}

func PartLogs(p *resources.Page, part *apiwrite.Record) (*webauth.Response, error) {
	lines := containerlogs.RequestedLines(p.Form().Get("lines"))
	server, err := logServer(p, part)
	if err != nil {
		return nil, err
	}
	if server == nil {
		return p.JSON(http.StatusOK, inertia.P("logs", "", "lines", lines))
	}
	since, _ := p.Form().Get("since").(string)
	flags, ok := containerlogs.SinceFlags(since)
	if !ok {
		flags = "-n " + containerlogs.Tail(lines) + " -t"
	}
	logs, err := containerlogs.View(p, p.Unit.Remote, server.Server, server.IsSwarm(), part.UUID()+"-proxy", flags, containerlogs.MaxDisplay, true)
	if err != nil {
		return nil, err
	}
	return p.JSON(http.StatusOK, inertia.P("logs", logs, "lines", lines))
}

// PartLogsExport gives the text to copy or to download. Only a team admin can get it with the secrets of the service.
func PartLogsExport(download bool) func(*resources.Page, *apiwrite.Record) (*webauth.Response, error) {
	return func(p *resources.Page, part *apiwrite.Record) (*webauth.Response, error) {
		in, err := resourcepage.Validate(p.Context, apiwrite.F("hide_secrets", "nullable|boolean"))
		if err != nil {
			return nil, err
		}
		server, err := logServer(p, part)
		if err != nil {
			return nil, err
		}
		if server == nil {
			return p.JSON(http.StatusOK, inertia.P("logs", ""))
		}
		timestamps, flags, limit := in.Boolean("timestamps", true), "", containerlogs.MaxDownload
		if !download {
			flags, limit = "-n "+containerlogs.Tail(containerlogs.RequestedLines(p.Form().Get("lines"))), containerlogs.MaxDisplay
		}
		if timestamps {
			flags += " -t"
		}
		logs, err := containerlogs.View(p, p.Unit.Remote, server.Server, server.IsSwarm(), part.UUID()+"-proxy", flags, limit, timestamps)
		if err != nil {
			return nil, err
		}
		if member := p.User.TeamByID(p.TeamID); in.Boolean("hide_secrets", true) || member == nil || !member.Admin() {
			owner, err := redaction.Load(p.Unit.Ctx, p.Unit.Tx, p.Record.Model.Class, p.Record.ID())
			if err != nil {
				return nil, err
			}
			remote, err := owner.Resolver(p.Unit)
			if err != nil {
				return nil, err
			}
			secrets, err := owner.LogSecretsWith(redaction.LogOptions{Remote: remote})
			if err != nil {
				return nil, err
			}
			logs = secrets.Redact(logs)
		}
		return p.JSON(http.StatusOK, inertia.P("logs", logs))
	}
}

// OpenPart sends the old page of a stack part to the General section of the service, which opens the settings in a dialog.
func OpenPart(c *webauth.Context, u *apiwrite.Unit) (*webauth.Response, error) {
	p, err := resources.Open(c, u)
	if err != nil {
		return nil, err
	}
	if err := p.Authorize("view"); err != nil {
		return nil, err
	}
	parameters := []string{"project_uuid", p.Params["project_uuid"], "environment_uuid", p.Params["environment_uuid"], "service_uuid", p.Params["service_uuid"]}
	target := c.Path("project.service.configuration", parameters...)
	if c.Query("ui") == "svelte" {
		target += "?ui=svelte"
	}
	return c.Redirect(target), nil
}
