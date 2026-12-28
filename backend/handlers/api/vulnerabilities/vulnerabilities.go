// Package vulnerabilities answers the API requests for the image scan results of a team.
package vulnerabilities

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"app/internal/api"
	"app/internal/apipage"
	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/vulnerabilities"
)

const maxPerPage = 200

func invalid(errs any) map[string]any {
	return map[string]any{"message": "Validation failed.", "errors": errs}
}

func query(r *http.Request) (apiwrite.Input, error) {
	return (&apiwrite.Call{R: &http.Request{URL: r.URL}}).All()
}

// listParameter reads a comma-separated filter. Its second result is the 422 body.
func listParameter(in apiwrite.Input, name string, allowed []string) ([]string, any) {
	failure := func(text string) any { return invalid(map[string][]string{name: {text}}) }
	raw := in.Get(name)
	if raw == nil {
		return nil, nil
	}
	text, ok := raw.(string)
	if !ok {
		return nil, failure("The " + name + " must be a comma-separated string.")
	}
	var values []string
	for value := range strings.SplitSeq(phpvalue.ASCIILower(text), ",") {
		if value = phpvalue.Trim(value); !apiwrite.Bool(value) {
			continue
		}
		if !slices.Contains(allowed, value) {
			return nil, failure("Allowed values: " + strings.Join(allowed, ", ") + ".")
		}
		values = append(values, value)
	}
	return values, nil
}

// Index gives the security status of every resource of the team.
func Index(c *api.Context) {
	w, r := c.W, c.R
	limit, offset, failure := apipage.Pagination(r.URL.RawQuery)
	if failure != nil {
		apipage.Write(w, 422, failure)
		return
	}
	in, err := query(r)
	if err != nil {
		apipage.Failed(w)
		return
	}
	statuses, body := listParameter(in, "status", vulnerabilities.StatusOrder)
	if body != nil {
		apipage.Write(w, 422, body)
		return
	}
	rows, err := vulnerabilities.List(r, c.DB, c.P, statuses)
	if err != nil {
		apipage.Failed(w)
		return
	}
	if limit > 0 {
		w.Header().Set("X-Total-Count", strconv.Itoa(len(rows)))
		rows = vulnerabilities.Paginate(rows, offset, limit)
	}
	apipage.Write(w, 200, rows)
}

func Application(c *api.Context) {
	show(c, "application")
}

func Service(c *api.Context) {
	show(c, "service")
}

func Database(c *api.Context) {
	show(c, "database")
}

func readFilters(in apiwrite.Input) (f vulnerabilities.Filters, failure any) {
	errs := in.Validate(apiwrite.APIMessages(nil),
		apiwrite.F("state", "nullable|string"),
		apiwrite.F("severity", "nullable|string"),
		apiwrite.F("image", "nullable|string|max:1000"),
		apiwrite.F("search", "nullable|string|max:200"),
		apiwrite.F("page", "nullable", "integer", "min:1", "max:"+strconv.Itoa(1<<63/maxPerPage+1)),
		apiwrite.F("per_page", "nullable", "integer", "min:1", "max:"+strconv.Itoa(maxPerPage)),
	)
	if errs.Any() {
		return f, invalid(errs)
	}
	if f.States, failure = listParameter(in, "state", vulnerabilities.FindingStates); failure != nil {
		return f, failure
	}
	if f.Severities, failure = listParameter(in, "severity", vulnerabilities.Severities); failure != nil {
		return f, failure
	}
	f.Image, f.Search, f.Limit = phpvalue.Trim(in.Text("image")), strings.ToLower(phpvalue.Trim(in.Text("search"))), 50
	if in.Get("per_page") != nil {
		f.Limit = apiwrite.Int(in.Get("per_page"))
	}
	if in.Get("page") != nil {
		f.Offset = (apiwrite.Int(in.Get("page")) - 1) * f.Limit
	}
	return f, nil
}

func show(c *api.Context, kind string) {
	w, r := c.W, c.R
	in, err := query(r)
	if err != nil {
		apipage.Failed(w)
		return
	}
	filter, failure := readFilters(in)
	if failure != nil {
		apipage.Write(w, 422, failure)
		return
	}
	body, count, err := vulnerabilities.Show(r, c.DB, c.P, kind, r.PathValue("uuid"), filter)
	if err != nil {
		apipage.Failed(w)
		return
	}
	if body == nil {
		apipage.Message(w, 404, phpvalue.UCFirst(kind)+" not found.")
		return
	}
	w.Header().Set("X-Total-Count", strconv.Itoa(count))
	apipage.Write(w, 200, body)
}
