package webauth

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"runtime/debug"
	"slices"
	"strings"

	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/memorybudget"
	"app/internal/nodelink"
	"app/internal/nophp"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/websession"
)

func marshal(value any) ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimRight(out.Bytes(), "\n"), nil
}

// ServeHTTP runs a request through the web middleware of app/Http/Kernel.php in the order that PHP sorts it.
func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	response, c := a.serve(w, r)
	if response.Status == http.StatusOK && r.Method == http.MethodHead {
		defer func() { response.Body = nil }()
	}
	if response.Stream != nil {
		response.allowTime(w)
	}
	header := w.Header()
	maps.Copy(header, response.Header)
	if c != nil && c.Session != nil && !response.intact {
		// VerifyCsrfToken sends the token.
		checked := c.Route == nil || !slices.Contains(c.Route.Without, "VerifyCsrfToken")
		c.Cookies.Write(w, c.Session, checked && response.Status != statusPageExpired)
	}
	w.WriteHeader(response.Status)
	switch {
	case r.Method == http.MethodHead:
	case response.Stream != nil:
		response.copyTo(w)
	default:
		_, _ = w.Write(response.Body)
	}
}

func (a *App) serve(w http.ResponseWriter, r *http.Request) (*Response, *Context) {
	r = r.WithContext(memorybudget.Covered(r.Context())) // This function reserves the memory of the body.
	c := &Context{Context: a.Write.Context(r.Context()), App: a, R: r, writer: w}
	var ok bool
	if c.scheme, c.host, ok = origin(r); !ok {
		return Respond(http.StatusBadRequest, "text/plain; charset=utf-8", []byte("Bad Request\n")), nil
	}
	c.path = strings.Trim(r.URL.Path, "/")
	c.Cookies = a.Session.Jar(r, c.scheme == "https", a.Crypt, a.Now())
	if closed := c.maintenance(); closed != nil {
		return closed, nil
	}
	var memory memorybudget.Reservation
	defer memory.Release()
	input, files, err := c.readInput(w, &memory)
	defer websession.RemoveFiles(files)
	switch {
	case errors.Is(err, websession.ErrTooLarge):
		return Respond(http.StatusRequestEntityTooLarge, "text/plain; charset=utf-8", nil), nil
	case errors.Is(err, websession.ErrBusy):
		busy := Respond(http.StatusServiceUnavailable, "text/plain; charset=utf-8", []byte("Too many large requests. Try again later.\n"))
		busy.Header.Set("Retry-After", "30")
		return busy, nil
	case err != nil && !nophp.On():
		return Unported("the request body"), nil
	case err != nil:
		// A guest gets the answer of the middleware, for example the way to the sign-in, without his file.
		session, failed := a.Sessions.Load(c, c.Cookies.SessionID())
		if failed == nil {
			if _, signedIn := session.Int(loginKey); signedIn {
				return a.standalone(&Abort{Status: http.StatusBadRequest}), nil
			}
		}
		input = websession.Input{}
	}
	c.Input, c.Files = input, files
	method := r.Method
	if method == http.MethodPost {
		override := strings.ToUpper(input.String("_method"))
		if override == "" {
			override = strings.ToUpper(r.Header.Get("X-HTTP-Method-Override"))
		}
		// A POST cannot become a GET, which would skip the CSRF check.
		if slices.Contains([]string{http.MethodPut, http.MethodPatch, http.MethodDelete}, override) {
			method = override
			c.R = r.Clone(r.Context())
			c.R.Method = method
		}
	}
	var known bool
	if c.Route, c.Params, known = a.Table.Find(method, r.URL.Path); c.Route == nil {
		if known || c.uiStack("") != "svelte" {
			return c.absent(), nil
		}
		response, err := c.errorPage(&Abort{Status: http.StatusNotFound}, false)
		if err != nil {
			LogError("render error page", err)
			response = a.standalone(&Abort{Status: http.StatusNotFound})
		}
		return response, nil
	}
	if c.Route.URI == "{any}" && c.unlisted() {
		return c.absent(), nil
	}
	handler := a.handlers[c.Route.key()]
	if handler == nil {
		if c.Route.PHP || c.Route.ofPackage() {
			return c.absent(), nil
		}
		return c.cannot("route"), nil
	}
	// The classic (Livewire) version of a page is a PHP page.
	if (c.Route.Page || c.Route.Svelte) && method != http.MethodPost && c.uiStack(c.Route.Default) != "svelte" {
		return Unported("classic UI"), nil
	}
	c.Session, err = a.Sessions.Load(c, c.Cookies.SessionID())
	if errors.Is(err, websession.ErrUnreadable) && nophp.On() {
		// No PHP can read the old value, so the user signs in again.
		c.Session, err = a.Sessions.Load(c, "")
	}
	if err != nil {
		LogError("open session", err)
		return c.noSession(), nil
	}
	if err := a.Sessions.Collect(c); err != nil {
		LogError("delete expired sessions", err)
	}
	teamAtStart, hadTeam := c.Session.TeamID()

	response, err := caught(func() (*Response, error) { return c.stateful(handler) })
	if err != nil {
		if response, err = c.fail(err); err != nil {
			LogError("answer "+c.Route.URI, err)
			response = c.broken()
		}
	}
	if response.intact {
		if nophp.On() && response.Status == http.StatusNotImplemented {
			response = c.cannot(response.Header.Get("X-Coolify-Reason"))
		}
		return response, c
	}
	if err := a.Sessions.KeepConcurrentTeam(c, c.Session, teamAtStart, hadTeam); err != nil {
		LogError("read team of the session", err)
		return c.noSession(), nil
	}
	if method == http.MethodGet && !c.ajax() && !c.prefetch() {
		c.Session.Put("_previous.url", c.FullURL())
		c.Session.Put("_previous.route", phpvalue.OrNil(c.Route.Name))
	}
	visitor := websession.Visitor{IP: c.requestIP(), UserAgent: r.UserAgent()}
	if c.User != nil {
		visitor.User = &c.User.ID
	}
	if err := a.Sessions.Save(c, c.Session, visitor); err != nil {
		LogError("save session", err)
		c.Session = nil
		return c.broken(), nil
	}
	if location := response.Header.Get("Location"); location != "" && c.Query("ui") == "svelte" && !c.inertia() {
		response.Header.Set("Location", c.keepSvelte(location))
	}
	// EnsureGetOnRedirect of Inertia is a global middleware.
	if response.Status == http.StatusFound && c.inertia() && slices.Contains([]string{http.MethodPut, http.MethodPatch, http.MethodDelete}, method) {
		response.Status = http.StatusSeeOther
	}
	return response, c
}

// unlisted tells whether PHP can have a route for a path that the route table does not list: the table has no routes of the
// API, and none of the previews and tools of a development instance.
func (c *Context) unlisted() bool {
	return c.path == "api" || strings.HasPrefix(c.path, "api/") || c.App.Env == "local" && strings.HasPrefix(c.path, "_")
}

// statusPageExpired is the status of Laravel for a wrong CSRF token.
const statusPageExpired = 419

// caught turns a panic into an error. The server would close the connection, and Nginx would show the page of a start that reloads.
func caught(run func() (*Response, error)) (response *Response, err error) {
	defer func() {
		if value := recover(); value != nil {
			response, err = nil, fmt.Errorf("panic: %v\n%s", value, debug.Stack())
		}
	}()
	return run()
}

// stateful runs the middleware after StartSession.
func (c *Context) stateful(handler Handler) (*Response, error) {
	if !slices.Contains(c.Route.Without, "VerifyCsrfToken") && !c.Session.Verified(c.R, c.Input, c.App.Crypt) {
		// Do not open a remember-me login for a request without a CSRF token.
		if id, ok := c.Session.Int(loginKey); ok {
			var err error
			if c.User, err = LoadUser(c, c.App.DB, "id=$1", id); err != nil {
				return nil, err
			}
		}
		if c.User != nil && (c.Route.Name == "login.store" || c.Route.Name == "two-factor.login.store") {
			return c.Intended(), nil
		}
		return nil, &Abort{Status: statusPageExpired, Message: "CSRF token mismatch."}
	}
	if err := c.authenticate(); err != nil {
		return nil, err
	}
	if c.User == nil && (c.Route.has("Authenticate") || c.Route.has("Authenticate:web")) {
		if c.expectsJSON() {
			return c.JSON(http.StatusUnauthorized, map[string]string{"message": "Unauthenticated."})
		}
		return c.Guest(c.Path("login")), nil
	}
	limits := http.Header{}
	for _, middleware := range c.Route.Middleware {
		name, found := strings.CutPrefix(middleware, "ThrottleRequests:")
		if !found {
			continue
		}
		refused, header, err := c.throttle(name)
		if err != nil || refused != nil {
			return refused, err
		}
		limits = header
	}
	if refused, err := c.authenticateSession(); refused != nil || err != nil {
		return refused, err
	}
	response, err := c.page(handler)
	if err != nil {
		if response, err = c.fail(err); err != nil {
			return nil, err
		}
	}
	maps.Copy(response.Header, limits)
	return response, nil
}

// page runs the middleware that needs the user and the team, then the handler inside HandleInertiaRequests.
func (c *Context) page(handler Handler) (*Response, error) {
	for _, step := range []struct {
		name string
		run  func() (*Response, error)
	}{{"CheckForcePasswordReset", c.checkForcePasswordReset}, {"SwitchToResourceTeam", c.switchToResourceTeam}, {"DecideWhatToDoWithUser", c.decideWhatToDo},
		{"RequireTeamTwoFactor", c.requireTeamTwoFactor}} {
		if slices.Contains(c.Route.Without, step.name) {
			continue
		}
		if response, err := step.run(); response != nil || err != nil {
			return response, err
		}
	}
	if id, ok := c.Session.TeamID(); ok && c.User != nil && slices.Contains(c.Route.Without, "DecideWhatToDoWithUser") {
		c.Team = c.User.TeamByID(id)
	}
	if c.Route.Name == "passkey.destroy" {
		// PHP loads the record of the address before the middleware of the route.
		if _, _, err := c.PasskeyOwner(); err != nil {
			return nil, err
		}
	}
	c.inside = true
	response, err := c.inner(handler)
	failed := err != nil
	if failed {
		if response, err = c.fail(err); err != nil {
			return nil, err
		}
	}
	if response.intact {
		return response, nil
	}
	// PreventHtmlTransform. PHP does not reach it with an error page.
	if (!failed || response.Header.Get("Location") != "") && strings.HasPrefix(response.Header.Get("Content-Type"), "text/html") && !strings.Contains(response.Header.Get("Cache-Control"), "no-transform") {
		response.Header.Set("Cache-Control", strings.Trim(response.Header.Get("Cache-Control")+", no-transform", ", "))
	}
	return c.afterInertia(response), nil
}

// ensureNodes hides the pages of clusters while Nodes are off. A page that creates nothing stays open for the Nodes that exist.
func (c *Context) ensureNodes(create bool) error {
	shown, err := clusternode.Enabled(c)
	if err == nil && !shown && !create {
		shown, err = nodelink.InUse(c)
	}
	if err == nil && !shown {
		err = NotFound
	}
	return err
}

func (c *Context) inner(handler Handler) (*Response, error) {
	if c.Route.actsAsToken() {
		if refused, err := c.actAsToken(); refused != nil || err != nil {
			return refused, err
		}
	}
	for _, name := range c.Route.Middleware {
		switch name { // The routes have them in both orders.
		case "EnsureNodesEnabled", "EnsureNodesEnabled:create":
			if err := c.ensureNodes(name == "EnsureNodesEnabled:create"); err != nil {
				return nil, err
			}
		case "EnsureTeamWideAccess":
			if err := c.ensureTeamWide(); err != nil {
				return nil, err
			}
		case "CanAccessTerminal":
			if !c.Team.Admin() {
				return nil, &Abort{Status: http.StatusForbidden, Message: "Access to terminal functionality is restricted to team administrators"}
			}
		}
	}
	if c.Token != nil {
		if refused := c.lacksAbility(); refused != nil {
			return refused, nil
		}
	}
	if strings.HasPrefix(c.Route.Name, "passkey.") {
		if party, err := c.RelyingParty(); err != nil || party == nil {
			return nil, cmp.Or(err, error(NotFound))
		}
	}
	if c.Route.has("ForgetStaleTwoFactorChallenge") {
		if err := c.forgetStaleChallenge(); err != nil {
			return nil, err
		}
	}
	if c.Route.has("RedirectIfAuthenticated:web") && c.User != nil {
		return c.Redirect("/"), nil
	}
	if c.Route.has("RequirePassword") {
		required, err := c.RequiresPassword()
		if err != nil {
			return nil, err
		}
		if required && !c.RecentlyConfirmed() {
			if c.expectsJSON() {
				return c.JSON(http.StatusLocked, map[string]string{"message": "Password confirmation required."})
			}
			return c.Guest(c.Path("password.confirm")), nil
		}
	}
	if c.Route.has(`Authorize:create,App\Models\Server`) && !c.Team.Admin() {
		return nil, Forbidden
	}
	if c.Route.has("CanUpdateResource") {
		if err := c.canUpdateResource(); err != nil {
			return nil, err
		}
	}
	if c.Route.has("CanCreateResources") {
		if err := c.canCreateResources(); err != nil {
			return nil, err
		}
	}
	return handler(c)
}

// fail turns an error into the response of the PHP exception handler.
func (c *Context) fail(err error) (*Response, error) {
	var invalid *Invalid
	if errors.As(err, &invalid) {
		return c.invalid(invalid), nil
	}
	var (
		abort *Abort
		noKey *remote.NoKey
	)
	if errors.As(err, &noKey) {
		abort = &Abort{Status: http.StatusNotFound, Message: noKey.Error()}
	} else if !errors.As(err, &abort) {
		LogError(c.R.Method+" "+c.Route.URI, err)
		abort = &Abort{Status: http.StatusInternalServerError, Message: "Server Error"}
		if large, ok := errors.AsType[*outbound.TooLarge](err); ok {
			abort = &Abort{Status: http.StatusBadGateway, Message: large.Message}
		}
	}
	var response *Response
	switch {
	case c.expectsJSON() && abort.forbidden:
		message := abort.Message
		if message == "" || message == Forbidden.Message {
			message = "You are not authorized to perform this action."
		}
		response, err = c.JSON(abort.Status, inertia.P("message", message, "error", "Unauthorized"))
	case c.expectsJSON():
		if response, err = c.JSON(abort.Status, map[string]string{"message": abort.Message}); err == nil {
			maps.Copy(response.Header, abort.Header)
		}
	case c.uiStack("") == "svelte" && slices.Contains(errorPages, abort.Status):
		response, err = c.errorPage(abort, c.inside)
	default:
		err = nil
		response = c.classicError(abort)
	}
	return response, err
}

// classicError has the status and the headers of the classic error page.
func (c *Context) classicError(abort *Abort) *Response {
	response := c.App.standalone(abort)
	if c.inside {
		response.Header.Set("Cache-Control", response.Header.Get("Cache-Control")+", no-transform")
	}
	return response
}

var errorPages = []int{400, 401, 402, 403, 404, 419, 429, 500, 503}

// chosenUI is the version that this request asks for: ?ui=, then an Inertia visit.
func (c *Context) chosenUI() string {
	if ui := c.Query("ui"); ui == "svelte" || ui == "livewire" {
		return ui
	}
	if c.inertia() {
		return "svelte"
	}
	return ""
}

// PreferredUI is the version that the user or the instance chose, or "".
func (c *Context) PreferredUI() string {
	if nophp.On() {
		return "svelte" // The classic interface is PHP.
	}
	for _, ui := range []string{c.Cookies.Get("coolify_ui_stack"), c.App.UIStack} {
		if ui == "svelte" || ui == "livewire" {
			return ui
		}
	}
	return ""
}

func (c *Context) uiStack(fallback string) string {
	if nophp.On() {
		return "svelte" // The classic interface is PHP.
	}
	for _, ui := range []string{c.chosenUI(), c.PreferredUI(), fallback} {
		if ui != "" {
			return ui
		}
	}
	return "livewire"
}

// SvelteURIs lists the pages that open in the Svelte version for this request.
func (c *Context) SvelteURIs() []string {
	uris := []string{}
	for _, route := range c.App.Table.Routes {
		if route.Page && route.Svelte && c.uiStack(route.Default) == "svelte" {
			uris = append(uris, "/"+strings.TrimPrefix(route.URI, "/"))
		}
	}
	return uris
}

// keepSvelte keeps ?ui=svelte on a redirect to a page of this instance with a Svelte version.
func (c *Context) keepSvelte(location string) string {
	target, err := url.Parse(location)
	if err != nil || !strings.EqualFold(target.Hostname(), Hostname(c.host)) || target.Query().Has("ui") || c.PreferredUI() == "svelte" {
		return location
	}
	route, _, _ := c.App.Table.Find(http.MethodGet, target.Path)
	if route == nil || !route.Svelte {
		return location
	}
	location, fragment, found := strings.Cut(location, "#")
	separator := "?"
	if strings.Contains(location, "?") {
		separator = "&"
	}
	location += separator + "ui=svelte"
	if found {
		location += "#" + fragment
	}
	return location
}

func Hostname(host string) string {
	if at := strings.LastIndexByte(host, ':'); at >= 0 && !strings.HasSuffix(host, "]") {
		return host[:at]
	}
	return host
}
