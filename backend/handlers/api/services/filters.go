package services

import (
	"net/url"
	"strings"
	"unicode/utf8"

	"app/internal/apipage"
	"app/internal/apiview"
)

func parseFilters(raw string) (apiview.ServiceFilters, map[string][]string) {
	limit, offset, invalid := apipage.Pagination(raw)
	result := apiview.ServiceFilters{Limit: limit, Offset: offset}
	issues := map[string][]string{}
	if invalid != nil {
		issues = invalid.Errors
	}
	keys := map[string]*string{"project_uuid": &result.Project, "environment_uuid": &result.Environment, "server_uuid": &result.Server, "name": &result.Name, "status": &result.Status}
	for pair := range strings.SplitSeq(raw, "&") {
		k, v, _ := strings.Cut(pair, "=")
		key, _ := url.QueryUnescape(k)
		key, _, array := strings.Cut(key, "[")
		field := keys[key]
		if field == nil {
			continue
		}
		delete(issues, key)
		attr := strings.ReplaceAll(key, "_", " ")
		val, err := url.QueryUnescape(v)
		val = strings.TrimSpace(val)
		if array || err != nil {
			issues[key] = []string{"The " + attr + " field must be a string."}
		} else if utf8.RuneCountInString(val) > 255 {
			issues[key] = []string{"The " + attr + " field must not be greater than 255 characters."}
		}
		*field = val
	}
	result.Status = strings.ToLower(result.Status)
	return result, issues
}
