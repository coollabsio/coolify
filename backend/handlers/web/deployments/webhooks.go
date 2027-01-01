package deployments

import (
	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/gitsource"
	"app/internal/inertia"
	"app/internal/notify"
	"app/internal/webauth"
	"app/models"

	"go.laravel.com/str"
)

// Webhooks is the section with the deploy webhooks of a resource.
var Webhooks = resources.Section{Component: "Webhooks", Props: webhooksProps}

// WebhookProvider is one row of SaveManualWebhookSecrets::SECRET_FIELDS with the texts of the page.
type WebhookProvider struct {
	Key, Name, Description, Property, Attribute, Label string
}

// WebhookProviders are the providers of the manual Git webhooks, in the order of the page.
func WebhookProviders() []WebhookProvider { return webhookProviders }

var webhookProviders = []WebhookProvider{
	{"github", "GitHub", "Accepts JSON or form-urlencoded webhook payloads.", "githubManualWebhookSecret", "manual_webhook_secret_github", "GitHub webhook secret"},
	{"gitlab", "GitLab", "Use the same secret when configuring the webhook in GitLab.", "gitlabManualWebhookSecret", "manual_webhook_secret_gitlab", "GitLab webhook secret"},
	{"bitbucket", "Bitbucket", "Use the same secret when configuring the webhook in Bitbucket.", "bitbucketManualWebhookSecret", "manual_webhook_secret_bitbucket", "Bitbucket webhook secret"},
	{"gitea", "Gitea", "Use the same secret when configuring the webhook in Gitea.", "giteaManualWebhookSecret", "manual_webhook_secret_gitea", "Gitea webhook secret"},
}

// BaseURL is Url::fromString(base_url()).
func BaseURL(settings *models.InstanceSettings) (string, error) {
	parsed, err := php.NewURL(notify.BaseURL(settings))
	if err != nil {
		return "", err
	}
	return parsed.String(), nil
}

// DeployWebhookURL is generateDeployWebhook().
func DeployWebhookURL(base, uuid string) string {
	return base + "/api/v1/deploy?uuid=" + uuid + "&force=false"
}

// ManualWebhookURL is the URL of the manual Git webhook of a provider.
func ManualWebhookURL(base, provider string) string {
	return base + "/webhooks/source/" + provider + "/events/manual"
}

func webhooksProps(p *resources.Page) (inertia.Props, error) {
	settings, err := models.Find[models.InstanceSettings](p.Unit.Ctx, 0)
	if err != nil {
		return nil, err
	}
	base, err := BaseURL(settings)
	if err != nil {
		return nil, err
	}
	props := inertia.P("isApplication", p.Type == "application", "deployWebhook", DeployWebhookURL(base, p.Record.UUID()),
		"apiEnabled", settings.IsAPIEnabled, "isInstanceAdmin", p.User.InstanceAdmin(), "advancedSettingsUrl", p.Path("settings.advanced"))
	if p.Type != "application" {
		return props, nil
	}
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	app, err := models.Of[models.Application](p.Record)
	if err != nil {
		return nil, err
	}
	source, err := gitApp(p.Unit, app)
	if err != nil {
		return nil, err
	}
	manual := app.SourceID == nil || *app.SourceID == 0
	providers := []inertia.Props{}
	for _, provider := range webhookProviders {
		var url, secret any
		if manual {
			url = ManualWebhookURL(base, provider.Key)
		}
		if p.CanIgnoringFile() {
			secret = p.Record.Get(provider.Attribute)
		}
		providers = append(providers, inertia.P("key", provider.Key, "name", provider.Name, "description", provider.Description, "url", url, "property", provider.Property, "secret", secret))
	}
	var gitlabWebhook, gitWebhook, sourceURL any
	if source != nil && source.Model.Type == "gitlab_app" {
		gitlabWebhook = base + "/webhooks/source/gitlab/events"
		if apiwrite.Bool(source.Raw("is_system_wide")) || apiwrite.Bool(source.Raw("is_public")) || p.User.TeamByID(apiwrite.Int(source.Raw("team_id"))) != nil {
			sourceURL = p.Path("source.gitlab.show", "gitlab_app_uuid", source.UUID())
		}
	}
	if url := gitsource.HooksURL(app, source); url != "" {
		gitWebhook = url
	}
	mode := "managed"
	switch {
	case gitsource.GitBased(app) && manual:
		mode = "manual"
	case gitlabWebhook != nil:
		mode = "gitlab-app"
	}
	return append(props, inertia.P("canUpdate", update, "mode", mode, "providers", providers, "gitlabAppWebhook", gitlabWebhook, "gitWebhook", gitWebhook, "sourceUrl", sourceURL,
		"urls", inertia.P("save", p.Link("webhooks.save"), "generate", p.Link("webhooks.generate")))...), nil
}

// SaveManualWebhookSecrets stores the manual Git webhook secrets of a resource. The caller authorizes update.
func SaveManualWebhookSecrets(rec *apiwrite.Record, in apiwrite.Input) error {
	messages := apiwrite.Messages{}
	var rules []apiwrite.FieldRules
	for _, provider := range webhookProviders {
		stored, sent := rec.Get(provider.Attribute), in.Get(provider.Property)
		messages["attributes."+provider.Property] = provider.Label
		text, isText := sent.(string)
		if sent == nil && stored == nil || isText && stored != nil && text == apiwrite.String(stored) {
			continue
		}
		rules = append(rules, apiwrite.F(provider.Property, "nullable|string", apiwrite.ManualWebhookSecret(stored)))
	}
	if errs := in.Validate(messages, rules...); errs.Any() {
		return webauth.Errors(errs)
	}
	for _, provider := range webhookProviders {
		if err := rec.Set(provider.Attribute, in.Get(provider.Property)); err != nil {
			return err
		}
	}
	return rec.Unit().Save(rec)
}

// GenerateWebhookSecret stores a new secret of one provider and returns it. The caller authorizes update.
func GenerateWebhookSecret(rec *apiwrite.Record, provider WebhookProvider) (string, error) {
	secret := str.Random(40)
	if err := rec.Set(provider.Attribute, secret); err != nil {
		return "", err
	}
	if err := rec.Unit().Save(rec); err != nil {
		return "", err
	}
	return secret, nil
}

func SaveWebhooks(p *resources.Page) (*webauth.Response, error) {
	if err := SaveManualWebhookSecrets(p.Record, p.Form()); err != nil {
		return nil, err
	}
	return resources.Success(p.Context, "Webhook secrets saved.")
}

func GenerateWebhook(p *resources.Page) (*webauth.Response, error) {
	in, err := resourcepage.Validate(p.Context, apiwrite.F("provider", "required|string|in:github,gitlab,bitbucket,gitea"))
	if err != nil {
		return nil, err
	}
	for _, provider := range webhookProviders {
		if provider.Key != in.Text("provider") {
			continue
		}
		secret, err := GenerateWebhookSecret(p.Record, provider)
		if err != nil {
			return nil, err
		}
		return resourcepage.Answer(p.Context, inertia.P("property", provider.Property, "secret", secret), resourcepage.Success("New "+provider.Label+" generated and saved."))
	}
	return nil, webauth.Missing("Application")
}
