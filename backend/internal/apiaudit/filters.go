package apiaudit

import (
	"net/url"
	"strings"
	"unicode/utf8"

	"app/internal/apipage"
)

type filters struct {
	search, action, source string
	offset, limit          int64
}

func parseQuery(raw string) (filters, map[string][]string) {
	// PHP uses the last occurrence of a scalar and keeps bracketed values
	// as arrays. An array must fail validation even if its first item is valid.
	values := make(map[string]string)
	arrays := make(map[string]bool)
	for pair := range strings.SplitSeq(raw, "&") {
		key, value, _ := strings.Cut(pair, "=")
		key, _ = url.QueryUnescape(key)
		key, _, array := strings.Cut(strings.TrimLeft(key, " "), "[")
		switch key {
		case "search", "action", "source":
			text, err := url.QueryUnescape(value)
			if err != nil || !utf8.ValidString(text) {
				return filters{}, map[string][]string{key: {"Invalid request."}}
			}
			values[key] = strings.TrimSpace(text)
			arrays[key] = array
		}
	}
	errs := make(map[string][]string)
	for _, field := range []string{"search", "action", "source"} {
		if arrays[field] {
			errs[field] = []string{"The " + field + " field must be a string."}
		} else if field != "source" && utf8.RuneCountInString(values[field]) > 255 {
			errs[field] = []string{"The " + field + " field must not be greater than 255 characters."}
		}
	}
	f := filters{search: values["search"], action: values["action"], source: values["source"]}
	if f.action == "" {
		f.action = "all"
	}
	if arrays["source"] {
		errs["source"] = append(errs["source"], "The selected source is invalid.")
	} else {
		switch f.source {
		case "":
			f.source = "all"
		case "all", "ui", "api", "mcp", "webhook", "system", "scheduler":
		default:
			errs["source"] = []string{"The selected source is invalid."}
		}
	}

	limit, offset, failure := apipage.WithDefault(raw, 25)
	if failure != nil {
		for key, messages := range failure.Errors {
			errs[key] = messages
		}
	}
	f.limit, f.offset = limit, offset
	return f, errs
}
