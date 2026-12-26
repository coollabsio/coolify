// Package cloudprovider ports the Hetzner, DigitalOcean, Vultr and Hostinger
// services of app/Services. A value from a provider is a PHP value as
// apiwrite.Decode gives it: *apiwrite.Map, []any, string, int64, float64, bool
// or nil.
//
// Never hold a database transaction open during a call, and check with
// remote.Server.IsTransferredAway that this instance still manages the server.
package cloudprovider

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/outbound"
)

const rateLimited = "Rate limit exceeded. Please try again later."

// RateLimitError is RateLimitException. Its RetryAfter is 0 when the provider
// sends no Retry-After header, as in PHP.
type RateLimitError struct{ RetryAfter int64 }

func (*RateLimitError) Error() string { return rateLimited }

// APIError is CloudProviderApiException. Error() has the text of the provider,
// and SafeMessage() can go to an API client.
type APIError struct {
	Provider string
	Message  string
	Status   int
	Code     string   // Empty when the provider sent no identifier.
	Fields   []string // The invalid fields.
}

func (e *APIError) Error() string { return e.Provider + " API error: " + e.Message }

func (e *APIError) SafeMessage() string {
	p := e.Provider
	switch {
	case e.Code == "resource_limit_exceeded":
		return "Your " + p + " account has reached a resource limit, for example the server limit. Remove unused resources or ask " + p + " for a higher limit."
	case e.Code == "resource_unavailable":
		return "The selected server type, image, or location is not available now. Select a different location or server type."
	case e.Code == "uniqueness_error":
		return "A resource with the same name already exists in your " + p + " account, for example a server or an SSH key. Use a different name."
	case e.Code == "maintenance", e.Status == 423, e.Status >= 500:
		return p + " cannot process the request now. Try again later."
	case e.Status == 401:
		return "The " + p + " API token is invalid or expired. Update the cloud provider token in Coolify."
	case e.Status == 403:
		return "The " + p + " API token does not have permission for this request. Use a token with read and write access."
	case e.Status == 404:
		return p + " could not find a requested resource, for example the location, server type, image, or SSH key."
	case e.Status == 409:
		return p + " rejected the request because of a conflict with an existing resource."
	case e.Status == 422:
		text := p + " rejected the request as invalid. Check the selected values and your account limits."
		if len(e.Fields) > 0 {
			text += " Invalid fields: " + strings.Join(e.Fields, ", ") + "."
		}
		return text
	}
	text := fmt.Sprintf("%s returned HTTP %d", p, e.Status)
	if e.Code != "" {
		text += " (error code: " + e.Code + ")"
	}
	return text + "."
}

// CodeError is a plain exception of HostingerService with its code: the HTTP
// status, or 202 for an order that waits for a payment.
type CodeError struct {
	Message string
	Code    int
}

func (e *CodeError) Error() string { return e.Message }

// StatusOf is $e->getCode() of an error of this package.
func StatusOf(err error) int {
	if e, ok := errors.AsType[*APIError](err); ok {
		return e.Status
	}
	if e, ok := errors.AsType[*CodeError](err); ok {
		return e.Code
	}
	return 0
}

// errShape stands for the TypeError or the missing array key of PHP.
var errShape = errors.New("the provider sent an unexpected response")

var (
	errorCode    = regexp.MustCompile(`^[a-z_]{1,64}$`)
	invalidField = regexp.MustCompile(`(?i)^[a-z0-9_.\[\]]{1,64}$`)
)

// newAPIError keeps only a code and field names that look like identifiers.
func newAPIError(provider string, response *outbound.Response, message, code any, fields []any) error {
	text, ok := message.(string)
	if !ok {
		switch message.(type) {
		case int64, float64, bool:
			text = apiwrite.String(message)
		default:
			return errShape
		}
	}
	e := &APIError{Provider: provider, Message: text, Status: response.Status}
	if name, ok := code.(string); ok && errorCode.MatchString(strings.ToLower(name)) {
		e.Code = strings.ToLower(name)
	}
	for _, field := range fields {
		if name, ok := field.(string); ok && invalidField.MatchString(name) {
			e.Fields = append(e.Fields, name)
		}
	}
	return e
}

type client struct {
	http  *outbound.Client
	token string
	base  string
	// header is what every request sends.
	header map[string]string
}

// send makes one request. query is for a GET request, and body for a POST
// request. A POST without fields sends "[]", as PHP does.
func (c *client) send(ctx context.Context, method, path string, query url.Values, body *apiwrite.Map, retry outbound.Retry) (*outbound.Response, any, error) {
	req := outbound.Request{
		Method: method, URL: c.base + path, Query: query, Token: c.token, Retry: retry,
		Header: map[string]string{},
	}
	maps.Copy(req.Header, c.header)
	if method == http.MethodPost {
		if body == nil {
			body = apiwrite.M()
		}
		raw, err := apiwrite.Encode(body)
		if err != nil {
			return nil, nil, err
		}
		req.Body = raw
		req.Header["Content-Type"] = "application/json"
	}
	response, err := c.http.Do(ctx, req)
	if err != nil {
		return nil, nil, err
	}
	value, err := apiwrite.Decode(response.Body)
	if err != nil {
		value = nil
	}
	if response.Status == http.StatusTooManyRequests {
		return nil, nil, &RateLimitError{apiwrite.Int(response.Header.Get("Retry-After"))}
	}
	return response, value, nil
}

// statusOf returns the status behind a failed try, or 0 without a response.
func statusOf(err error) int {
	if e, ok := errors.AsType[*outbound.StatusError](err); ok {
		return e.Response.Status
	}
	return 0
}

// untilReset waits until the rate limit ends, for at most 60 seconds, and backs
// off from 100 ms after another failure.
func untilReset(attempt int, err error) time.Duration {
	if e, ok := errors.AsType[*outbound.StatusError](err); ok && e.Response.Status == http.StatusTooManyRequests {
		if reset := e.Response.Header.Get("RateLimit-Reset"); apiwrite.Bool(reset) {
			return min(max(0, time.Duration(apiwrite.Int(reset)-time.Now().Unix())*time.Second), time.Minute)
		}
	}
	return outbound.Backoff(100*time.Millisecond)(attempt, err)
}

// knownOutcome stops the repetition of a POST that the provider can already
// have executed: after a 5xx, a timeout or a lost connection. A second try
// could create and bill a second server.
func knownOutcome(method string) func(error) bool {
	return func(err error) bool {
		status := statusOf(err)
		return method != http.MethodPost || status >= 400 && status < 500
	}
}

func object(value any) (*apiwrite.Map, error) {
	switch v := value.(type) {
	case nil:
		return apiwrite.M(), nil
	case *apiwrite.Map:
		return v, nil
	case []any:
		if len(v) == 0 {
			return apiwrite.M(), nil
		}
	}
	return nil, errShape
}

func list(value any) ([]any, error) {
	switch v := value.(type) {
	case nil:
		return nil, nil
	case []any:
		return v, nil
	case *apiwrite.Map:
		out := make([]any, 0, v.Len())
		for _, key := range v.Keys() {
			out = append(out, v.Get(key))
		}
		return out, nil
	}
	return nil, errShape
}

// Get is data_get(): the value at a dotted path, or nil.
func Get(value any, path string) any {
	for key := range strings.SplitSeq(path, ".") {
		m, ok := value.(*apiwrite.Map)
		if !ok {
			return nil
		}
		value = m.Get(key)
	}
	return value
}

// ID is the id of a new resource. PHP fails when it is missing.
func ID(resource *apiwrite.Map) (int64, error) {
	if resource.Get("id") == nil {
		return 0, errShape
	}
	return apiwrite.Int(resource.Get("id")), nil
}

// filter keeps the items that are objects and pass keep.
func filter(items []any, keep func(*apiwrite.Map) bool) ([]any, error) {
	out := []any{}
	for _, item := range items {
		m, err := object(item)
		if err != nil {
			return nil, err
		}
		if keep(m) {
			out = append(out, item)
		}
	}
	return out, nil
}

// find returns the first item that match accepts, or nil.
func find(items []any, match func(*apiwrite.Map) bool) *apiwrite.Map {
	for _, item := range items {
		if m, ok := item.(*apiwrite.Map); ok && match(m) {
			return m
		}
	}
	return nil
}

// trueOrMissing is ($item[$key] ?? true) === true.
func trueOrMissing(item *apiwrite.Map, key string) bool {
	value := item.Get(key)
	return value == nil || value == true
}

// text returns a filled string, or "".
func text(value any) string {
	if s, ok := value.(string); ok && !apiwrite.Blank(s) {
		return s
	}
	return ""
}

// pause waits between two looks at a new server.
func (c *client) pause(ctx context.Context) error { return c.http.Sleep(ctx, time.Second) }

// waitFor reads a new resource again until it is ready, at most attempts times.
func (c *client) waitFor(ctx context.Context, resource *apiwrite.Map, attempts int, ready func(*apiwrite.Map) bool, read func(id any) (*apiwrite.Map, error)) (*apiwrite.Map, error) {
	if ready(resource) || !apiwrite.Bool(resource.Get("id")) {
		return resource, nil
	}
	for range attempts {
		if err := c.pause(ctx); err != nil {
			return nil, err
		}
		if resource.Get("id") == nil {
			return nil, errShape
		}
		next, err := read(resource.Get("id"))
		if err != nil {
			return nil, err
		}
		if resource = next; ready(resource) {
			break
		}
	}
	return resource, nil
}

func unique(items []any) []any {
	var out []any
	for _, item := range items {
		if !slices.ContainsFunc(out, func(other any) bool { return apiwrite.String(other) == apiwrite.String(item) }) {
			out = append(out, item)
		}
	}
	return out
}

// Keys is array_values(array_unique([$first, ...$more])) for a list of SSH keys.
func Keys(first any, more []any) []any { return unique(append([]any{first}, more...)) }

// Unique is array_values(array_unique($items)).
func Unique(items []any) []any { return unique(items) }

// Labels name the providers in messages.
var Labels = map[string]string{"hetzner": "Hetzner", "digitalocean": "DigitalOcean", "vultr": "Vultr", "hostinger": "Hostinger"}
