package services

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/domains"
	"app/internal/phpvalue"
)

const (
	conflictMessage = "Domain conflicts detected. Use force_domain_override=true to proceed."
	conflictWarning = "Using the same domain for multiple resources can cause routing conflicts and unpredictable behavior."
)

// urlRules are shared by the create and update actions.
func urlRules() []apiwrite.FieldRules {
	return []apiwrite.FieldRules{
		apiwrite.F("urls", "array|nullable"),
		apiwrite.F("urls.*", "array:name,url"),
		apiwrite.F("urls.*.name", "string|required"),
		apiwrite.F("urls.*.url", apiwrite.RulesOf("applicationDomainRules()")...),
	}
}

func messages() apiwrite.Messages {
	all := apiwrite.MessagesOf("combinedMessages()")
	all["urls.*.array"] = "An item in the urls array has invalid fields. Only name and url fields are supported."
	return all
}

// splitURLs is the list that both controllers make of a URL field.
func splitURLs(value string) []string {
	value = phpvalue.StrTrim(strings.TrimSuffix(strings.TrimPrefix(value, ","), ","))
	var urls []string
	for url := range strings.SplitSeq(value, ",") {
		if url = phpvalue.StrTrim(url); php.Truthy(url) {
			urls = append(urls, url)
		}
	}
	return urls
}

func conflictReply(conflicts []any) *apiwrite.Map {
	return apiwrite.M("message", conflictMessage, "conflicts", conflicts, "warning", conflictWarning)
}

// refusal is what applyServiceUrls() returns instead of null.
type refusal struct {
	errors    []string
	conflicts []any
}

func (r *refusal) reply() (int, *apiwrite.Map) {
	if len(r.errors) > 0 {
		return 422, apiwrite.M("message", "Validation failed.", "errors", r.errors)
	}
	return 409, conflictReply(r.conflicts)
}

// applyURLs is applyServiceUrls(). Containers before a refused one keep their
// new domains, so the caller decides whether the transaction stays.
func applyURLs(c *apiwrite.Call, service *apiwrite.Record, in apiwrite.Input) (*refusal, error) {
	items := phpvalue.Items(in.Get("urls"))
	force := in.Boolean("force_domain_override", false)
	var all []string
	for _, item := range items {
		if value := field(item, "url"); !apiwrite.Blank(value) {
			all = append(all, splitURLs(apiwrite.String(value))...)
		}
	}
	if errs := domains.RequestErrors(all, force); len(errs) > 0 {
		return &refusal{errors: errs}, nil
	}
	store, err := composestore.LoadService(c.Unit, service)
	if err != nil {
		return nil, err
	}
	var out refusal
	for _, item := range items {
		name := field(item, "name")
		if apiwrite.Blank(name) {
			out.errors = append(out.errors, "Service container name is required to apply URLs.")
			continue
		}
		rec, err := c.Load("service_application", "service_id=$1 AND name=$2", service.ID(), apiwrite.String(name))
		if err != nil {
			return nil, err
		}
		if rec == nil {
			out.errors = append(out.errors, "Service container with '"+apiwrite.String(name)+"' not found.")
			continue
		}
		var fqdn *string
		if value := field(item, "url"); !apiwrite.Blank(value) {
			fqdn = compose.NormalizeDomains(apiwrite.String(value))
			conflicts, err := domains.Conflicts(c, compose.DomainList(fqdn), rec.UUID())
			if err != nil {
				return nil, err
			}
			if len(conflicts) > 0 && !force {
				out.conflicts = append(out.conflicts, conflicts...)
				continue
			}
		}
		if err := store.SetDomain(store.Part(rec), fqdn, true); err != nil {
			return nil, err
		}
	}
	if len(out.errors) == 0 && len(out.conflicts) == 0 {
		return nil, nil
	}
	return &out, nil
}

func field(item any, key string) any {
	if values, ok := item.(*apiwrite.Map); ok {
		return values.Get(key)
	}
	return nil
}
