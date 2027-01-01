package webauth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/websession"
)

// Context is one request after the web middleware.
type Context struct {
	context.Context
	App    *App
	R      *http.Request
	Route  *Route
	Params map[string]string
	Input  websession.Input
	// Files are the uploads of a route that HandleUpload registered, by the field name. Files that the handler does
	// not move away are deleted after the response.
	Files   map[string]websession.File
	Session *websession.Session
	Cookies *websession.Jar
	// User is nil for a guest. Team is nil until SwitchToResourceTeam or DecideWhatToDoWithUser found the team.
	User *User
	Team *Team
	// partialTeam is the team of the resource of a direct link for an Inertia partial reload. It applies to this
	// request only and is not written to the session, the cache or the user.
	partialTeam *Team
	// Token is set only for the routes of the canvas, see actAsToken. Its team comes before Team.
	Token     *access.Principal
	tokenTeam *Team
	writer    http.ResponseWriter

	scheme, host string // host has the port when it is not the default port
	path         string // decoded, without slashes at both ends
	clientIP     netip.Addr
	clientKnown  bool
	pulledFlash  *websession.Value
	settings     *Settings
	plan         *Plan // of the team planOf
	planOf       int64
	shownAs      string
	left         bool // the request signed a user out, so an audit event has no user until the next login ends
	inside       bool // HandleInertiaRequests runs, so an error page has the shared props
}

var validHost = regexp.MustCompile(`^(?:\[[a-zA-Z0-9:_\]-]+\]|(?:[a-zA-Z0-9_-]+\.?)+)$`)

func forwarded(r *http.Request, name string) string {
	value, _, _ := strings.Cut(r.Header.Get("X-Forwarded-"+name), ",")
	return strings.TrimSpace(value)
}

// origin reads the scheme and the host as Symfony does when each proxy is trusted. TrustProxies trusts "*".
func origin(r *http.Request) (scheme, host string, ok bool) {
	scheme = "http"
	switch strings.ToLower(forwarded(r, "Proto")) {
	case "https", "on", "ssl", "1":
		scheme = "https"
	case "":
		if r.TLS != nil {
			scheme = "https"
		}
	}
	host = forwarded(r, "Host")
	if host == "" {
		host = r.Host
	}
	port := portOf(forwarded(r, "Port"))
	if port == "" {
		port = portOf(host)
	}
	if at := strings.LastIndexByte(host, ':'); at >= 0 && !strings.HasSuffix(host, "]") {
		host = host[:at]
	}
	host = strings.ToLower(strings.TrimSpace(host))
	if !validHost.MatchString(host) {
		return "", "", false
	}
	if port != "" && port != map[string]string{"http": "80", "https": "443"}[scheme] {
		host += ":" + port
	}
	return scheme, host, true
}

func portOf(value string) string {
	if at := strings.LastIndexByte(value, ':'); at >= 0 {
		if strings.HasSuffix(value, "]") {
			return ""
		}
		value = value[at+1:]
	}
	if n, err := strconv.ParseUint(value, 10, 16); err != nil || n == 0 {
		return ""
	}
	return value
}

// Host is the host of the browser URL, with the port when it is not the default port.
func (c *Context) Host() string { return c.host }

func (c *Context) Root() string { return c.scheme + "://" + c.host }

// URL makes a path absolute as url() does.
func (c *Context) URL(path string) string {
	if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		return path
	}
	path, query, found := strings.Cut(path, "?")
	if path = strings.Trim(path, "/"); path != "" {
		path = "/" + path
	}
	if found {
		path += "?" + query
	}
	return c.Root() + path
}

// Path is route($name, $params, absolute: false).
func (c *Context) Path(name string, params ...string) string {
	return c.App.Table.path(name, params...)
}

// RouteURL is route($name, $params).
func (c *Context) RouteURL(name string, params ...string) string {
	return c.URL(c.Path(name, params...))
}

// FullURL is $request->fullUrl(): the query has sorted and normalized names.
func (c *Context) FullURL() string {
	out := c.Root() + strings.TrimRight(c.R.URL.EscapedPath(), "/")
	if query := c.QueryString(); query != "" {
		// Laravel writes a slash between a host without a path and the query.
		if strings.Trim(c.R.URL.EscapedPath(), "/") == "" {
			out += "/"
		}
		out += "?" + query
	}
	return out
}

// QueryString is $request->getQueryString().
func (c *Context) QueryString() string { return normalizeQuery(c.R.URL.RawQuery) }

func normalizeQuery(raw string) string {
	var out []string
	var walk func(name string, value any)
	walk = func(name string, value any) {
		switch v := value.(type) {
		case string:
			out = append(out, phpvalue.RawURLEncode(name)+"="+phpvalue.RawURLEncode(v))
		case []any:
			for i := range v {
				walk(name+"["+strconv.Itoa(i)+"]", v[i])
			}
		case map[string]any:
			for _, key := range sorted(v) {
				walk(name+"["+key+"]", v[key])
			}
		}
	}
	query := websession.ParseQuery(raw)
	for _, key := range sorted(query) {
		walk(key, query[key])
	}
	return strings.Join(out, "&")
}

func sorted(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func (c *Context) inertia() bool { return c.R.Header.Get("X-Inertia") != "" }

// Query is $request->query($name) for a single value.
func (c *Context) Query(name string) string {
	text, _ := websession.ParseQuery(c.R.URL.RawQuery)[name].(string)
	return text
}

func (c *Context) wantsJSON() bool {
	kind, _, _ := strings.Cut(c.R.Header.Get("Accept"), ",")
	return strings.Contains(kind, "/json") || strings.Contains(kind, "+json")
}

func (c *Context) ajax() bool { return c.R.Header.Get("X-Requested-With") == "XMLHttpRequest" }

func (c *Context) prefetch() bool {
	return strings.EqualFold(c.R.Header.Get("X-moz"), "prefetch") || strings.EqualFold(c.R.Header.Get("Purpose"), "prefetch") ||
		strings.EqualFold(c.R.Header.Get("Sec-Purpose"), "prefetch")
}

func (c *Context) expectsJSON() bool {
	accept, _, _ := strings.Cut(c.R.Header.Get("Accept"), ",")
	accept, _, _ = strings.Cut(strings.TrimSpace(accept), ";")
	return c.wantsJSON() || c.ajax() && c.R.Header.Get("X-PJAX") == "" && (accept == "" || accept == "*/*" || accept == "*")
}

// PathIs is $request->is() with * as wildcard. After RenderAs it checks the shown page, as PHP does after the redirect
// back, so that the menu of a form answer is the menu of its page.
func (c *Context) PathIs(patterns ...string) bool {
	path := c.path
	if c.shownAs != "" {
		shown, _, _ := strings.Cut(c.shownAs, "?")
		path = strings.Trim(shown, "/")
	}
	if path == "" {
		path = "/"
	}
	return slices.ContainsFunc(patterns, func(pattern string) bool {
		if !strings.Contains(pattern, "*") {
			return pattern == path
		}
		return regexp.MustCompile("(?s)^" + strings.ReplaceAll(regexp.QuoteMeta(pattern), `\*`, ".*") + "$").MatchString(path)
	})
}

// ClientIP is client_ip(): forwarded headers count only from the trusted proxies of the instance settings.
func (c *Context) ClientIP() string {
	if !c.clientKnown {
		trusted := ""
		if settings, err := c.Settings(); err == nil {
			trusted = settings.TrustedProxies
		} else {
			LogError("read trusted proxies", err)
		}
		c.clientIP, c.clientKnown = access.ClientIP(c.R, trusted, c.Cloud()), true
	}
	if !c.clientIP.IsValid() {
		return ""
	}
	return c.clientIP.String()
}

// requestIP is $request->ip(), which trusts the nearest forwarded address. PHP stores it in the session row.
func (c *Context) requestIP() string {
	peer, _, err := net.SplitHostPort(c.R.RemoteAddr)
	if err != nil {
		peer = c.R.RemoteAddr
	}
	chain := strings.Split(strings.Join(c.R.Header.Values("X-Forwarded-For"), ","), ",")
	for _, value := range slices.Backward(chain) {
		value = strings.TrimSpace(value)
		if host, _, err := net.SplitHostPort(value); err == nil {
			value = host
		}
		if ip, err := netip.ParseAddr(strings.Trim(value, "[]")); err == nil && ip.Zone() == "" && ip.String() != peer {
			return ip.String()
		}
	}
	return peer
}

// Response is a reply before the outer middleware.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
	// Stream writes the body of a download instead of Body, see stream.go.
	Stream func(io.Writer) error
	// intact skips the session, for a request that PHP must serve.
	intact bool
}

func Respond(status int, kind string, body []byte) *Response {
	return &Response{Status: status, Header: http.Header{"Content-Type": {kind}, "Cache-Control": {"no-cache, private"}}, Body: body}
}

// Unported tells the caller to send the request to PHP. Nothing was changed.
func Unported(reason string) *Response {
	r := Respond(http.StatusNotImplemented, "text/plain; charset=utf-8", []byte("PHP serves this request.\n"))
	r.Header.Set("X-Coolify-Runtime", "unported")
	r.Header.Set("X-Coolify-Reason", reason)
	r.intact = true
	return r
}

// JSON is response()->json().
func (c *Context) JSON(status int, body any) (*Response, error) {
	raw, err := marshal(body)
	if err != nil {
		return nil, err
	}
	return Respond(status, "application/json", raw), nil
}

// Text is a string that a PHP route returns.
func (c *Context) Text(text string) *Response {
	return Respond(http.StatusOK, "text/html; charset=utf-8", []byte(text))
}

// Empty is new JsonResponse(”, $status).
func (c *Context) Empty(status int) *Response {
	r := Respond(status, "application/json", []byte(`""`))
	if status == http.StatusNoContent {
		r.Body = nil
		r.Header.Del("Content-Type")
	}
	return r
}

// Redirect is redirect($location). Pass only URLs of this instance. Use Intended or Back for stored URLs.
func (c *Context) Redirect(location string) *Response {
	r := Respond(http.StatusFound, "text/html; charset=utf-8", []byte("Redirecting\n"))
	r.Header.Set("Location", c.URL(location))
	return r
}

// sameHost accepts a stored URL only when it points to this instance. PHP does not check this.
func (c *Context) sameHost(location string) bool {
	u, err := url.Parse(location)
	return err == nil && u.User == nil && (u.Scheme == "http" || u.Scheme == "https") && strings.EqualFold(u.Host, c.host) &&
		!strings.ContainsAny(location, "\\\r\n\t")
}

// Guest is redirect()->guest(): it keeps the URL for Intended.
func (c *Context) Guest(location string) *Response {
	intended := c.previous()
	if c.R.Method == http.MethodGet && !c.expectsJSON() {
		intended = c.FullURL()
	}
	c.Session.Put("url.intended", intended)
	return c.Redirect(location)
}

// Intended is redirect()->intended('/').
func (c *Context) Intended() *Response {
	location, _ := c.Session.Pull("url.intended").Str()
	if !c.sameHost(location) {
		location = "/"
	}
	return c.Redirect(location)
}

// RefererPath is the path of the page of this instance that sent the form, or "".
func (c *Context) RefererPath() string {
	sender, err := url.Parse(c.R.Header.Get("Referer"))
	if err != nil || !strings.EqualFold(sender.Hostname(), Hostname(c.host)) {
		return ""
	}
	if sender.Path == "" {
		return "/"
	}
	return sender.Path
}

func (c *Context) previous() string {
	stored := ""
	if c.Session != nil { // An error page can come before the session.
		stored = c.Session.String("_previous.url")
	}
	for _, location := range []string{c.R.Header.Get("Referer"), stored} {
		if c.sameHost(location) {
			return location
		}
	}
	return c.URL("/")
}

// Back is back(). Flash the errors before.
func (c *Context) Back() *Response { return c.Redirect(c.previous()) }

// Abort is abort($status, $message).
type Abort struct {
	Status  int
	Message string
	Header  http.Header
	// forbidden is an AuthorizationException, which has its own JSON body.
	forbidden bool
}

func (e *Abort) Error() string { return fmt.Sprintf("%d %s", e.Status, e.Message) }

// NotFound is a 404. Use it for a record of another team, so that the answer does not tell that it exists.
var NotFound = &Abort{Status: http.StatusNotFound}

// Missing is the 404 of firstOrFail() for a model, for example "Project".
func Missing(model string) *Abort {
	return &Abort{Status: http.StatusNotFound, Message: `No query results for model [App\Models\` + model + "]."}
}

// Forbidden is a denied policy.
var Forbidden = &Abort{Status: http.StatusForbidden, Message: "This action is unauthorized.", forbidden: true}

// Refusal is an exception of PHP code with a text for the user.
type Refusal string

func (r Refusal) Error() string { return string(r) }

// Invalid is a ValidationException.
type Invalid struct {
	Errors []websession.FieldError
	Status int
}

func (e *Invalid) Error() string { return "invalid input" }

// Summary is the message of the ValidationException.
func (e *Invalid) Summary() string {
	return apiwrite.Summary(e.Errors[0].Message, len(e.Errors))
}

// Fail makes an *Invalid with one message.
func Fail(field, message string) *Invalid {
	return &Invalid{Errors: []websession.FieldError{{Field: field, Message: message}}}
}

func (c *Context) invalid(e *Invalid) *Response {
	if c.expectsJSON() {
		messages := inertia.Props{}
		for _, item := range e.Errors {
			messages = messages.With(item.Field, append(stringsOf(messages.Get(item.Field)), item.Message))
		}
		status := e.Status
		if status == 0 {
			status = http.StatusUnprocessableEntity
		}
		r, _ := c.JSON(status, inertia.P("message", e.Summary(), "errors", messages))
		return r
	}
	input := map[string]any{}
	for key, value := range c.Input {
		if !slices.Contains([]string{"current_password", "password", "password_confirmation"}, key) {
			input[key] = value
		}
	}
	c.Session.FlashInput(input)
	c.Session.FlashErrors(c.Input.String("_error_bag"), e.Errors...)
	return c.Back()
}

func stringsOf(value any) []string {
	list, _ := value.([]string)
	return list
}

func LogError(what string, err error) {
	// The browser left the page before the answer was ready.
	if errors.Is(err, context.Canceled) {
		return
	}
	log.Printf("web: %s: %v", what, err)
}
