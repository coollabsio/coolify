package webauth

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Route is one web route of generated.json or routes.json.
type Route struct {
	Name       string   `json:"name"`
	Methods    string   `json:"methods"`
	URI        string   `json:"uri"`
	Pattern    string   `json:"pattern"`
	Middleware []string `json:"middleware"`
	Without    []string `json:"without"`
	Page       bool     `json:"page"`
	Default    string   `json:"default"`
	Svelte     bool     `json:"svelte"`
	PHP        bool     `json:"php"` // Only PHP serves it, because no page belongs to it.
	match      *regexp.Regexp
	// refused is the text after which a parameter does not match: Go has no (?!text).
	refused map[string]string
}

var lookahead = regexp.MustCompile(`\(\?P<(\w+)>\(\?!([\w/-]+)\)`)

func (r *Route) params(path string) (map[string]string, bool) {
	found := r.match.FindStringSubmatchIndex(path)
	if found == nil {
		return nil, false
	}
	params := map[string]string{}
	for i, name := range r.match.SubexpNames() {
		if name == "" || found[2*i] < 0 || found[2*i] == found[2*i+1] {
			continue
		}
		if text := r.refused[name]; text != "" && strings.HasPrefix(path[found[2*i]:], text) {
			return nil, false
		}
		params[name] = path[found[2*i]:found[2*i+1]]
	}
	return params, true
}

// Table is the output of tests/Support/LaravelGoWeb/manifest.php.
type Table struct {
	IconSprite string `json:"iconSprite"`
	// Announcements has the popup of a release by its version.
	Announcements map[string]json.RawMessage `json:"announcements"`
	ContactURL    string                     `json:"contactUrl"`
	BoardingPaths []string                   `json:"boardingPaths"`
	// The paths of Coolify Cloud for a user without a proved email address, and for a team without a plan.
	UnverifiedPaths   []string `json:"unverifiedPaths"`
	UnsubscribedPaths []string `json:"unsubscribedPaths"`
	TwoFactorPaths    []string `json:"twoFactorPaths"`
	Routes            []*Route `json:"routes"`
	names             map[string]*Route
}

var parameter = regexp.MustCompile(`\\\{(\w+)\\\}`)

// ParseTable reads the generated route table. The routes that only Go has come first, because the last generated route
// matches each path.
func ParseTable(raw []byte, own ...[]byte) (*Table, error) {
	t := &Table{names: map[string]*Route{}}
	if err := json.Unmarshal(raw, t); err != nil {
		return nil, err
	}
	for _, raw := range own {
		var more struct {
			Routes []*Route `json:"routes"`
		}
		if err := json.Unmarshal(raw, &more); err != nil {
			return nil, err
		}
		t.Routes = append(more.Routes, t.Routes...)
	}
	for _, route := range t.Routes {
		pattern := route.Pattern
		if pattern == "" {
			pattern = "(?s)^/" + parameter.ReplaceAllString(regexp.QuoteMeta(strings.TrimPrefix(route.URI, "/")), "(?P<$1>[^/]+)") + "$"
		}
		route.refused = map[string]string{}
		for _, part := range lookahead.FindAllStringSubmatch(pattern, -1) {
			route.refused[part[1]] = part[2]
			pattern = strings.Replace(pattern, "(?!"+part[2]+")", "", 1)
		}
		var err error
		if route.match, err = regexp.Compile(pattern); err != nil {
			return nil, fmt.Errorf("route %s: %w", route.URI, err)
		}
		t.names[route.key()] = route
	}
	return t, nil
}

func (t *Table) Named(name string) *Route { return t.names[name] }

// key is the name for App.Handle. A route without a name has its first method and its path, for example "GET security".
func (r *Route) key() string {
	if r.Name != "" {
		return r.Name
	}
	method, _, _ := strings.Cut(r.Methods, "|")
	return method + " " + r.URI
}

// ofPackage tells whether a PHP package serves the route: Horizon, Livewire or Sanctum. Nothing replaces these routes.
// Settings > Workers has the queues, and the Svelte interface reads the CSRF token from its page.
func (r *Route) ofPackage() bool {
	return slices.ContainsFunc([]string{"horizon.", "default.livewire.", "livewire.", "sanctum."}, func(prefix string) bool { return strings.HasPrefix(r.Name, prefix) })
}

// Find returns the first route for a decoded path. known tells whether the path exists with another method.
func (t *Table) Find(method, path string) (route *Route, params map[string]string, known bool) {
	path = "/" + strings.Trim(path, "/")
	for _, route := range t.Routes {
		if !slices.Contains(strings.Split(route.Methods, "|"), method) {
			continue
		}
		params, ok := route.params(path)
		if !ok {
			continue
		}
		return route, params, true
	}
	return nil, nil, slices.ContainsFunc(t.Routes, func(route *Route) bool { _, ok := route.params(path); return ok })
}

// path fills the parameters of a route URI. It panics on a missing parameter, which is a programming error.
func (t *Table) path(name string, params ...string) string {
	route := t.names[name]
	if route == nil {
		panic("webauth: no route " + name)
	}
	out := "/" + strings.TrimPrefix(route.URI, "/")
	for i := 0; i+1 < len(params); i += 2 {
		for _, placeholder := range []string{"{" + params[i] + "}", "{" + params[i] + "?}"} {
			out = strings.ReplaceAll(out, placeholder, url.PathEscape(params[i+1]))
		}
	}
	out = optionalPart.ReplaceAllString(out, "")
	if strings.Contains(out, "{") {
		panic("webauth: route " + name + " needs more parameters")
	}
	return out
}

var optionalPart = regexp.MustCompile(`/\{\w+\?\}`)

func (r *Route) has(middleware string) bool { return slices.Contains(r.Middleware, middleware) }

// Middleware that the pipeline in serve.go runs.
var supported = []string{"Authenticate", "Authenticate:web", "EnsureEmailIsVerified", "EnsureTeamWideAccess", "ForgetStaleTwoFactorChallenge",
	`Authorize:create,App\Models\Server`, "CanAccessTerminal", "CanCreateResources", "EnsureNodesEnabled", "EnsureNodesEnabled:create", "CanUpdateResource", "ConfigurePasskeys", "RedirectIfAuthenticated:web", "RequirePassword", "ThrottleRequests:login", "ThrottleRequests:two-factor",
	"UseSessionTeamApiToken", "EnsureTokenBelongsToCurrentTeamMember", "ApiSensitiveData", "ApiAbility:read", "ApiAbility:write", "ApiAbility:deploy",
	"ThrottleRequests:forgot-password", "ThrottleRequests:magic-link", "ThrottleRequests:force-password-reset", "ThrottleRequests:passkeys", "ThrottleRequests:10,1", "ThrottleRequests:60,1"}

// Middleware of the web group that a route can leave out.
var skippable = []string{"CheckForcePasswordReset", "DecideWhatToDoWithUser", "RequireTeamTwoFactor", "VerifyCsrfToken"}

func (r *Route) unsupported() string {
	for _, name := range r.Middleware {
		if !slices.Contains(supported, name) || name == "CanUpdateResource" && !r.updatesResource() {
			return name
		}
	}
	for _, name := range r.Without {
		if !slices.Contains(skippable, name) {
			return "web without " + name
		}
	}
	return ""
}
