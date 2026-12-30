package clusterapps

import (
	"errors"
	"strings"
	"unicode/utf8"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodenetwork"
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
	details, err := p.details()
	if err != nil {
		return nil, err
	}
	hosts, primary := nodenetwork.Hosts(p.workload), any(nil)
	if len(hosts) > 0 {
		primary = hosts[0]
	}
	return inertia.P("pollInterval", 10000, "canUpdate", update, "details", details,
		"domains", inertia.P("primary", primary, "additional", max(0, len(hosts)-1), "href", p.link(domainsRoute)),
		"internalHostname", phpvalue.OrNil(p.hostname()), "source", "image", "hasWatchPaths", false, "configuration", configuration,
		"buildPackOptions", []any{}, "registryCredentialOptions", []any{}, "runtimeOptions", nil,
		"urls", inertia.P("details", p.link("project.cluster-application.general.details"),
			"configuration", p.link("project.cluster-application.general.configuration"), "runtimeOptions", "")), nil
}

func (p *page) details() (inertia.Props, error) {
	return inertia.P("name", p.workload.Name, "description", phpvalue.OrEmpty(p.workload.Description)), nil
}

func (p *page) configuration() (inertia.Props, error) {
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
		command = joinCommand(stored.Command)
	}
	return inertia.P("registryCredentialUuid", "", "imageName", stored.ImageName, "imageTag", stored.ImageTag, "startCommand", command), nil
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

// SaveConfiguration saves the image and the start command as a new revision.
var SaveConfiguration = saved("Configuration saved. Redeploy to apply it.", (*page).configuration, func(p *page) error {
	in := p.Form()
	if errs := in.Validate(nil, apiwrite.F("imageName", append([]any{"required"}, apiwrite.RulesOf("dockerImageNameRules()")[1:]...)...),
		apiwrite.F("imageTag", apiwrite.RulesOf("dockerImageTagRules()")...), apiwrite.F("startCommand", "nullable", "string", "max:16384")); errs.Any() {
		return webauth.Errors(errs)
	}
	command := splitCommand(in.Text("startCommand"))
	if len(command) > 64 {
		return webauth.Fail("startCommand", commandLimit)
	}
	for _, argument := range command {
		if utf8.RuneCountInString(argument) > 4096 {
			return webauth.Fail("startCommand", commandLimit)
		}
	}
	return workload.SaveConfiguration(p.unit, p.workload.ID, workload.Configuration{
		ImageName: strings.TrimSpace(in.Text("imageName")), ImageTag: strings.TrimSpace(in.Text("imageTag")), Command: command,
	})
})

const commandLimit = "Use at most 64 arguments with at most 4096 characters each."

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
			return resources.Error(c, phpvalue.EscapeHTML(refusal.Message))
		}
		return response, err
	}
}

// splitCommand reads the arguments as str_getcsv() of PHP with a space between them: "" is a quote inside a quoted argument.
func splitCommand(text string) (arguments []string) {
	text = strings.TrimSpace(text)
	for text != "" {
		var argument strings.Builder
		if strings.HasPrefix(text, `"`) {
			text = text[1:]
			for {
				part, rest, closed := strings.Cut(text, `"`)
				argument.WriteString(part)
				text = rest
				if !closed || !strings.HasPrefix(text, `"`) {
					break
				}
				argument.WriteByte('"')
				text = text[1:]
			}
		}
		part, rest, _ := strings.Cut(text, " ")
		argument.WriteString(part)
		text = rest
		if argument.Len() > 0 {
			arguments = append(arguments, argument.String())
		}
	}
	return arguments
}

func joinCommand(arguments []string) string {
	shown := make([]string, len(arguments))
	for i, argument := range arguments {
		if strings.ContainsAny(argument, "\" \t\r\n") {
			argument = `"` + strings.ReplaceAll(argument, `"`, `""`) + `"`
		}
		shown[i] = argument
	}
	return strings.Join(shown, " ")
}
