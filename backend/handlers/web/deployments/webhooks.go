package deployments

import (
	"crypto/rand"

	"app/handlers/web/support"
	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/gitsource"
	"app/internal/inertia"
	"app/internal/notify"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/internal/webresource"
)

func init() {
	webresource.AddSection(webresource.Section{Routes: []string{"project.application.webhooks", "project.database.webhooks", "project.service.webhooks"}, Component: "Webhooks", Props: webhooksProps})
	webresource.AddAction(support.OnlyApplication, "webhooks.save", webresource.Action("update", SaveWebhooks))
	webresource.AddAction(support.OnlyApplication, "webhooks.generate", webresource.Action("update", GenerateWebhook))
}

// webhookProvider is one row of SaveManualWebhookSecrets::SECRET_FIELDS with the texts of the page.
type webhookProvider struct{ key, name, description, property, attribute, label string }

var webhookProviders = []webhookProvider{
	{"github", "GitHub", "Accepts JSON or form-urlencoded webhook payloads.", "githubManualWebhookSecret", "manual_webhook_secret_github", "GitHub webhook secret"},
	{"gitlab", "GitLab", "Use the same secret when configuring the webhook in GitLab.", "gitlabManualWebhookSecret", "manual_webhook_secret_gitlab", "GitLab webhook secret"},
	{"bitbucket", "Bitbucket", "Use the same secret when configuring the webhook in Bitbucket.", "bitbucketManualWebhookSecret", "manual_webhook_secret_bitbucket", "Bitbucket webhook secret"},
	{"gitea", "Gitea", "Use the same secret when configuring the webhook in Gitea.", "giteaManualWebhookSecret", "manual_webhook_secret_gitea", "Gitea webhook secret"},
}

// baseURL is Url::fromString(base_url()).
func baseURL(settings *apiwrite.Record) (string, error) {
	parsed, err := php.NewURL(notify.BaseURL(settings))
	if err != nil {
		return "", err
	}
	return parsed.String(), nil
}

func webhooksProps(p *webresource.Page) (inertia.Props, error) {
	settings, err := webplace.First(p.Unit, "instance_settings", "id", "id=0")
	if err != nil {
		return nil, err
	}
	base, err := baseURL(settings)
	if err != nil {
		return nil, err
	}
	props := inertia.P("isApplication", p.Type == "application", "deployWebhook", base+"/api/v1/deploy?uuid="+p.Record.UUID()+"&force=false",
		"apiEnabled", apiwrite.Bool(settings.Raw("is_api_enabled")), "isInstanceAdmin", p.User.InstanceAdmin(), "advancedSettingsUrl", p.Path("settings.advanced"))
	if p.Type != "application" {
		return props, nil
	}
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	source, err := gitApp(p.Unit, p.Record)
	if err != nil {
		return nil, err
	}
	manual := p.Record.Raw("source_id") == nil || apiwrite.Int(p.Record.Raw("source_id")) == 0
	providers := []inertia.Props{}
	for _, provider := range webhookProviders {
		var url, secret any
		if manual {
			url = base + "/webhooks/source/" + provider.key + "/events/manual"
		}
		if p.CanIgnoringFile() {
			secret = p.Record.Get(provider.attribute)
		}
		providers = append(providers, inertia.P("key", provider.key, "name", provider.name, "description", provider.description, "url", url, "property", provider.property, "secret", secret))
	}
	var gitlabWebhook, gitWebhook, sourceURL any
	if source != nil && source.Model.Type == "gitlab_app" {
		gitlabWebhook = base + "/webhooks/source/gitlab/events"
		if apiwrite.Bool(source.Raw("is_system_wide")) || apiwrite.Bool(source.Raw("is_public")) || p.User.TeamByID(apiwrite.Int(source.Raw("team_id"))) != nil {
			sourceURL = p.Path("source.gitlab.show", "gitlab_app_uuid", source.UUID())
		}
	}
	if url := gitsource.HooksURL(p.Record, source); url != "" {
		gitWebhook = url
	}
	mode := "managed"
	switch {
	case gitsource.GitBased(p.Record) && manual:
		mode = "manual"
	case gitlabWebhook != nil:
		mode = "gitlab-app"
	}
	return append(props, inertia.P("canUpdate", update, "mode", mode, "providers", providers, "gitlabAppWebhook", gitlabWebhook, "gitWebhook", gitWebhook, "sourceUrl", sourceURL,
		"urls", inertia.P("save", p.Link("webhooks.save"), "generate", p.Link("webhooks.generate")))...), nil
}

func SaveWebhooks(p *webresource.Page) (*webauth.Response, error) {
	in, messages := p.Form(), apiwrite.Messages{}
	var rules []apiwrite.FieldRules
	for _, provider := range webhookProviders {
		stored, sent := p.Record.Get(provider.attribute), in.Get(provider.property)
		messages["attributes."+provider.property] = provider.label
		text, isText := sent.(string)
		if sent == nil && stored == nil || isText && stored != nil && text == apiwrite.String(stored) {
			continue
		}
		rules = append(rules, apiwrite.F(provider.property, "nullable|string", apiwrite.ManualWebhookSecret(stored)))
	}
	if errs := in.Validate(messages, rules...); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	for _, provider := range webhookProviders {
		if err := p.Record.Set(provider.attribute, in.Get(provider.property)); err != nil {
			return nil, err
		}
	}
	if err := p.Unit.Save(p.Record); err != nil {
		return nil, err
	}
	return webresource.Success(p.Context, "Webhook secrets saved.")
}

func GenerateWebhook(p *webresource.Page) (*webauth.Response, error) {
	in, err := support.Validate(p.Context, apiwrite.F("provider", "required|string|in:github,gitlab,bitbucket,gitea"))
	if err != nil {
		return nil, err
	}
	for _, provider := range webhookProviders {
		if provider.key != in.Text("provider") {
			continue
		}
		secret := randomText(40)
		if err := p.Record.Set(provider.attribute, secret); err != nil {
			return nil, err
		}
		if err := p.Unit.Save(p.Record); err != nil {
			return nil, err
		}
		return support.Answer(p.Context, inertia.P("property", provider.property, "secret", secret), support.Success("New "+provider.label+" generated and saved."))
	}
	return nil, webauth.Missing("Application")
}

// randomText is Str::random(): letters and digits from the system random source.
func randomText(length int) string {
	const letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	out, one := make([]byte, 0, length), make([]byte, 1)
	for len(out) < length {
		_, _ = rand.Read(one) // It never fails.
		if n := int(one[0]) & 63; n < len(letters) {
			out = append(out, letters[n])
		}
	}
	return string(out)
}
