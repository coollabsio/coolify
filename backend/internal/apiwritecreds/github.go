package apiwritecreds

import (
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/gitsource"
	"app/internal/outbound"
	"app/internal/phpvalue"
)

var githubFields = []string{"name", "organization", "api_url", "html_url", "custom_user", "custom_port", "app_id",
	"installation_id", "client_id", "client_secret", "webhook_secret", "private_key_uuid", "is_system_wide"}

const organizationRule = `regex:/\A[^\s\/?#]+\z/`

// normalizeOrganization is normalizeGithubOrganization(), which accepts only
// text, as its parameter type does.
func normalizeOrganization(value any) (any, error) {
	switch value.(type) {
	case []any, *apiwrite.Map:
		return nil, errors.New("the organization must be text")
	}
	if apiwrite.Blank(value) {
		return nil, nil
	}
	return strings.Trim(apiwrite.String(value), "/ \t\n\r\x00\x0b"), nil
}

// githubAPIURL is githubApiUrlFromHtmlUrl().
func githubAPIURL(html string) (string, error) {
	parts, ok := phpvalue.ParseURL(html)
	host := strings.ToLower(parts.Host)
	switch {
	case !ok || phpvalue.Trim(host) == "" || phpvalue.Trim(parts.Scheme) == "":
		return "", errors.New("the GitHub URL needs a scheme and a host")
	case host == "github.com":
		return "https://api.github.com", nil
	case strings.HasSuffix(host, ".ghe.com") && !strings.HasPrefix(host, "api."):
		return "https://api." + host, nil
	}
	origin := parts.Scheme + "://" + host
	if parts.Port != 0 {
		origin += ":" + strconv.Itoa(parts.Port)
	}
	return origin + "/api/v3", nil
}

func teamKey(c *apiwrite.Call, uuid any, message string) (int64, error) {
	key, err := c.Load("private_key", "uuid=$1 AND team_id=$2", apiwrite.String(uuid), c.P.TeamID)
	if err != nil {
		return 0, err
	}
	if key == nil {
		return 0, apiwrite.FailMessage(404, message)
	}
	return key.ID(), nil
}

// CreateGithub is GithubController::create_github_app().
func CreateGithub(c *apiwrite.Call) (*apiwrite.Response, error) {
	if err := c.AuthorizeAdmin(""); err != nil {
		return nil, err
	}
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	organization, err := normalizeOrganization(in.Get("organization"))
	if err != nil {
		return nil, err
	}
	in.Set("organization", organization)
	f, safe := apiwrite.F, c.SafeWebhookURL(c.HTTP.GitSource())
	errs := in.Validate(apiwrite.APIMessages(nil),
		f("name", "required|string|max:255"),
		f("organization", "nullable", "string", "max:255", organizationRule),
		f("api_url", "nullable", "string", "url", safe),
		f("html_url", "required", "string", "url", safe),
		f("custom_user", "nullable|string|max:255"),
		f("custom_port", "nullable|integer|min:1|max:65535"),
		f("app_id", "required|integer"),
		f("installation_id", "required|integer"),
		f("client_id", "required|string|max:255"),
		f("client_secret", "required|string"),
		f("webhook_secret", "required|string"),
		f("private_key_uuid", "required|string"),
		f("is_system_wide", "boolean"),
	).Extra(in, githubFields...)
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if !c.Cloud && in.Boolean("is_system_wide", false) {
		if err := authorizeSystem(c); err != nil {
			return nil, err
		}
	}
	key, err := teamKey(c, in.Get("private_key_uuid"), "Private key not found or does not belong to your team.")
	if err != nil {
		return nil, err
	}
	api := in.Get("api_url")
	if !in.Filled("api_url") {
		if api, err = githubAPIURL(in.Text("html_url")); err != nil {
			return nil, err
		}
	}
	fields := apiwrite.M(
		"name", in.Get("name"), "organization", organization, "api_url", api, "html_url", in.Get("html_url"),
		"custom_user", inputOr(in, "custom_user", "git"), "custom_port", inputOr(in, "custom_port", int64(22)),
		"app_id", in.Get("app_id"), "installation_id", in.Get("installation_id"), "client_id", in.Get("client_id"),
		"client_secret", in.Get("client_secret"), "webhook_secret", in.Get("webhook_secret"),
		"private_key_id", key, "is_public", false, "team_id", apiwrite.String(c.P.TeamID),
	)
	if !c.Cloud {
		fields.Set("is_system_wide", inputOr(in, "is_system_wide", false))
	}
	app, err := c.Create("github_app", fields)
	if err != nil {
		return nil, err
	}
	if err := c.Audit("api.github_app.created", sourceContext(c, "github_app", app)); err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, githubArray(app))
}

func sourceContext(c *apiwrite.Call, kind string, source *apiwrite.Record) *apiwrite.Map {
	return apiwrite.M("team_id", c.P.TeamID, kind+"_uuid", source.UUID(), kind+"_name", source.Get("name"))
}

func githubArray(app *apiwrite.Record) *apiwrite.Map {
	out := toArray(app)
	out.Set("type", "github")
	return out
}

// UpdateGithub is GithubController::update_github_app().
func UpdateGithub(c *apiwrite.Call) (*apiwrite.Response, error) {
	app, err := findSource(c, "github_app", "github_app_id", "GitHub app")
	if err != nil {
		return nil, err
	}
	if err := authorizeSource(c, app); err != nil {
		return nil, err
	}
	all, err := c.All()
	if err != nil {
		return nil, err
	}
	allowed := githubFields
	if c.Cloud {
		allowed = without(allowed, "is_system_wide")
	}
	in := only(all, allowed)
	if in.Has("organization") {
		organization, err := normalizeOrganization(in.Get("organization"))
		if err != nil {
			return nil, err
		}
		in.Set("organization", organization)
	}
	safe := c.SafeWebhookURL(c.HTTP.GitSource())
	rules := map[string][]any{
		"name": {"string"}, "organization": {"nullable", "string", organizationRule},
		"api_url": {"url", safe}, "html_url": {"url", safe},
		"custom_user": {"string"}, "custom_port": {"integer|min:1|max:65535"},
		"app_id": {"integer"}, "installation_id": {"integer"}, "client_id": {"string"},
		"client_secret": {"string"}, "webhook_secret": {"string"}, "private_key_uuid": {"string"}, "is_system_wide": {"boolean"},
	}
	var set []apiwrite.FieldRules
	for _, field := range allowed {
		if in.Get(field) != nil {
			set = append(set, apiwrite.F(field, rules[field]...))
		}
	}
	if errs := in.Validate(apiwrite.APIMessages(nil), set...); errs.Any() {
		return nil, validationError(errs)
	}
	if html := in.Get("html_url"); html != nil && !in.Filled("api_url") {
		api, err := githubAPIURL(apiwrite.String(html))
		if err != nil {
			return nil, err
		}
		in.Set("api_url", api)
	}
	if in.Boolean("is_system_wide", false) && !apiwrite.Bool(app.Raw("is_system_wide")) {
		if err := authorizeSystem(c); err != nil {
			return nil, err
		}
	}
	fields := apiwrite.M()
	for _, field := range in.Keys() {
		if field != "private_key_uuid" {
			fields.Set(field, in.Get(field))
		}
	}
	if uuid := in.Get("private_key_uuid"); uuid != nil {
		key, err := teamKey(c, uuid, "Private key not found or does not belong to your team")
		if err != nil {
			return nil, err
		}
		fields.Set("private_key_id", key)
	}
	if err := app.Fill(fields); err != nil {
		return nil, err
	}
	if err := c.Save(app); err != nil {
		return nil, err
	}
	context := sourceContext(c, "github_app", app)
	context.Set("changed_fields", without(allowed, "client_secret", "webhook_secret", "private_key_uuid"))
	if err := c.Audit("api.github_app.updated", context); err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, apiwrite.M("message", "GitHub app updated successfully", "data", githubArray(app)))
}

// DeleteGithub is GithubController::delete_github_app().
func DeleteGithub(c *apiwrite.Call) (*apiwrite.Response, error) {
	return deleteSource(c, "github_app", "GitHub app")
}

func deleteSource(c *apiwrite.Call, kind, label string) (*apiwrite.Response, error) {
	source, err := findSource(c, kind, kind+"_id", label)
	if err != nil {
		return nil, err
	}
	if err := authorizeSource(c, source); err != nil {
		return nil, err
	}
	count, err := c.SourceApplications(source)
	if err != nil {
		return nil, err
	}
	if count > 0 {
		return apiwrite.Message(409, "This "+label+" is being used by "+strconv.FormatInt(count, 10)+" application(s). Please delete all applications first.")
	}
	if err := c.Delete(source); err != nil {
		return nil, err
	}
	if err := c.Audit("api."+kind+".deleted", sourceContext(c, kind, source)); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, label+" deleted successfully")
}

const (
	useTeamCredentials = "You need write access on the whole team to use team credentials, such as private keys, git sources, and S3 storages."
	maxPages           = 100
)

func openGithub(c *apiwrite.Call) (*gitsource.Client, *gitsource.Github, error) {
	app, err := findSource(c, "github_app", "github_app_id", "GitHub app")
	if err != nil {
		return nil, nil, err
	}
	client, err := gitsource.ForCall(c)
	if err != nil {
		return nil, nil, err
	}
	github, err := client.Github(c.Ctx, app.ID())
	return client, github, err
}

func githubGet(query url.Values) gitsource.GithubRequest {
	return gitsource.GithubRequest{Query: query, Timeout: 20 * time.Second, Retry: gitsource.GithubRetryShort()}
}

// Repositories is GithubController::load_repositories().
func Repositories(c *apiwrite.Call) (*apiwrite.Response, error) {
	if err := c.AuthorizeTeam("write", useTeamCredentials); err != nil {
		return nil, err
	}
	client, github, err := openGithub(c)
	if err != nil {
		return nil, err
	}
	c.SlowReply(10 * time.Minute)
	repositories := []any{}
	for page := 1; page <= maxPages; page++ {
		response, err := client.GithubDo(c.Ctx, github, "/installation/repositories", githubGet(url.Values{"per_page": {"100"}, "page": {strconv.Itoa(page)}}))
		if err != nil {
			return nil, err
		}
		body := object(response)
		if response.Status != 200 {
			message := body.Get("message")
			if message == nil {
				message = "Failed to load repositories"
			}
			return apiwrite.JSON(response.Status, apiwrite.M("message", message))
		}
		found, _ := body.Get("repositories").([]any)
		if len(found) == 0 {
			break
		}
		repositories = append(repositories, found...)
	}
	slices.SortStableFunc(repositories, func(a, b any) int { return phpvalue.Compare(repositoryName(a), repositoryName(b)) })
	return apiwrite.JSON(200, apiwrite.M("repositories", repositories))
}

func repositoryName(repository any) string {
	fields, _ := repository.(*apiwrite.Map)
	if fields == nil {
		return ""
	}
	return apiwrite.String(fields.Get("name"))
}

// object is the decoded body, or an empty object for other JSON.
func object(response *outbound.Response) *apiwrite.Map {
	value, _ := apiwrite.Decode(response.Body)
	if fields, ok := value.(*apiwrite.Map); ok {
		return fields
	}
	return apiwrite.M()
}

var repositoryPart = regexp.MustCompile(`\A[A-Za-z0-9_.-]+\n?\z`)

// Branches is GithubController::load_branches().
func Branches(c *apiwrite.Call) (*apiwrite.Response, error) {
	if err := c.AuthorizeTeam("write", useTeamCredentials); err != nil {
		return nil, err
	}
	errs, path := apiwrite.NewErrors(), "/repos"
	for _, field := range []string{"owner", "repo"} {
		value := c.Param(field)
		if !repositoryPart.MatchString(value) || value == "." || value == ".." {
			errs.Add(field, "The "+field+" is invalid.")
		}
		path += "/" + url.PathEscape(value)
	}
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	client, github, err := openGithub(c)
	if err != nil {
		return nil, err
	}
	c.SlowReply(5 * time.Minute)
	response, err := client.GithubDo(c.Ctx, github, path+"/branches", githubGet(nil))
	if err != nil {
		return nil, err
	}
	if response.Status != 200 {
		return apiwrite.JSON(response.Status, apiwrite.M("message", "Error loading branches from GitHub.", "error", object(response).Get("message")))
	}
	branches, _ := apiwrite.Decode(response.Body)
	return apiwrite.JSON(200, apiwrite.M("branches", branches))
}
