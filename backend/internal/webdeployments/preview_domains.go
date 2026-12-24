package webdeployments

import (
	"context"
	"net/http"
	"regexp"
	"strconv"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/previews"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/stopping"
	"app/internal/webauth"
	"app/internal/webresource"
)

const unreadableCompose = "Compose configuration could not be parsed. Preview domains were not changed."

var domainPartRules = []apiwrite.FieldRules{
	apiwrite.F("parts", "nullable|array"), apiwrite.F("parts.scheme", "nullable|string|in:http,https"), apiwrite.F("parts.host", "nullable|string|max:2048"),
	apiwrite.F("parts.port", "nullable"), apiwrite.F("parts.path", "nullable|string|max:2048"),
}

// domainParts reads the parts of a domain that the form sent.
func domainParts(in apiwrite.Input) compose.DomainParts {
	parts, _ := in.Get("parts").(*apiwrite.Map)
	text := func(name string) string { return apiwrite.String(parts.Get(name)) }
	scheme := "https"
	if php.Lower(php.TrimSpace(text("scheme"))) == "http" {
		scheme = "http"
	}
	return compose.DomainParts{Scheme: scheme, Host: text("host"), Port: text("port"), Path: text("path")}
}

func invalidField(field, message string) error {
	errs := apiwrite.NewErrors()
	errs.Add(field, message)
	return webauth.Errors(errs)
}

func previewDomains(p *webresource.Page) (*webauth.Response, error) {
	in, err := validate(p.Context, append([]apiwrite.FieldRules{apiwrite.F("previewId", "required|integer"),
		apiwrite.F("action", "required|string|in:add,generate,update,regenerate,remove,check,poll"), apiwrite.F("key", "nullable|string|size:64"),
		apiwrite.F("service", "nullable|string"), apiwrite.F("force", "boolean"), apiwrite.F("checking", "nullable|array"), apiwrite.F("checking.*", "string|size:64"),
	}, domainPartRules...)...)
	if err != nil {
		return nil, err
	}
	action, ability := in.Text("action"), "update"
	if action == "poll" {
		ability = "view"
	}
	if err := p.Authorize(ability); err != nil {
		return nil, err
	}
	preview, err := findPreview(p, apiwrite.Int(in.Get("previewId")))
	if err != nil {
		return nil, err
	}
	if preview == nil {
		return nil, missingID("ApplicationPreview", apiwrite.Int(in.Get("previewId")))
	}
	editor, err := newPreviewEditor(p, preview)
	if err != nil {
		return nil, err
	}
	return map[string]func(*webresource.Page, *previewEditor, apiwrite.Input) (*webauth.Response, error){
		"add": addPreviewDomain, "generate": generatePreviewDomain, "update": updatePreviewDomain, "regenerate": regeneratePreviewHost,
		"remove": removePreviewDomain, "check": checkPreviewDomains, "poll": pollPreviewDomains,
	}[action](p, editor, in)
}

func addPreviewDomain(p *webresource.Page, editor *previewEditor, in apiwrite.Input) (*webauth.Response, error) {
	var service *string
	if editor.isCompose() {
		services, err := editor.shownServices()
		if err != nil {
			return nil, err
		}
		for _, name := range services {
			if in.Get("service") == name {
				service = &name
			}
		}
		if service == nil {
			return nil, invalidField("service", "Select a valid Compose service.")
		}
	}
	parts := domainParts(in)
	domain, refused := validDomain(parts)
	if refused != "" {
		return nil, invalidField("host", refused)
	}
	rows, err := editor.rows()
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if compose.DomainWithoutPort(row.url) == compose.DomainWithoutPort(domain) && sameService(row.service, service) {
			return nil, invalidField("host", "This domain is already configured.")
		}
	}
	if port := positivePort(parts.Port); !in.Boolean("force", false) && editor.needsConfirmation(port, nil, service) {
		return p.JSON(http.StatusOK, inertia.P("portWarning", port))
	}
	row := editor.row(domain, service, nil)
	if err := row.startCheck(); err != nil {
		return nil, err
	}
	saved, err := editor.persist(append(rows, row))
	if err != nil {
		return nil, err
	}
	if saved == nil {
		return webresource.Error(p.Context, unreadableCompose)
	}
	if err := editor.queueCheck(p, saved[len(saved)-1]); err != nil {
		return nil, err
	}
	return answer(p.Context, inertia.P("saved", true), success("Domain added. DNS check started."))
}

func generatePreviewDomain(p *webresource.Page, editor *previewEditor, in apiwrite.Input) (*webauth.Response, error) {
	done := func() (*webauth.Response, error) {
		return answer(p.Context, inertia.P("saved", true), success("Domain generated."))
	}
	service := in.Get("service")
	var rows []domainRow
	if editor.isCompose() {
		var err error
		if rows, err = editor.rows(); err != nil {
			return nil, err
		}
	}
	if !editor.isCompose() || service == nil && len(rows) == 0 {
		if err := previews.GenerateDomain(p.Unit, p.Record, editor.preview, compose.PreviewDomains{WithoutApplicationDomain: true}); err != nil {
			return nil, oldParser(err)
		}
		return done()
	}
	name := apiwrite.String(service)
	if service == nil {
		name = *rows[0].service
	}
	domains, err := editor.generatedDomains(name)
	if err != nil {
		return nil, err
	}
	for _, domain := range domains {
		exists := false
		for _, row := range rows {
			exists = exists || compose.DomainWithoutPort(row.url) == compose.DomainWithoutPort(domain) && *row.service == name
		}
		if !exists {
			rows = append(rows, editor.row(domain, &name, nil))
		}
	}
	saved, err := editor.persist(rows)
	if err != nil {
		return nil, err
	}
	if saved == nil {
		return webresource.Error(p.Context, unreadableCompose)
	}
	return done()
}

// find gives the index of the row with the status key, or -1.
func find(rows []domainRow, key string) int {
	for i, row := range rows {
		if row.key() == key {
			return i
		}
	}
	return -1
}

func updatePreviewDomain(p *webresource.Page, editor *previewEditor, in apiwrite.Input) (*webauth.Response, error) {
	rows, err := editor.rows()
	if err != nil {
		return nil, err
	}
	index := find(rows, in.Text("key"))
	if index < 0 {
		return answer(p.Context, nil)
	}
	row, parts := &rows[index], domainParts(in)
	domain, refused := validDomain(parts)
	if refused != "" {
		return nil, invalidField("host", refused)
	}
	port := positivePort(parts.Port)
	if !in.Boolean("force", false) && editor.needsConfirmation(port, editor.currentPort(row.url), row.service) {
		return p.JSON(http.StatusOK, inertia.P("portWarning", port))
	}
	before, after := compose.SplitDomain(row.url), compose.SplitDomain(domain)
	moved := before.Scheme != after.Scheme || php.Lower(before.Host) != php.Lower(after.Host)
	if after.Port == "" {
		if overrides := composestore.PortOverrides(editor.preview); overrides != nil {
			overrides.Delete(compose.DomainWithoutPort(row.url))
			overrides.Delete(compose.DomainWithoutPort(domain))
			if err := editor.setPorts(overrides); err != nil {
				return nil, err
			}
		}
	}
	row.url = domain
	if moved {
		if err := row.startCheck(); err != nil {
			return nil, err
		}
	}
	saved, err := editor.persist(rows)
	if err != nil {
		return nil, err
	}
	if saved == nil {
		return webresource.Error(p.Context, unreadableCompose)
	}
	if !moved {
		return answer(p.Context, inertia.P("saved", true), success("Domain updated."))
	}
	if err := editor.queueCheck(p, saved[index]); err != nil {
		return nil, err
	}
	return answer(p.Context, inertia.P("saved", true), success("Domain updated. DNS check started."))
}

var leadingWWW = regexp.MustCompile(`(?i)^www\.`)

func regeneratePreviewHost(p *webresource.Page, _ *previewEditor, in apiwrite.Input) (*webauth.Response, error) {
	server, err := of(p).server(p.Unit)
	if err != nil {
		return nil, err
	}
	if server == nil {
		return webresource.Error(p.Context, "No server found for this preview.")
	}
	host, err := randomHost(p, domainParts(in).Host)
	if err != nil {
		return nil, err
	}
	return p.JSON(http.StatusOK, inertia.P("host", orNil(host)))
}

// hostOf is parse_url($url, PHP_URL_HOST).
func hostOf(url string) string {
	parts, _ := phpvalue.ParseURL(url)
	return parts.Host
}

// randomHost is a new host on the wildcard domain of the server. It keeps a leading "www.".
func randomHost(p *webresource.Page, current string) (string, error) {
	id, err := apiwrite.NewPublicID()
	if err != nil {
		return "", err
	}
	text, err := previews.GenerateURL(p.Unit, p.Record, id)
	if err != nil {
		return "", err
	}
	host := hostOf(text)
	if host != "" && leadingWWW.MatchString(current) {
		return "www." + host, nil
	}
	return host, nil
}

func removePreviewDomain(p *webresource.Page, editor *previewEditor, in apiwrite.Input) (*webauth.Response, error) {
	rows, err := editor.rows()
	if err != nil {
		return nil, err
	}
	index := find(rows, in.Text("key"))
	if index < 0 {
		return p.JSON(http.StatusOK, []any{})
	}
	saved, err := editor.persist(append(rows[:index:index], rows[index+1:]...))
	if err != nil {
		return nil, err
	}
	if saved == nil {
		return confirmation(p, "error", "Error", unreadableCompose)
	}
	return confirmation(p, "success", "Success", "Domain removed.")
}

func checkPreviewDomains(p *webresource.Page, editor *previewEditor, in apiwrite.Input) (*webauth.Response, error) {
	rows, err := editor.rows()
	if err != nil {
		return nil, err
	}
	for i := range rows {
		if in.Filled("key") && i != find(rows, in.Text("key")) {
			continue
		}
		if err := rows[i].startCheck(); err != nil {
			return nil, err
		}
		if err := editor.persistStatuses(rows, rows[i].key()); err != nil {
			return nil, err
		}
		if err := editor.queueCheck(p, rows[i]); err != nil {
			return nil, err
		}
	}
	return answer(p.Context, nil)
}

func pollPreviewDomains(p *webresource.Page, editor *previewEditor, in apiwrite.Input) (*webauth.Response, error) {
	checking := map[string]bool{}
	switch list := in.Get("checking").(type) {
	case []any:
		for _, key := range list {
			checking[apiwrite.String(key)] = true
		}
	case *apiwrite.Map:
		for _, name := range list.Keys() {
			checking[apiwrite.String(list.Get(name))] = true
		}
	}
	rows, err := editor.rows()
	if err != nil {
		return nil, err
	}
	shownRows, toasts := []inertia.Props{}, []toast{}
	for _, row := range rows {
		shownRows = append(shownRows, row.props())
		if !checking[row.key()] || row.status == "checking" {
			continue
		}
		toasts = append(toasts, checkedToast(row.status, e(shownHost(row.url))))
	}
	return answer(p.Context, inertia.P("rows", shownRows), toasts...)
}

func shownHost(url string) string {
	if host := hostOf(url); host != "" {
		return host
	}
	return url
}

// checkedToast tells the result of a DNS check. The host is HTML.
func checkedToast(status, host string) toast {
	switch status {
	case "ok":
		return success("DNS is configured correctly for " + host + ".")
	case "failed":
		return failure("DNS is not configured for " + host + ". Review the required DNS record. If you changed it recently, DNS propagation can take some time, so please try again later.")
	}
	return toast{Type: "info", Title: "Info", Text: "DNS check skipped for " + host + "."}
}

var containerName = regexp.MustCompile(`\A[a-zA-Z0-9_.-]+\z`)

// stopPreviewContainers stops and removes the containers of a pull request.
func stopPreviewContainers(ctx context.Context, env *serverstate.Env, application, number int64) error {
	d := stopping.Deps{Env: env}
	app, err := stopping.LoadApplication(ctx, d, application)
	if err != nil {
		return err
	}
	if app == nil || app.Server == nil {
		return stopping.ErrNoServer
	}
	run := func(ignore bool, commands ...string) error {
		_, err := env.Remote.Run(ctx, app.Server.Server.Server, commands, remote.Opts{IgnoreErrors: ignore})
		return err
	}
	if app.Server.IsSwarm() {
		return run(false, "docker stack rm "+app.UUID+"-"+strconv.FormatInt(number, 10))
	}
	containers, err := d.ApplicationContainers(ctx, app.Server, app.UUID, number, false)
	if err != nil {
		return err
	}
	for _, container := range containers {
		name := container.Names
		if !containerName.MatchString(name) {
			name = remote.Quote(name)
		}
		if err := run(true, stopping.StopCommand(app.GracePeriod, name, app.Server.DockerVersion), "docker rm -f "+name); err != nil {
			return err
		}
	}
	return nil
}
