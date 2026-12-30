package clusterapplications

import (
	"errors"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/domains"
	"app/internal/workload"
	"app/models"
)

// Domains saves the domains, the redirects and the proxy options. An error in one of them saves nothing.
func Domains(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Write, isApplication)
	if err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	fields := []apiwrite.FieldRules{
		apiwrite.F("domains", "sometimes|array|max:100"), apiwrite.F("domains.*", "string|max:2048"),
		apiwrite.F("force_https", "sometimes|boolean"), apiwrite.F("www_redirect", "sometimes|string|in:both,www,non-www"), apiwrite.F("permanent_redirect", "sometimes|boolean"),
	}
	if errs := in.Validate(apiwrite.APIMessages(nil), fields...).Extra(in, append([]string{"domains", "force_https", "www_redirect", "permanent_redirect"}, workload.OptionFields...)...); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}

	change := workload.SettingsChange{Sees: sees(c)}
	if in.Has("domains") {
		change.Domains = workload.FromURLs(urls(in.Get("domains")))
	}
	if in.Has("force_https") {
		change.Redirects.HTTPS = new(in.Boolean("force_https", false))
	}
	if in.Has("www_redirect") {
		change.Redirects.WWW = new(in.Text("www_redirect"))
	}
	if in.Has("permanent_redirect") {
		change.Redirects.Permanent = new(in.Boolean("permanent_redirect", false))
	}
	if options := in.Only(workload.OptionFields...); options.Len() > 0 {
		change.Options = &options
	}
	err = workload.SaveIngress(c.Unit, found.ID, change)
	if invalid, ok := errors.AsType[*workload.Invalid](err); ok {
		return nil, apiwrite.Invalid(invalid.Errors)
	}
	if err != nil {
		return nil, answer(err)
	}
	if err := models.Refresh(c.Ctx, found); err != nil {
		return nil, err
	}
	list, err := present(c, []*models.NodeWorkload{found})
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, list[0])
}

// sees tells whether the token can see the resource that already has a domain.
func sees(c *apiwrite.Call) func(domains.Place) (bool, error) {
	return func(place domains.Place) (bool, error) {
		return place.Team == c.P.TeamID && c.P.Allows(clusternode.Read, place.Project, place.Environment, place.Resource), nil
	}
}

func urls(value any) []string {
	list := []string{}
	items, _ := value.([]any)
	for _, item := range items {
		list = append(list, apiwrite.String(item))
	}
	return list
}
