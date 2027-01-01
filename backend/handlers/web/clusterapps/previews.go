package clusterapps

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/domains"
	"app/internal/inertia"
	"app/internal/nodepreview"
	"app/internal/phpserialize"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
	"github.com/redis/go-redis/v9"
)

// previews is ClusterPreviewsSection::props().
func (p *page) previews() (inertia.Props, error) {
	if !nodepreview.CanHavePreviews(p.workload) {
		return nil, webauth.Missing("NodeWorkload")
	}
	canUpdate, err := p.may(clusternode.Write)
	if err != nil {
		return nil, err
	}
	canDeploy, err := p.may(clusternode.Deploy)
	if err != nil {
		return nil, err
	}
	settings := nodepreview.ReadSettings(p.workload)
	cards, err := nodepreview.Cards(p.unit, p.workload)
	if err != nil {
		return nil, err
	}
	previewParams := func(uuid string, more ...string) []string {
		params := []string{"project_uuid", p.project.UUID, "environment_uuid", p.environment.UUID, "workload_uuid", uuid}
		return append(params, more...)
	}
	previews := []inertia.Props{}
	for _, card := range cards {
		previewURL := any(nil)
		if card.FirstDomain != nil {
			previewURL = *card.FirstDomain
		}
		var pullRequestURL any
		if card.URL != nil {
			pullRequestURL = *card.URL
		}
		deploymentLogsURL := p.Path("project.cluster-application.deployments", previewParams(card.UUID)...)
		if card.LatestBuildUUID != nil {
			deploymentLogsURL = p.Path("project.cluster-application.build.show", previewParams(card.UUID, "build_uuid", *card.LatestBuildUUID)...)
		}
		previews = append(previews, inertia.P(
			"uuid", card.UUID,
			"number", card.Number,
			"status", card.Status,
			"statusType", card.StatusType,
			"removing", card.Removing,
			"fromFork", card.FromFork,
			"isStopped", card.State != "running",
			"containerPresent", card.ContainerPresent,
			"domains", card.Domains,
			"previewUrl", previewURL,
			"pullRequestUrl", pullRequestURL,
			"url", p.Path("project.cluster-application.show", previewParams(card.UUID)...),
			"deploymentLogsUrl", deploymentLogsURL,
			"runtimeLogsUrl", p.Path("project.cluster-application.logs", previewParams(card.UUID)...),
		))
	}
	var pullRequestHost any
	if host := nodepreview.PullRequestHost(p.workload); host != "" {
		pullRequestHost = host
	}
	action := func(name string) string { return p.link("project.cluster-application.previews." + name) }
	return inertia.P(
		"pollInterval", 10000,
		"name", p.workload.Name,
		"canUpdate", canUpdate,
		"canDeploy", canDeploy,
		"pullRequestHost", pullRequestHost,
		"settings", inertia.P(
			"isPreviewDeploymentsEnabled", settings.IsPreviewDeploymentsEnabled,
			"isPrDeploymentsPublicEnabled", settings.IsPrDeploymentsPublicEnabled,
			"previewUsesProductionValues", settings.PreviewUsesProductionValues,
			"previewUrlTemplate", settings.PreviewURLTemplate,
		),
		"previews", previews,
		"urls", inertia.P(
			"settings", action("settings"),
			"template", action("template"),
			"deploy", action("deploy"),
			"pullRequests", action("pull-requests"),
			"deployPullRequest", action("pull-requests.deploy"),
			"redeploy", action("redeploy"),
			"stop", action("stop"),
			"start", action("start"),
			"delete", action("delete"),
			"domains", action("domains"),
		),
	), nil
}

type previewForm struct {
	page    *page
	acting  *apiwrite.Service
	input   apiwrite.Input
	preview *models.NodeWorkload
}

// previewLocalHandler runs an action in the transaction of the request, after
// the authorization of the parent and canHavePreviews().
func previewLocalHandler(level string, fn func(*page) (*webauth.Response, error)) webauth.Handler {
	return opened(func(p *page) (*webauth.Response, error) {
		if err := p.need(level); err != nil {
			return nil, err
		}
		if !nodepreview.CanHavePreviews(p.workload) {
			return nil, webauth.Missing("NodeWorkload")
		}
		return fn(p)
	})
}

// previewRemoteHandler loads and authorizes the parent and optional preview in
// one transaction, then runs the action outside the transaction.
func previewRemoteHandler(level string, setup func(*previewForm) error, run func(*previewForm) (*webauth.Response, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		var form *previewForm
		_, err := within(c, c.Params["workload_uuid"], func(p *page) (*webauth.Response, error) {
			if !p.owns(c.Params) {
				return nil, webauth.Missing("NodeWorkload")
			}
			if err := p.need(level); err != nil {
				return nil, err
			}
			if !nodepreview.CanHavePreviews(p.workload) {
				return nil, webauth.Missing("NodeWorkload")
			}
			form = &previewForm{page: p, acting: (&apiwrite.Call{Unit: p.unit}).Acting(), input: c.Form()}
			if setup != nil {
				if err := setup(form); err != nil {
					return nil, err
				}
			}
			return nil, nil
		})
		if err != nil {
			return nil, err
		}
		return run(form)
	}
}

func previewFind(p *page, uuid, ability string) (*models.NodeWorkload, error) {
	if strings.TrimSpace(uuid) == "" {
		return nil, webauth.Missing("NodeWorkload")
	}
	preview, err := models.First[models.NodeWorkload](p.unit.Ctx, "", "preview_of_id=$1 AND uuid=$2", p.workload.ID, uuid)
	if err != nil {
		return nil, err
	}
	if preview == nil {
		return nil, webauth.Missing("NodeWorkload")
	}
	allowed, err := clusternode.AllowsWorkload(p.unit.Ctx, p.access, ability, preview.ID)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, webauth.Forbidden
	}
	return preview, nil
}

func previewFromInput(f *previewForm, ability string) (*models.NodeWorkload, error) {
	if errs := f.input.Validate(nil, apiwrite.F("uuid", "required|string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	return previewFind(f.page, f.input.Text("uuid"), ability)
}

func previewActionError(c *webauth.Context, err error, data inertia.Props) (*webauth.Response, error) {
	message := nodepreview.Reason(err)
	if message == "" {
		return nil, err
	}
	return resources.Toasts(c, data, resources.Toast{Type: "error", Title: "Error", Text: phpvalue.EscapeHTML(message)})
}

func previewSuccess(c *webauth.Context, message string, data inertia.Props) (*webauth.Response, error) {
	if data == nil {
		data = inertia.P()
	}
	return resources.Toasts(c, append(data, inertia.Prop{Name: "done", Value: true}), resources.Toast{Type: "success", Title: "Success", Text: phpvalue.EscapeHTML(message)})
}

func previewTypedText(c *webauth.Context, field string) string {
	raw, err := io.ReadAll(c.R.Body)
	if err != nil {
		return ""
	}
	c.R.Body = io.NopCloser(bytes.NewReader(raw))
	var decoded map[string]any
	if json.Unmarshal(raw, &decoded) != nil {
		return ""
	}
	value, ok := decoded[field].(string)
	if !ok {
		return ""
	}
	return value
}

// PreviewsSaveSettings is ClusterPreviewsSection::saveSettings().
var PreviewsSaveSettings = previewLocalHandler(clusternode.Write, func(p *page) (*webauth.Response, error) {
	in := p.Form()
	if errs := in.Validate(nil,
		apiwrite.F("isPreviewDeploymentsEnabled", "sometimes|boolean"),
		apiwrite.F("isPrDeploymentsPublicEnabled", "sometimes|boolean"),
		apiwrite.F("previewUsesProductionValues", "sometimes|boolean"),
	); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	columns := []struct{ field, column string }{
		{"isPreviewDeploymentsEnabled", "preview_deployments_enabled"},
		{"isPrDeploymentsPublicEnabled", "fork_preview_deployments_enabled"},
		{"previewUsesProductionValues", "preview_uses_production_values"},
	}
	values := apiwrite.M()
	for _, item := range columns {
		if in.Has(item.field) {
			values.Set(item.column, in.Boolean(item.field, false))
		}
	}
	if err := models.Update(p.unit.Ctx, p.workload, values); err != nil {
		return previewActionError(p.Context, err, inertia.P("done", false))
	}
	return previewSuccess(p.Context, "Preview settings updated.", nil)
})

// PreviewsSaveTemplate is ClusterPreviewsSection::saveTemplate().
var PreviewsSaveTemplate = previewLocalHandler(clusternode.Write, func(p *page) (*webauth.Response, error) {
	template := previewTypedText(p.Context, "previewUrlTemplate")
	if p.Form().Boolean("reset", false) {
		template = nodepreview.DefaultURLTemplate
	}
	if _, err := nodepreview.SaveURLTemplate(p.unit, p.workload, template); err != nil {
		return previewActionError(p.Context, err, inertia.P("done", false))
	}
	return previewSuccess(p.Context, "Preview URL template updated. It applies to new previews.", nil)
})

// PreviewsDeploy is ClusterPreviewsSection::deploy().
var PreviewsDeploy = previewRemoteHandler(clusternode.Write, func(f *previewForm) error {
	if errs := f.input.Validate(nil, apiwrite.F("pullRequestNumber", "required|integer|min:1|max:2147483647")); errs.Any() {
		return webauth.Errors(errs)
	}
	return nil
}, func(f *previewForm) (*webauth.Response, error) {
	number := apiwrite.Int(f.input.Get("pullRequestNumber"))
	message, domainError, err := nodepreview.DeployManual(f.page.Context, f.acting, f.page.workload, number, nil, f.page.access, f.page.User.ID)
	if err != nil {
		return previewActionError(f.page.Context, err, inertia.P("done", false, "domainError", nil))
	}
	var shown any
	if domainError != nil {
		shown = *domainError
	}
	return previewSuccess(f.page.Context, message, inertia.P("domainError", shown))
})

func previewCacheKey(c *webauth.Context, workloadID int64) string {
	return "cluster-preview-pull-requests:" + strconv.FormatInt(c.User.ID, 10) + ":" + strconv.FormatInt(workloadID, 10)
}

// PreviewsLoadPullRequests is ClusterPreviewsSection::loadPullRequests().
var PreviewsLoadPullRequests = previewRemoteHandler(clusternode.Write, nil, func(f *previewForm) (*webauth.Response, error) {
	c := f.page.Context
	loaded, err := nodepreview.OpenPullRequests(c, f.acting, f.page.workload)
	if err != nil {
		return previewActionError(c, err, inertia.P("done", false))
	}
	list, stored := []inertia.Props{}, phpserialize.List()
	for _, pr := range loaded.PullRequests {
		list = append(list, inertia.P("number", pr.Number, "title", pr.Title, "html_url", pr.HTMLURL, "from_fork", pr.FromFork))
		entry := phpserialize.List()
		entry.Set("number", phpserialize.Number(pr.Number))
		entry.Set("title", phpserialize.Text(pr.Title))
		entry.Set("html_url", phpserialize.Text(pr.HTMLURL))
		entry.Set("from_fork", phpserialize.Boolean(pr.FromFork))
		stored.Append(entry)
	}
	key := c.App.CachePrefix + previewCacheKey(c, f.page.workload.ID)
	if err := c.App.Redis.Set(c, key, stored.ForCache(), time.Hour).Err(); err != nil {
		return nil, err
	}
	var remaining any
	if loaded.RateLimitRemaining != nil {
		remaining = *loaded.RateLimitRemaining
	}
	return resources.Toasts(c, inertia.P("pullRequests", list, "rateLimitRemaining", remaining))
})

func previewFromCache(c *webauth.Context, workloadID, number int64) (string, bool, error) {
	key := c.App.CachePrefix + previewCacheKey(c, workloadID)
	raw, err := c.App.Redis.Get(c, key).Result()
	if errors.Is(err, redis.Nil) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	stored, err := phpserialize.FromCache(raw)
	if err != nil || stored.Kind() != phpserialize.Array {
		return "", false, nil
	}
	for _, item := range stored.Items() {
		if n, ok := item.Value.Get("number").Integer(); ok && n == number {
			url, _ := item.Value.Get("html_url").Str()
			return url, true, nil
		}
	}
	return "", false, nil
}

// PreviewsDeployPullRequest is ClusterPreviewsSection::deployPullRequest().
var PreviewsDeployPullRequest = previewRemoteHandler(clusternode.Write, func(f *previewForm) error {
	if errs := f.input.Validate(nil, apiwrite.F("number", "required|integer")); errs.Any() {
		return webauth.Errors(errs)
	}
	return nil
}, func(f *previewForm) (*webauth.Response, error) {
	c := f.page.Context
	number := apiwrite.Int(f.input.Get("number"))
	url, found, err := previewFromCache(c, f.page.workload.ID, number)
	if err != nil {
		return nil, err
	}
	if !found {
		return resources.Error(c, "Pull request #"+strconv.FormatInt(number, 10)+" is not in the loaded list. Load the pull requests again.")
	}
	message, domainError, err := nodepreview.DeployManual(c, f.acting, f.page.workload, number, &url, f.page.access, f.page.User.ID)
	if err != nil {
		return previewActionError(c, err, inertia.P("done", false, "domainError", nil))
	}
	var shown any
	if domainError != nil {
		shown = *domainError
	}
	return previewSuccess(c, message, inertia.P("domainError", shown))
})

// PreviewsRedeploy is ClusterPreviewsSection::redeploy().
var PreviewsRedeploy = previewRemoteHandler(clusternode.Deploy, func(f *previewForm) error {
	preview, err := previewFromInput(f, clusternode.Deploy)
	if err != nil {
		return err
	}
	f.preview = preview
	return nil
}, func(f *previewForm) (*webauth.Response, error) {
	message, err := nodepreview.Redeploy(f.page.Context, f.acting, f.page.workload, f.preview, f.page.access, f.page.User.ID)
	if err != nil {
		return previewActionError(f.page.Context, err, inertia.P("done", false))
	}
	return previewSuccess(f.page.Context, message, nil)
})

func previewLifecycle(action string) webauth.Handler {
	return previewRemoteHandler(clusternode.Deploy, func(f *previewForm) error {
		preview, err := previewFromInput(f, clusternode.Deploy)
		if err != nil {
			return err
		}
		f.preview = preview
		return nil
	}, func(f *previewForm) (*webauth.Response, error) {
		c := f.page.Context
		message, err := nodepreview.QueueLifecycle(c, f.acting, f.preview, action, f.page.User.ID)
		if err != nil {
			return previewActionError(c, err, inertia.P("done", false))
		}
		return resources.Toasts(c, nil, resources.Toast{Type: "info", Title: "Info", Text: phpvalue.EscapeHTML(message)})
	})
}

// PreviewsStop is ClusterPreviewsSection::stop().
var PreviewsStop = previewLifecycle("stop")

// PreviewsStart is ClusterPreviewsSection::start().
var PreviewsStart = previewLifecycle("start")

// PreviewsDelete is ClusterPreviewsSection::delete().
var PreviewsDelete = previewRemoteHandler(clusternode.Delete, func(f *previewForm) error {
	preview, err := previewFromInput(f, clusternode.Delete)
	if err != nil {
		return err
	}
	f.preview = preview
	return nil
}, func(f *previewForm) (*webauth.Response, error) {
	requester := f.page.User.ID
	if err := nodepreview.Remove(f.page.Context, f.acting, f.preview, f.page.access, &requester); err != nil {
		return previewActionError(f.page.Context, err, inertia.P("done", false))
	}
	number := int64(0)
	if f.preview.PullRequestID != nil {
		number = *f.preview.PullRequestID
	}
	return previewSuccess(f.page.Context, "The preview of pull request #"+strconv.FormatInt(number, 10)+" is being deleted.", nil)
})

// PreviewsSaveDomains is ClusterPreviewsSection::saveDomains().
var PreviewsSaveDomains = previewLocalHandler(clusternode.Write, func(p *page) (*webauth.Response, error) {
	if errs := p.Form().Validate(nil, apiwrite.F("uuid", "required|string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	preview, err := previewFind(p, p.Form().Text("uuid"), clusternode.Write)
	if err != nil {
		return nil, err
	}
	domainsText := previewTypedText(p.Context, "domains")
	saved, err := nodepreview.SaveDomains(p.unit, p.workload, preview, domainsText, func(place domains.Place) (bool, error) {
		return p.access.Allows(clusternode.Read, place.Project, place.Environment, place.Resource), nil
	})
	var invalid *workload.Invalid
	if errors.As(err, &invalid) {
		return nil, webauth.Fail("domains", invalid.Errors.First())
	}
	if err != nil {
		return nil, err
	}
	return resources.Toasts(p.Context, inertia.P("saved", true, "values", inertia.P("domains", saved)),
		resources.Toast{Type: "success", Title: "Success", Text: "Preview domains saved. Ingress servers apply them without a redeploy."})
})
