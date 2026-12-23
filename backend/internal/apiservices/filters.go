package apiservices

import (
	"net/url"
	"strings"
	"unicode/utf8"

	"app/internal/apipage"
)

type filters struct {
	project, environment, name, server, status string
	limit, offset                              int64
}

func validate(raw string) (filters, map[string][]string) {
	limit, offset, invalid := apipage.Pagination(raw)
	result := filters{limit: limit, offset: offset}
	issues := map[string][]string{}
	if invalid != nil {
		issues = invalid.Errors
	}
	keys := map[string]*string{"project_uuid": &result.project, "environment_uuid": &result.environment, "server_uuid": &result.server, "name": &result.name, "status": &result.status}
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
	result.status = strings.ToLower(result.status)
	return result, issues
}
