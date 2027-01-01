package webauth

import (
	"bytes"
	_ "embed"
	"html/template"
	"maps"
	"net/http"

	"app/internal/downtime"
	"app/internal/nophp"
)

//go:embed standalone.html
var standaloneHTML string

var standalonePage = template.Must(template.New("error").Parse(standaloneHTML))

type errorText struct{ Title, Description string }

// errorTexts are the texts of pages/Error.svelte.
var errorTexts = map[int]errorText{
	400: {"Bad request", "The request could not be understood by the server due to malformed syntax."},
	401: {"You shall not pass!", "You don't have permission to access this page."},
	402: {"Payment required", "A valid subscription or payment is required to continue."},
	403: {"You shall not pass!", "You don't have permission to access this page."},
	404: {"How did you get here?", "Sorry, we couldn't find the page you're looking for."},
	419: {"This page is definitely old, not like you!", "Your session has expired. Please log in again to continue."},
	429: {"Woah, slow down there!", "You're making too many requests. Please wait a few seconds before trying again."},
	500: {"Wait, this is not cool...", "An error occurred. The log of the Coolify container has the reason."},
	501: {"Not available yet", "This page is not available yet in this version of Coolify."},
	503: {"We are working on serious things.", "Service unavailable. Be right back. Thanks for your patience."},
}

// standalone is an error page that needs nothing: no session, database, script or built frontend. It is for an error that
// the page of the interface cannot show.
func (a *App) standalone(abort *Abort) *Response {
	text, found := errorTexts[abort.Status]
	if !found {
		text = errorText{http.StatusText(abort.Status), "The server refused this request."}
	}
	if abort.Message != "" && (abort.Status == http.StatusBadRequest || abort.Status == http.StatusForbidden || abort.Status == http.StatusUnprocessableEntity) {
		text.Description = abort.Message
	}
	var page bytes.Buffer
	if err := standalonePage.Execute(&page, struct {
		errorText
		Status  int
		Contact string
	}{text, abort.Status, a.Table.ContactURL}); err != nil {
		LogError("render the error page", err)
	}
	response := Respond(abort.Status, "text/html; charset=utf-8", page.Bytes())
	maps.Copy(response.Header, abort.Header)
	return response
}

// broken answers an error of Go itself that comes before or after the page.
func (c *Context) broken() *Response {
	if c.expectsJSON() {
		return Respond(http.StatusInternalServerError, "application/json", []byte(`{"message":"Server Error"}`))
	}
	return c.App.standalone(&Abort{Status: http.StatusInternalServerError})
}

const pendingRouteMessage = "This page is not available yet in this version of Coolify."

// cannot answers a request that Go cannot serve: PHP gets it, or without PHP it fails.
func (c *Context) cannot(reason string) *Response {
	if !nophp.On() {
		return Unported(reason)
	}
	_ = nophp.Refused(c.R.Method+" /"+c.path, reason)
	if reason == "route" {
		return c.pendingRoute()
	}
	response := c.broken()
	response.intact = true
	return response
}

// pendingRoute answers a known route that Go does not serve yet.
func (c *Context) pendingRoute() *Response {
	abort := &Abort{Status: http.StatusNotImplemented, Message: pendingRouteMessage}
	response, err := c.refused(abort)
	if err != nil {
		LogError("render unavailable page", err)
		response = c.App.standalone(abort)
	}
	response.intact = true
	return response
}

// noSession answers when the sessions cannot be read. The page of the interface needs one.
func (c *Context) noSession() *Response {
	if !nophp.On() {
		return Unported("session")
	}
	return c.broken()
}

// absent answers a path that this server does not have.
func (c *Context) absent() *Response {
	if !nophp.On() {
		return Unported("no route")
	}
	response, err := c.refused(&Abort{Status: http.StatusNotFound})
	if err != nil {
		LogError("render error page", err)
		return c.App.standalone(&Abort{Status: http.StatusNotFound})
	}
	return response
}

// refused is an answer without a session.
func (c *Context) refused(abort *Abort) (*Response, error) {
	if c.expectsJSON() && !c.inertia() {
		response, err := c.JSON(abort.Status, map[string]string{"message": abort.Message})
		if err == nil {
			maps.Copy(response.Header, abort.Header)
		}
		return response, err
	}
	return c.errorPage(abort, false)
}

// maintenance answers a request while the instance is down. It returns nil for a request that may continue.
func (c *Context) maintenance() *Response {
	if downtime.Open(c.path) {
		return nil
	}
	mode, err := downtime.Read(c, c.App.Redis, c.App.CachePrefix)
	if err != nil {
		LogError("read maintenance mode", err)
		if !nophp.On() {
			return Unported("maintenance mode")
		}
		return c.App.standalone(&Abort{Status: http.StatusServiceUnavailable})
	}
	if mode == nil {
		return nil
	}
	if mode.Enters(c.R) {
		response := c.Redirect("/")
		response.Header.Add("Set-Cookie", mode.Pass(c.App.Now(), c.App.Session.Path, c.App.Session.Domain, c.scheme == "https").String())
		return response
	}
	if mode.Bypassed(c.R, c.App.Now()) {
		return nil
	}
	if target := mode.Target(c.R); target != "" {
		return c.Redirect(target)
	}
	abort := &Abort{Status: mode.Status, Message: "Service Unavailable", Header: mode.Header()}
	if mode.Template != "" {
		response := Respond(mode.Status, "text/html; charset=utf-8", []byte(mode.Template))
		maps.Copy(response.Header, abort.Header)
		return response
	}
	if c.uiStack("") != "svelte" && !c.expectsJSON() {
		return Unported("maintenance mode of the classic UI")
	}
	response, err := c.refused(abort)
	if err != nil {
		LogError("render error page", err)
		return c.App.standalone(abort)
	}
	if !c.inertia() && !c.expectsJSON() {
		response.Header.Set("Content-Type", "text/html; charset=UTF-8")
	}
	maps.Copy(response.Header, abort.Header)
	return response
}
