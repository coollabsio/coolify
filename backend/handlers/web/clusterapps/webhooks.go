package clusterapps

import (
	"strings"

	"app/handlers/web/deployments"
	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodebuild"
	"app/internal/nodepreview"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/models"
)

func (p *page) webhooks() (inertia.Props, error) {
	settings, err := models.Find[models.InstanceSettings](p.unit.Ctx, 0)
	if err != nil {
		return nil, err
	}
	base, err := deployments.BaseURL(settings)
	if err != nil {
		return nil, err
	}
	w := p.workload
	props := inertia.P("isApplication", nodebuild.Builds(w), "deployWebhook", deployments.DeployWebhookURL(base, w.UUID),
		"apiEnabled", settings.IsAPIEnabled, "isInstanceAdmin", p.User.InstanceAdmin(), "advancedSettingsUrl", p.Path("settings.advanced"))
	if !nodebuild.Builds(w) {
		return props, nil
	}
	update, err := p.may(clusternode.Write)
	if err != nil {
		return nil, err
	}
	var record *apiwrite.Record
	if update {
		if record, err = models.Record(p.unit.Ctx, w); err != nil {
			return nil, err
		}
	}
	manual := w.GitHubAppID == nil
	providers := []inertia.Props{}
	for _, provider := range deployments.WebhookProviders() {
		var url, secret any
		if manual {
			url = deployments.ManualWebhookURL(base, provider.Key)
		}
		if update {
			secret = record.Get(provider.Attribute)
		}
		providers = append(providers, inertia.P("key", provider.Key, "name", provider.Name, "description", provider.Description,
			"url", url, "property", provider.Property, "secret", secret))
	}
	var gitWebhook any
	if repository := phpvalue.OrEmpty(w.GitRepository); strings.HasPrefix(repository, "https://") {
		gitWebhook = strings.TrimSuffix(repository, ".git") + "/settings/hooks"
	}
	mode := "managed"
	if nodebuild.UsesGit(w.SourceType) && manual {
		mode = "manual"
	}
	return append(props, inertia.P(
		"canUpdate", update,
		"mode", mode,
		"providers", providers,
		"gitlabAppWebhook", nil,
		"gitWebhook", gitWebhook,
		"sourceUrl", nil,
		"urls", inertia.P(
			"save", p.link("project.cluster-application.webhooks.save"),
			"generate", p.link("project.cluster-application.webhooks.generate"),
		),
	)...), nil
}

var SaveWebhooks = opened(func(p *page) (*webauth.Response, error) {
	if nodepreview.IsPreview(p.workload) { // The events of a pull request go to the application.
		return nil, webauth.Missing("NodeWorkload")
	}
	if err := p.need(clusternode.Write); err != nil {
		return nil, err
	}
	record, err := models.Record(p.unit.Ctx, p.workload)
	if err != nil {
		return nil, err
	}
	if err := deployments.SaveManualWebhookSecrets(record, p.Form()); err != nil {
		return nil, err
	}
	return resources.Success(p.Context, "Webhook secrets saved.")
})

var GenerateWebhook = opened(func(p *page) (*webauth.Response, error) {
	if nodepreview.IsPreview(p.workload) { // The events of a pull request go to the application.
		return nil, webauth.Missing("NodeWorkload")
	}
	if err := p.need(clusternode.Write); err != nil {
		return nil, err
	}
	in, err := resourcepage.Validate(p.Context, apiwrite.F("provider", "required|string|in:github,gitlab,bitbucket,gitea"))
	if err != nil {
		return nil, err
	}
	record, err := models.Record(p.unit.Ctx, p.workload)
	if err != nil {
		return nil, err
	}
	for _, provider := range deployments.WebhookProviders() {
		if provider.Key != in.Text("provider") {
			continue
		}
		secret, err := deployments.GenerateWebhookSecret(record, provider)
		if err != nil {
			return nil, err
		}
		return resourcepage.Answer(p.Context, inertia.P("property", provider.Property, "secret", secret),
			resourcepage.Success("New "+provider.Label+" generated and saved."))
	}
	return nil, webauth.Missing("NodeWorkload")
})
