package webdeployments

import (
	"errors"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"app/internal/activity"
	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/composestore"
	"app/internal/containerlogs"
	"app/internal/dbstart"
	"app/internal/dns"
	"app/internal/dockerconf"
	"app/internal/domains"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/redaction"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/stopping"
	"app/internal/webauth"
	"app/internal/webresource"
)

func init() {
	for name, run := range map[string]func(*webresource.Page, *apiwrite.Record) (*webauth.Response, error){
		"save": savePart, "restart": restartPart, "public-access": publishPart, "delete": deletePart, "convert": convertPart,
		"proxy-logs": partLogs, "proxy-logs.copy": partLogsExport(false), "proxy-logs.download": partLogsExport(true),
	} {
		webresource.AddAction(onlyService, "stack."+name, webresource.Action("", func(p *webresource.Page) (*webauth.Response, error) {
			part, err := partOf(p)
			if err != nil {
				return nil, err
			}
			return run(p, part)
		}))
	}
}

// partOf finds the application or the database of the service in the route.
func partOf(p *webresource.Page) (*apiwrite.Record, error) {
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
func authorizePart(p *webresource.Page, ability string) error {
	allowed, err := p.Can(ability)
	if err == nil && !allowed {
		return webauth.Forbidden
	}
	return err
}

func auditPart(p *webresource.Page, action string, part *apiwrite.Record, more ...any) error {
	kind := part.Model.Type
	return p.Unit.Audit("ui."+kind+"."+action, apiwrite.M(append([]any{"team_id", p.TeamID, "service_uuid", p.Record.UUID(), "service_name", p.Record.Get("name"),
		kind + "_uuid", part.UUID(), kind + "_name", part.Get("name")}, more...)...))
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
	case strings.Contains(status, "running") && !strings.Contains(status, "starting"):
		return "success"
	case strings.Contains(status, "starting"), strings.Contains(status, "degraded"):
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
func partsProps(p *webresource.Page) ([]inertia.Props, error) {
	applications, databases, err := serviceParts(p)
	if err != nil {
		return nil, err
	}
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	remove, err := p.Can("delete")
	if err != nil {
		return nil, err
	}
	server, err := of(p).server(p.Unit)
	if err != nil {
		return nil, err
	}
	traefik, resolver, zone := false, "none", "UTC"
	if server != nil {
		state, err := serverstate.Load(p.Unit.Ctx, p.Unit.Tx, server.ID())
		if err != nil {
			return nil, err
		}
		traefik = state != nil && state.ProxyType() == "TRAEFIK"
		settings, err := p.Unit.ServerSettings(server.ID())
		if err != nil {
			return nil, err
		}
		if settings != nil {
			if own := settings.Text("traefik_certificate_resolver"); phpvalue.Filled(own) {
				resolver = own
			}
			if own := settings.Text("server_timezone"); own != "" {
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
			"description", part.Get("description"), "restartLimit", limit, "backupsUrl", backups, "domainsUrl", manage, "canRestart", update,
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
func publicAddress(p *webresource.Page, server *apiwrite.Record) (string, error) {
	address := ""
	if server != nil {
		address = server.Text("ip")
	}
	if dockerconf.Dev() {
		address = "localhost"
	} else if server != nil && server.ID() == 0 {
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

func restartPart(p *webresource.Page, part *apiwrite.Record) (*webauth.Response, error) {
	if err := p.Authorize("update"); err != nil {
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
		return webresource.Success(p.Context, "Service database restarted successfully.")
	}
	if _, err := p.Unit.Remote.Run(p.Unit.Ctx, server, commands, remote.Opts{}); err != nil {
		if message, ok := shown(err); ok {
			return webresource.Error(p.Context, e(message))
		}
		return nil, err
	}
	return webresource.Success(p.Context, "Service application restarted successfully.")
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

func savePart(p *webresource.Page, part *apiwrite.Record) (*webauth.Response, error) {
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
func parsePart(p *webresource.Page) ([]toast, error) {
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

func refused(err error) ([]toast, error) {
	if err == nil {
		return nil, nil
	}
	if message, ok := refusal(err); ok {
		return []toast{failure(e(message))}, nil
	}
	return nil, err
}

func saveApplicationPart(p *webresource.Page, part *apiwrite.Record, data, in apiwrite.Input) (*webauth.Response, error) {
	imageRequired := !apiwrite.Blank(part.Get("image"))
	records := dns.New(p.Unit).Resource(p.Record, p.TeamID, teamWide(p))
	own := dns.HostnamesOf(part)
	hostnames, err := records.Hostnames()
	if err != nil {
		return nil, err
	}
	toasts := []toast{}
	fail := func(err error) (*webauth.Response, error) {
		more, err := refused(err)
		if err != nil {
			return nil, err
		}
		return answer(p.Context, nil, append(toasts, more...)...)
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
	warned := fqdn != nil && sslipWarned(*fqdn)
	if warned {
		toasts = append(toasts, toast{Type: "warning", Title: "Warning", Text: sslipWarning})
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
		conflicts, err := domains.ResourceConflicts(p.Unit, wanted, part, p.TeamID, conflictViewer{p.Context})
		if err != nil {
			return nil, err
		}
		if len(conflicts) > 0 {
			return answer(p.Context, inertia.P("domainConflicts", conflicts), toasts...)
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
	if err := storePart(p, part); err != nil {
		return nil, err
	}
	if err := records.QueueReleaseOfRemoved(part, own, p.TeamID); err != nil {
		return nil, err
	}
	if _, err := records.QueueAutomatic(hostnames); err != nil {
		return nil, err
	}
	if err := updatePartCompose(p, part); err != nil {
		return fail(err)
	}
	if strings.Contains(part.Text("fqdn"), ",") {
		toasts = append(toasts, toast{Type: "warning", Title: "Warning", Text: manyDomains})
	} else if !warned {
		toasts = append(toasts, success("Service saved."))
	}
	more, err := parsePart(p)
	if err != nil {
		return nil, err
	}
	return answer(p.Context, inertia.P("saved", true), append(toasts, more...)...)
}

const manyDomains = "Some services do not support multiple domains, which can lead to problems and is NOT RECOMMENDED.<br><br>Only use multiple domains if you know what you are doing."

const sslipWarning = "Your configuration is saved, but sslip domain with https is <span class='dark:text-red-500 text-red-500 font-bold'>NOT</span> recommended, because Let's Encrypt servers with this public domain are rate limited (SSL certificate validation will fail). <br><br>Use your own domain instead."

// conflictViewer finds what the user may see in the domain conflicts.
type conflictViewer struct{ c *webauth.Context }

func (v conflictViewer) Sees(place domains.Place) (bool, error) {
	allowed, err := v.c.AccessTo(place.Team)
	return err == nil && allowed.Allows("read", place.Project, place.Environment, place.Resource), err
}

func (v conflictViewer) Link(kind string, place domains.Place) string {
	return v.c.RouteURL("project."+kind+".configuration", "project_uuid", place.Project, "environment_uuid", place.Environment, kind+"_uuid", place.Resource)
}

// storePart saves a part and records its changed fields.
func storePart(p *webresource.Page, part *apiwrite.Record, more ...any) error {
	// PHP compares the saved image with itself (BaseModel::image()), so a new image is not in the audit event.
	changed := slices.DeleteFunc(part.ChangedFields(), func(field string) bool { return field == "image" })
	if err := p.Unit.Save(part); err != nil {
		return err
	}
	if len(changed) > 0 {
		if err := auditPart(p, "updated", part, append([]any{"changed_fields", changed}, more...)...); err != nil {
			return err
		}
	}
	return p.Unit.Refresh(part)
}

// updatePartCompose is updateCompose(). PHP changes another copy of the service, so p.Record keeps the previous image
// for the parse that follows.
func updatePartCompose(p *webresource.Page, part *apiwrite.Record) error {
	service, err := p.Unit.Load("service", "id=$1", p.Record.ID())
	if err != nil {
		return err
	}
	store, err := composestore.LoadService(p.Unit, service)
	if err != nil {
		return err
	}
	return store.UpdateCompose(store.Part(part))
}

func orNothing(value any) any {
	if apiwrite.Bool(value) {
		return value
	}
	return nil
}

func saveDatabasePart(p *webresource.Page, part *apiwrite.Record, data apiwrite.Input) (*webauth.Response, error) {
	err := authorizePart(p, "update")
	if err == nil {
		err = validatePart(data, !apiwrite.Blank(part.Get("image")))
	}
	if err == nil {
		for _, pair := range [][2]any{{"human_name", data.Get("humanName")}, {"description", data.Get("description")}, {"image", data.Get("image")},
			{"exclude_from_status", data.Get("excludeFromStatus")}, {"public_port", orNothing(data.Get("publicPort"))}, {"public_port_timeout", orNothing(data.Get("publicPortTimeout"))},
			{"is_public", data.Get("isPublic")}, {"is_log_drain_enabled", data.Get("isLogDrainEnabled")}} {
			if err := part.Set(pair[0].(string), pair[1]); err != nil {
				return nil, err
			}
		}
		if err := storePart(p, part); err != nil {
			return nil, err
		}
		err = updatePartCompose(p, part)
	}
	toasts, err := refused(err)
	if err != nil {
		return nil, err
	}
	if len(toasts) == 0 {
		toasts = append(toasts, success("Database saved."))
	}
	more, err := parsePart(p)
	if err != nil {
		return nil, err
	}
	return answer(p.Context, inertia.P("saved", true), append(toasts, more...)...)
}

// setPublic is UpdateServiceDatabasePublicAccess.
func setPublic(p *webresource.Page, part *apiwrite.Record, public bool, port, timeout any) error {
	if err := part.Fill(apiwrite.M("is_public", public, "public_port", orNothing(port), "public_port_timeout", orNothing(timeout))); err != nil {
		return err
	}
	if err := storePart(p, part, "is_public", public, "public_port", part.Get("public_port")); err != nil {
		return err
	}
	return p.Unit.Commit()
}

func publishPart(p *webresource.Page, part *apiwrite.Record) (*webauth.Response, error) {
	if !isDatabase(part) {
		return nil, webauth.NotFound
	}
	if err := authorizePart(p, "update"); err != nil {
		return nil, err
	}
	in, err := validate(p.Context, apiwrite.F("isPublic", "required|boolean"), apiwrite.F("publicPort", "nullable"), apiwrite.F("publicPortTimeout", "nullable"))
	if err != nil {
		return nil, err
	}
	public, port, timeout := in.Boolean("isPublic", false), in.Get("publicPort"), part.Get("public_port_timeout")
	if public {
		if !apiwrite.Bool(port) {
			return webresource.Error(p.Context, "Public port is required.")
		}
		if !strings.HasPrefix(part.Text("status"), "running") {
			return webresource.Error(p.Context, "Database must be started to be publicly accessible.")
		}
	}
	env, err := environment(p.Context)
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
			return webresource.Error(p.Context, e("Public port "+apiwrite.String(port)+" is already in use on the server."))
		}
	} else {
		err = stopPartProxy(p, env, part)
	}
	if err != nil {
		text, ok := shown(err)
		if !ok {
			text = err.Error()
		}
		if err := setPublic(p, part, !public, port, timeout); err != nil {
			return nil, err
		}
		return webresource.Error(p.Context, e(text))
	}
	return webresource.Success(p.Context, message)
}

// stopPartProxy is StopDatabaseProxy.
func stopPartProxy(p *webresource.Page, env *serverstate.Env, part *apiwrite.Record) error {
	server, err := stopping.LoadServer(p, env.DB, apiwrite.Int(p.Record.Raw("server_id")), false)
	if err != nil {
		return err
	}
	return stopping.Deps{Env: env}.DatabaseProxy(p, part.UUID(), server)
}

func servicePage(p *webresource.Page) string { return p.Link("configuration") }

// removePartContainer is DeleteService::removeSubresourceContainer(). It tells whether the container is gone.
func removePartContainer(p *webresource.Page, part *apiwrite.Record) (bool, error) {
	env, err := environment(p.Context)
	if err != nil {
		return false, err
	}
	server, err := serverstate.Load(p, p.Unit.Tx, apiwrite.Int(p.Record.Raw("server_id")))
	if err != nil || server == nil || !env.Functional(server) {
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
	if _, err := p.Unit.Remote.Run(p.Unit.Ctx, server.Server, commands, remote.Opts{}); err != nil {
		return false, p.Unit.Ctx.Err()
	}
	return true, nil
}

func deletePart(p *webresource.Page, part *apiwrite.Record) (*webauth.Response, error) {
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
	if err := auditPart(p, "deleted", part, "container_removed", removed); err != nil {
		return nil, err
	}
	label := "Application"
	if isDatabase(part) {
		label = "Database"
	}
	shown := inertia.P("type", "success", "title", "Success", "description", label+" deleted.")
	if !removed {
		shown = inertia.P("type", "warning", "title", "Warning", "description", label+" deleted from Coolify. The server does not respond, so its container is removed when the service starts again.")
	}
	return p.JSON(http.StatusOK, inertia.P("toast", shown, "redirect", servicePage(p)))
}

func convertPart(p *webresource.Page, part *apiwrite.Record) (*webauth.Response, error) {
	if err := authorizePart(p, "update"); err != nil {
		return nil, err
	}
	target, table, message := "service_database", "service_databases", "A database with this name already exists."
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
	if isDatabase(part) && apiwrite.Bool(part.Get("is_public")) {
		env, err := environment(p.Context)
		if err != nil {
			return nil, err
		}
		if err := stopPartProxy(p, env, part); err != nil {
			if text, ok := shown(err); ok {
				return p.JSON(http.StatusUnprocessableEntity, inertia.P("message", text))
			}
			return nil, err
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
	if err := auditPart(p, "converted_to_"+strings.TrimPrefix(target, "service_"), part, target+"_uuid", converted.UUID()); err != nil {
		return nil, err
	}
	return p.JSON(http.StatusOK, inertia.P("redirect", servicePage(p)))
}

// logServer is the server of the proxy logs of a database. It is nil when it does not work.
func logServer(p *webresource.Page, part *apiwrite.Record) (*serverstate.Server, error) {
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
	env, err := environment(p.Context)
	if err != nil || !env.Functional(server) {
		return nil, err
	}
	return server, nil
}

// logLines is the line count of the log viewer: -1 is every line.
func logLines(p *webresource.Page) int64 {
	lines, err := strconv.ParseInt(strings.TrimSpace(apiwrite.String(p.Form().Get("lines"))), 10, 64)
	switch {
	case err == nil && lines == -1:
		return -1
	case err != nil || lines <= 0:
		return 1000
	}
	return min(lines, containerlogs.MaxViewerLines)
}

func partLogs(p *webresource.Page, part *apiwrite.Record) (*webauth.Response, error) {
	lines := logLines(p)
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

// partLogsExport gives the text to copy or to download. Only a team admin can get it with the secrets of the service.
func partLogsExport(download bool) func(*webresource.Page, *apiwrite.Record) (*webauth.Response, error) {
	return func(p *webresource.Page, part *apiwrite.Record) (*webauth.Response, error) {
		in, err := validate(p.Context, apiwrite.F("hide_secrets", "nullable|boolean"))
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
			flags, limit = "-n "+containerlogs.Tail(logLines(p)), containerlogs.MaxDisplay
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
