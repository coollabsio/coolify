package previews

import (
	"context"
	"net/http"
	"regexp"
	"strconv"

	"app/handlers/web/domains"
	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/previews"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/stopping"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

const unreadableCompose = "Compose configuration could not be parsed. Preview domains were not changed."

var domainPartRules = []apiwrite.FieldRules{
	apiwrite.F("parts", "nullable|array"), apiwrite.F("parts.scheme", "nullable|string|in:http,https"), apiwrite.F("parts.host", "nullable|string|max:2048"),
	apiwrite.F("parts.port", "nullable"), apiwrite.F("parts.path", "nullable|string|max:2048"),
}

func invalidField(field, message string) error {
	errs := apiwrite.NewErrors()
	errs.Add(field, message)
	return webauth.Errors(errs)
}

func ChangeDomains(p *resources.Page) (*webauth.Response, error) {
	in, err := resourcepage.Validate(p.Context, append([]apiwrite.FieldRules{apiwrite.F("previewId", "required|integer"),
		apiwrite.F("action", "required|string|in:add,generate,update,regenerate,remove,check,poll,dnsFinished"), apiwrite.F("event", "required_if:action,dnsFinished|array"), apiwrite.F("key", "nullable|string|size:64"),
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
		return nil, resourcepage.MissingID("ApplicationPreview", apiwrite.Int(in.Get("previewId")))
	}
	editor, err := newPreviewEditor(p, preview)
	if err != nil {
		return nil, err
	}
	return map[string]func(*resources.Page, *previewEditor, apiwrite.Input) (*webauth.Response, error){
		"add": addPreviewDomain, "generate": generatePreviewDomain, "update": updatePreviewDomain, "regenerate": regeneratePreviewHost,
		"remove": removePreviewDomain, "check": checkPreviewDomains, "poll": pollPreviewDomains, "dnsFinished": previewDNSFinished,
	}[action](p, editor, in)
}

func previewDNSFinished(p *resources.Page, editor *previewEditor, in apiwrite.Input) (*webauth.Response, error) {
	toast, ok, err := domains.PreviewResult(p, in.Get("event"), editor.preview.ID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return p.JSON(http.StatusOK, []any{})
	}
	rows, err := editor.rows()
	if err != nil {
		return nil, err
	}
	shown := []inertia.Props{}
	for _, r := range rows {
		shown = append(shown, r.props())
	}
	return resourcepage.Answer(p.Context, inertia.P("rows", shown), toast)
}

func addPreviewDomain(p *resources.Page, editor *previewEditor, in apiwrite.Input) (*webauth.Response, error) {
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
	parts := resourcepage.DomainParts(in)
	domain, refused := validDomain(parts)
	if refused != "" {
		return nil, invalidField("host", refused)
	}
	rows, err := editor.rows()
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if compose.DomainWithoutPort(row.url) == compose.DomainWithoutPort(domain) && resourcepage.SameService(row.service, service) {
			return nil, invalidField("host", "This domain is already configured.")
		}
	}
	if port := resourcepage.PositivePort(parts.Port); !in.Boolean("force", false) && editor.needsConfirmation(port, nil, service) {
		return p.JSON(http.StatusOK, inertia.P("portWarning", port))
	}
	row := editor.row(domain, service, nil)
	if err := row.startCheck(); err != nil {
		return nil, err
	}
	saved, err := editor.persist(append(rows, row), len(rows))
	if err != nil {
		return nil, err
	}
	if saved == nil {
		return resources.Error(p.Context, unreadableCompose)
	}
	if err := editor.queueCheck(p, saved[len(saved)-1]); err != nil {
		return nil, err
	}
	return resourcepage.Answer(p.Context, inertia.P("saved", true), resourcepage.Success("Domain added. DNS check started."))
}

func generatePreviewDomain(p *resources.Page, editor *previewEditor, in apiwrite.Input) (*webauth.Response, error) {
	done := func() (*webauth.Response, error) {
		return resourcepage.Answer(p.Context, inertia.P("saved", true), resourcepage.Success("Domain generated."))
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
		app, err := models.Of[models.Application](p.Record)
		if err != nil {
			return nil, err
		}
		if err := previews.GenerateDomain(p.Unit, app, editor.preview, compose.PreviewDomains{WithoutApplicationDomain: true}); err != nil {
			return nil, err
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
		return resources.Error(p.Context, unreadableCompose)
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

func updatePreviewDomain(p *resources.Page, editor *previewEditor, in apiwrite.Input) (*webauth.Response, error) {
	rows, err := editor.rows()
	if err != nil {
		return nil, err
	}
	index := find(rows, in.Text("key"))
	if index < 0 {
		return resourcepage.Answer(p.Context, nil)
	}
	row, parts := &rows[index], resourcepage.DomainParts(in)
	domain, refused := validDomain(parts)
	if refused != "" {
		return nil, invalidField("host", refused)
	}
	port := resourcepage.PositivePort(parts.Port)
	if !in.Boolean("force", false) && editor.needsConfirmation(port, editor.currentPort(row.url), row.service) {
		return p.JSON(http.StatusOK, inertia.P("portWarning", port))
	}
	before, after := compose.SplitDomain(row.url), compose.SplitDomain(domain)
	moved := before.Scheme != after.Scheme || phpvalue.ASCIILower(before.Host) != phpvalue.ASCIILower(after.Host)
	if after.Port == "" && editor.ports != nil {
		editor.ports.Delete(compose.DomainWithoutPort(row.url))
		editor.ports.Delete(compose.DomainWithoutPort(domain))
	}
	row.url = domain
	var starting []int
	if moved {
		starting = append(starting, index)
		if err := row.startCheck(); err != nil {
			return nil, err
		}
	}
	saved, err := editor.persist(rows, starting...)
	if err != nil {
		return nil, err
	}
	if saved == nil {
		return resources.Error(p.Context, unreadableCompose)
	}
	if !moved {
		return resourcepage.Answer(p.Context, inertia.P("saved", true), resourcepage.Success("Domain updated."))
	}
	if err := editor.queueCheck(p, saved[index]); err != nil {
		return nil, err
	}
	return resourcepage.Answer(p.Context, inertia.P("saved", true), resourcepage.Success("Domain updated. DNS check started."))
}

func regeneratePreviewHost(p *resources.Page, _ *previewEditor, in apiwrite.Input) (*webauth.Response, error) {
	server, err := resourcepage.Of(p).Server(p.Unit)
	if err != nil {
		return nil, err
	}
	if server == nil {
		return resources.Error(p.Context, "No server found for this preview.")
	}
	host, err := randomHost(p, resourcepage.DomainParts(in).Host)
	if err != nil {
		return nil, err
	}
	return p.JSON(http.StatusOK, inertia.P("host", phpvalue.OrNil(host)))
}

// randomHost is a new host on the wildcard domain of the server. It keeps a leading "www.".
func randomHost(p *resources.Page, current string) (string, error) {
	id, err := apiwrite.NewPublicID()
	if err != nil {
		return "", err
	}
	app, err := models.Of[models.Application](p.Record)
	if err != nil {
		return "", err
	}
	text, err := previews.GenerateURL(p.Unit, app, id)
	if err != nil {
		return "", err
	}
	host := resourcepage.HostOf(text)
	if host != "" && resourcepage.LeadingWWW.MatchString(current) {
		return "www." + host, nil
	}
	return host, nil
}

func removePreviewDomain(p *resources.Page, editor *previewEditor, in apiwrite.Input) (*webauth.Response, error) {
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
		return webshell.AnswerToast(p.Context, webshell.HtmlToast("error", unreadableCompose))
	}
	return webshell.AnswerToast(p.Context, webshell.HtmlToast("success", "Domain removed."))
}

func checkPreviewDomains(p *resources.Page, editor *previewEditor, in apiwrite.Input) (*webauth.Response, error) {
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
	return resourcepage.Answer(p.Context, nil)
}

func pollPreviewDomains(p *resources.Page, editor *previewEditor, in apiwrite.Input) (*webauth.Response, error) {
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
	shownRows, toasts := []inertia.Props{}, []resources.Toast{}
	for _, row := range rows {
		shownRows = append(shownRows, row.props())
		if !checking[row.key()] || row.status == "checking" {
			continue
		}
		toasts = append(toasts, resourcepage.CheckedToast(row.status, phpvalue.EscapeHTML(resourcepage.ShownHost(row.url))))
	}
	return resourcepage.Answer(p.Context, inertia.P("rows", shownRows), toasts...)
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
