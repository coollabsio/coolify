package clusterapps

import (
	"errors"
	"net/http"
	"strings"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/gitevents"
	"app/internal/inertia"
	"app/internal/nodebuild"
	"app/internal/nodenetwork"
	"app/internal/nodepreview"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

func (p *page) general() (inertia.Props, error) {
	update, err := p.may(clusternode.Write)
	if err != nil {
		return nil, err
	}
	configuration, err := p.configuration()
	if err != nil {
		return nil, err
	}
	source, buildPacks := "image", []inertia.Props{}
	switch {
	case nodebuild.UsesGit(p.workload.SourceType):
		source, buildPacks = "git", nodebuild.BuildPacks()
	case nodebuild.Builds(p.workload):
		source = "dockerfile"
	}
	details, err := p.details()
	if err != nil {
		return nil, err
	}
	hosts, primary := nodenetwork.Hosts(p.workload), any(nil)
	if len(hosts) > 0 {
		primary = hosts[0]
	}
	runtimeOptions, err := runtimeOptionsProps(p)
	if err != nil {
		return nil, err
	}
	credentialOptions, err := p.registryCredentialOptions()
	if err != nil {
		return nil, err
	}
	return inertia.P("pollInterval", 10000, "canUpdate", update, "details", details,
		"domains", inertia.P("primary", primary, "additional", max(0, len(hosts)-1), "href", p.link(domainsRoute)),
		"internalHostname", phpvalue.OrNil(p.hostname()), "source", source, "hasWatchPaths", nodepreview.CanHavePreviews(p.workload), "configuration", configuration,
		"buildPackOptions", buildPacks, "registryCredentialOptions", credentialOptions, "runtimeOptions", runtimeOptions,
		"urls", inertia.P("details", p.link("project.cluster-application.general.details"),
			"configuration", p.link("project.cluster-application.general.configuration"), "runtimeOptions", p.link("project.cluster-application.general.runtime-options"))), nil
}

// registryCredentialOptions lists the credentials of the team for a user who may use team credentials. Another user
// sees only the credential that the application uses now, like ClusterGeneral::registryCredentialOptions().
func (p *page) registryCredentialOptions() ([]inertia.Props, error) {
	condition, args := "true", []any{}
	if !p.access.Allows("write", "", "", "") {
		id := int64(-1)
		if p.workload.RegistryCredentialID != nil {
			id = *p.workload.RegistryCredentialID
		}
		condition, args = "id=$2", []any{id}
	}
	credentials, err := models.ListOwned[models.RegistryCredential](p.unit.Ctx, p.workload.TeamID, "name", condition, args...)
	if err != nil {
		return nil, err
	}
	options := []inertia.Props{inertia.P("value", "", "label", "None", "description", "Public image, or a registry without a login")}
	for _, credential := range credentials {
		options = append(options, inertia.P("value", credential.UUID, "label", credential.Name,
			"description", credential.Registry+" · "+credential.Username))
	}
	return options, nil
}

func (p *page) details() (inertia.Props, error) {
	return inertia.P("name", p.workload.Name, "description", phpvalue.OrEmpty(p.workload.Description)), nil
}

func (p *page) configuration() (inertia.Props, error) {
	if nodebuild.Builds(p.workload) {
		configuration, err := p.buildConfiguration()
		if err != nil {
			return nil, err
		}
		return configuration.With("watchPaths", phpvalue.OrEmpty(p.workload.WatchPaths)), nil
	}
	stored, err := workload.ReadConfiguration(p.unit, p.workload.ID)
	if err != nil {
		return nil, err
	}
	sensitive, err := p.may(clusternode.ReadSensitive)
	if err != nil {
		return nil, err
	}
	command := ""
	if sensitive {
		command = workload.JoinCommand(stored.Command)
	}
	credential, err := workload.RegistryCredentialUUID(p.unit, p.workload)
	if err != nil {
		return nil, err
	}
	return inertia.P("registryCredentialUuid", credential, "imageName", stored.ImageName, "imageTag", stored.ImageTag, "startCommand", command,
		"watchPaths", phpvalue.OrEmpty(p.workload.WatchPaths)), nil
}

// SaveDetails saves the name and the description. The internal hostname stays the same.
var SaveDetails = saved("Application updated.", (*page).details, func(p *page) error {
	in := p.Form()
	if errs := in.Validate(apiwrite.MessagesOf("combinedMessages()"), apiwrite.F("name", apiwrite.RulesOf("nameRules()")...),
		apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...)); errs.Any() {
		return webauth.Errors(errs)
	}
	workload, err := models.Lock[models.NodeWorkload](p.unit.Ctx, p.workload.ID)
	if err != nil || workload == nil {
		return orMissing(err)
	}
	p.workload = workload
	return models.Update(p.unit.Ctx, workload, apiwrite.M("name", strings.TrimSpace(in.Text("name")), "description", phpvalue.OrNil(strings.TrimSpace(in.Text("description")))))
})

// SaveConfiguration saves how the application is built, or its image, and the start command.
var SaveConfiguration = saved("Configuration saved. Redeploy to apply it.", (*page).configuration, func(p *page) error {
	if p.isDatabase() {
		return webauth.Missing("NodeWorkload")
	}
	if nodebuild.Builds(p.workload) {
		if err := p.saveBuildConfiguration(); err != nil {
			return err
		}
		if nodepreview.CanHavePreviews(p.workload) {
			in := p.Form()
			if errs := in.Validate(nil, apiwrite.F("watchPaths", "nullable|string|max:65535")); errs.Any() {
				return webauth.Errors(errs)
			}
			watchPaths := gitevents.NormalizeWatchPaths(in.Text("watchPaths"))
			if err := models.Update(p.unit.Ctx, p.workload, apiwrite.M("watch_paths", phpvalue.OrNil(watchPaths))); err != nil {
				return err
			}
			return p.reload()
		}
		return nil
	}
	in := p.Form()
	if errs := in.Validate(nil, apiwrite.F("imageName", append([]any{"required"}, apiwrite.RulesOf("dockerImageNameRules()")[1:]...)...),
		apiwrite.F("imageTag", apiwrite.RulesOf("dockerImageTagRules()")...), apiwrite.F("startCommand", "nullable", "string", "max:16384"),
		apiwrite.F("registryCredentialUuid", "nullable", "string")); errs.Any() {
		return webauth.Errors(errs)
	}
	command, err := workload.SplitCommand(in.Text("startCommand"))
	if err != nil {
		return webauth.Fail("startCommand", err.Error())
	}
	if len(command) == 0 {
		// The form hides the command from a user without this level, so an empty value is no change.
		if sensitive, err := p.may(clusternode.ReadSensitive); err != nil {
			return err
		} else if !sensitive {
			stored, err := workload.ReadConfiguration(p.unit, p.workload.ID)
			if err != nil {
				return err
			}
			command = stored.Command
		}
	}
	err = workload.SaveConfiguration(p.unit, p.workload.ID, workload.Configuration{
		ImageName: strings.TrimSpace(in.Text("imageName")), ImageTag: strings.TrimSpace(in.Text("imageTag")), Command: command,
		RegistryCredentialUUID: in.Text("registryCredentialUuid"),
	}, p.access.Allows("write", "", "", ""))
	if invalid, ok := errors.AsType[*workload.Invalid](err); ok {
		return mappedErrors(invalid, map[string]string{"registry_credential_uuid": "registryCredentialUuid"}, "")
	}
	if err != nil {
		return err
	}
	return p.reload()
})

// saved is the handler of a form. values are the stored values for the form.
func saved(text string, values func(*page) (inertia.Props, error), save func(*page) error) webauth.Handler {
	run := opened(func(p *page) (*webauth.Response, error) {
		if err := p.need(clusternode.Write); err != nil {
			return nil, err
		}
		if err := save(p); err != nil {
			return nil, err
		}
		now, err := values(p)
		if err != nil {
			return nil, err
		}
		return resources.Toasts(p.Context, inertia.P("saved", true, "values", now), resources.Toast{Type: "success", Title: "Success", Text: text})
	})
	return func(c *webauth.Context) (*webauth.Response, error) {
		response, err := run(c)
		var refusal *workload.Refusal
		if errors.As(err, &refusal) {
			if refusal.Denied {
				return nil, &webauth.Abort{Status: http.StatusForbidden, Message: refusal.Message}
			}
			return resources.Error(c, phpvalue.EscapeHTML(refusal.Message))
		}
		return response, err
	}
}
