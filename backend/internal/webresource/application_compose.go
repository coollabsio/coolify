package webresource

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/domains"
	"app/internal/envvars"
	"app/internal/loadcompose"
	"app/internal/redaction"
	"app/internal/remote"
	"app/internal/servers"
	"app/internal/storages"
	"github.com/jackc/pgx/v5/pgconn"
)

// needsNewParser stops before the first change when only PHP has the parser of the Compose file.
func (p *Page) needsNewParser() error {
	if apiwrite.String(p.Record.Raw("compose_parsing_version")) != "5" {
		return Unported(composestore.ErrOldParser.Error())
	}
	return nil
}

// parseCompose is $application->parse(). The document is nil without a Compose file.
func (p *Page) parseCompose() (*php.Array, error) {
	if apiwrite.Blank(p.Record.Raw("docker_compose_raw")) {
		return nil, nil
	}
	if err := p.needsNewParser(); err != nil {
		return nil, err
	}
	return composestore.ParseApplication(p.Unit, p.Record, compose.ApplicationParse{})
}

// prepareRawCompose is $application->oldRawParser(). It makes the directories of the bind mounts on the server. Like in PHP,
// only a later save of the application keeps the text.
func (p *Page) prepareRawCompose() error {
	text, commands, err := compose.RawDeployment(p.Record.Text("docker_compose_raw"), p.Record.UUID(), storages.Workdir(p.Record))
	if err != nil {
		return err
	}
	if err := p.set(p.Record, "docker_compose_raw", text); err != nil {
		return err
	}
	host, err := p.Host()
	if err != nil {
		return err
	}
	if host == nil {
		return errNoServer
	}
	if err := p.Unit.Commit(); err != nil {
		return err
	}
	env, err := servers.Env(p.Unit)
	if err != nil {
		return err
	}
	server, err := remote.LoadServer(p.Unit.Ctx, env.DB, host.ID)
	if err != nil {
		return err
	}
	_, err = env.Remote.Run(p.Unit.Ctx, server, commands, remote.Opts{IgnoreErrors: true})
	return err
}

// mountToasts are the errors of the Compose file when the page opens.
func (p *Page) mountToasts() ([]any, error) {
	toasts := []any{}
	_, err := p.parseCompose()
	if err == nil {
		return toasts, nil
	}
	text, ok := thrown(err)
	if !ok {
		return nil, err
	}
	if p.R.Header.Get("X-Inertia-Partial-Data") == "" {
		toasts = append(toasts, Toast{"error", "Error", text}.props())
	}
	return toasts, nil
}

// generatedCompose is docker_compose without the values that the user cannot read.
func (p *Page) generatedCompose() (any, error) {
	if p.Record.Raw("docker_compose") == nil {
		return nil, nil
	}
	owner, err := redaction.Load(p.Unit.Ctx, p.Unit.Tx, p.Record.Model.Class, p.Record.ID())
	if err != nil {
		return nil, err
	}
	generated, err := owner.Compose(*p.Unit.Principal(), new(p.Record.Text("docker_compose")))
	if err != nil || generated == nil {
		return nil, err
	}
	return *generated, nil
}

// commandPreviews are the custom Compose commands with the flags that a deployment adds.
func (p *Page) commandPreviews(settings *apiwrite.Record) (build, start string, err error) {
	build, start = p.Record.Text("docker_compose_custom_build_command"), p.Record.Text("docker_compose_custom_start_command")
	file := "." + strings.TrimRight(p.Record.Text("base_directory"), "/") + p.Record.Text("docker_compose_location")
	if start = commandWithFlags(start, file, "{workdir}/.env"); !apiwrite.Bool(build) {
		return "", start, nil
	}
	build = commandWithFlags(build, file, application.BuildTimeEnvPath)
	if apiwrite.Bool(settings.Raw("use_build_secrets")) {
		return build, start, nil
	}
	variables, err := p.Unit.List("environment_variable", "ctid", "resourceable_type=$1 AND resourceable_id=$2 AND NOT is_preview AND is_buildtime", p.Record.Model.Class, p.Record.ID())
	if err != nil {
		return "", "", err
	}
	var args []string
	for _, variable := range variables {
		if !envvars.ValidKey(variable.Text("key")) {
			return "", "", errors.New("Invalid environment variable key.")
		}
		args = append(args, "--build-arg "+remote.Quote(variable.Text("key")))
	}
	return application.InjectBuildArgs(build, strings.Join(args, " ")), start, nil
}

func commandWithFlags(command, file, variables string) string {
	if !apiwrite.Bool(command) {
		return ""
	}
	return application.InjectComposeFlags(command, file, variables)
}

func composePack(rec *apiwrite.Record) bool { return rec.Text("build_pack") == "dockercompose" }

// loadCompose is loadComposeFile() of the form. It reads the file from the repository and saves the application. The form
// keeps a refusal as a toast, and then the file is not loaded.
func (e *applicationEditor) loadCompose(toast bool, directory, location any) (loaded bool, err error) {
	service := e.Acting()
	cache, err := service.Cache()
	if err != nil {
		return false, err
	}
	redis, _ := cache.(remote.RedisCache)
	// The clone can take minutes, and the load has its own transactions.
	if err := e.Unit.Commit(); err != nil {
		return false, err
	}
	services, err := loadcompose.LoadInto(e.Unit.Ctx, &loadcompose.Deps{DB: e.App.DB, Remote: service.Remote, HTTP: service.HTTP, Write: service, Cache: redis},
		e.Record, loadcompose.Options{BaseDirectory: directory, Location: location})
	if err != nil {
		if e.Unit.Ctx.Err() != nil || isDatabaseError(err) {
			return false, err
		}
		text, ok := message(err)
		if !ok {
			text = err.Error()
		}
		e.toast("error", "Error", text)
		return false, e.reload()
	}
	if services == nil {
		services = php.NewArray()
	}
	e.services, e.composeLocation = services, e.Record.Get("docker_compose_location")
	if toast {
		e.toast("success", "Success", "Docker compose file loaded.")
	}
	return true, e.reloadDomains()
}

func isDatabaseError(err error) bool {
	_, refused := errors.AsType[*pgconn.PgError](err)
	return refused || errors.Is(err, sql.ErrNoRows) || errors.Is(err, driver.ErrBadConn)
}

// saveServiceDomains saves the domains of the form with the names of the services in the Compose file.
func (e *applicationEditor) saveServiceDomains(force bool) error {
	for _, name := range e.serviceDomains.StringKeys() {
		entry := e.serviceDomains.Array(name)
		if entry == nil {
			if e.serviceDomains.Get(name) != nil {
				return refusal("Cannot access offset of type string on string")
			}
			entry = php.NewArray()
			e.serviceDomains.Set(name, entry)
		}
		var domain any
		if normalized := compose.NormalizeDomains(apiwrite.String(entry.Get("domain"))); normalized != nil {
			domain = *normalized
		}
		entry.Set("domain", domain)
	}
	if e.services == nil {
		services, err := e.parseCompose()
		if err != nil {
			return err
		}
		if e.services = services; services == nil {
			e.services = php.NewArray()
		}
	}
	var names []string
	if services := e.services.Array("services"); services != nil {
		names = services.StringKeys()
	}
	domainsOf := compose.RekeyDomains(e.serviceDomains, names)
	if err := e.set(e.Record, "docker_compose_domains", php.EncodeJSON(domainsOf)); err != nil {
		return err
	}
	if !slices.Contains(e.Record.Dirty(), "docker_compose_domains") {
		return nil
	}
	var checked []string
	for _, name := range domainsOf.StringKeys() {
		if list := php.String(domainsOf.Array(name).Get("domain")); apiwrite.Bool(list) {
			checked = append(checked, list)
		}
	}
	if err := e.checkRecords(checked); err != nil {
		return err
	}
	wanted, err := domains.Of(e.Unit, e.Record)
	if err != nil {
		return err
	}
	if clear, err := e.unused(wanted, force); err != nil || !clear {
		return err
	}
	if err := e.save(e.Record); err != nil {
		return err
	}
	return e.resetLabels(false)
}
