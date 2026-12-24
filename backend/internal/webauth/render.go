package webauth

import (
	"net/http"
	"net/url"
	"slices"
	"strings"

	"app/internal/inertia"
	"app/internal/phpserialize"
	"app/internal/websession"
)

// Render is Inertia::render(). Every page has a "title" prop.
func (c *Context) Render(component string, props inertia.Props) (*Response, error) {
	shared := append(inertia.P("errors", inertia.Always(c.validationErrors())), c.App.Shared(c)...)
	return c.render(component, shared, props, true)
}

// errorPage renders the Svelte page Error. An error before HandleInertiaRequests has no shared props.
func (c *Context) errorPage(e *Abort, shared bool) (*Response, error) {
	props := inertia.P("title", "Coolify", "status", e.Status, "message", nil, "contactUrl", c.App.Table.ContactURL)
	if (e.Status == http.StatusBadRequest || e.Status == http.StatusInternalServerError) && e.Message != "" {
		props = props.With("message", e.Message)
	}
	var all inertia.Props
	if shared {
		all = append(inertia.P("errors", inertia.Always(c.validationErrors())), c.App.Shared(c)...)
	}
	response, err := c.render("Error", all, props, shared)
	if err == nil {
		response.Status = e.Status
	}
	return response, err
}

func (c *Context) render(component string, shared, props inertia.Props, inside bool) (*Response, error) {
	page := inertia.Page{Component: component, Shared: shared, Props: props, URL: c.pageURL(), Version: c.App.AssetVersion}
	if !inside {
		page.Version = ""
	}
	if inside {
		page.ClearHistory = c.Session.Pull("inertia.clear_history").Truthy()
		page.PreserveFragment = c.Session.Pull("inertia.preserve_fragment").Truthy()
	}
	object, err := page.Resolve(c.R)
	if err != nil {
		return nil, err
	}
	if inside {
		// Laravel runs the props before it takes the flash data.
		if flash := c.Session.Pull("inertia.flash_data"); flash.Truthy() {
			c.pulledFlash = flash
			object = object.With("flash", flash)
		}
	}
	if c.inertia() {
		response, err := c.JSON(http.StatusOK, object)
		if err == nil {
			response.Header.Set("X-Inertia", "true")
		}
		return response, err
	}
	html, err := c.App.Root(c, object)
	if err != nil {
		return nil, err
	}
	return respond(http.StatusOK, "text/html; charset=utf-8", html), nil
}

// RenderAs makes the next Render answer a failed form with the page at path. The browser keeps the query of the page that
// sent the form. PHP does this with Inertia::resolveUrlUsing().
func (c *Context) RenderAs(path string) {
	c.shownAs = path
	if sender, err := url.Parse(c.R.Header.Get("Referer")); err == nil && strings.EqualFold(sender.Hostname(), hostname(c.host)) && sender.RawQuery != "" {
		c.shownAs += "?" + sender.RawQuery
	}
}

func (c *Context) pageURL() string {
	if c.shownAs != "" {
		return c.shownAs
	}
	full := strings.TrimPrefix(c.FullURL(), c.root())
	if !strings.HasPrefix(full, "/") {
		full = "/" + full
	}
	if strings.HasSuffix(c.R.URL.EscapedPath(), "/") {
		path, query, found := strings.Cut(full, "?")
		full = strings.TrimSuffix(path, "/") + "/"
		if found {
			full += "?" + query
		}
	}
	return full
}

func (c *Context) validationErrors() any {
	bags := c.Session.Errors()
	fields := func(errors []websession.FieldError) inertia.Props {
		out := inertia.Props{}
		for _, e := range errors {
			out = append(out, inertia.Prop{Name: e.Field, Value: e.Message})
		}
		return out
	}
	if bag, ok := bags["default"]; ok {
		if name := c.R.Header.Get("X-Inertia-Error-Bag"); name != "" {
			return inertia.P(name, fields(bag))
		}
		return fields(bag)
	}
	out := inertia.Props{}
	names := make([]string, 0, len(bags))
	for name := range bags {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		out = append(out, inertia.Prop{Name: name, Value: fields(bags[name])})
	}
	return out
}

// Flash is Inertia::flash(): data for the next page, for example a toast.
func (c *Context) Flash(name string, value any) {
	data := c.Session.Get("inertia.flash_data")
	if data.Kind() != phpserialize.Array {
		data = phpserialize.List()
	}
	data.Set(name, phpserialize.From(value))
	c.Session.Flash("inertia.flash_data", data)
}

// Location is Inertia::location(): a full page load.
func (c *Context) Location(location string) *Response {
	if !c.inertia() {
		return c.Redirect(location)
	}
	r := respond(http.StatusConflict, "text/html; charset=utf-8", nil)
	r.Header.Set("X-Inertia-Location", location)
	return r
}

func (c *Context) reflash() {
	if data := c.Session.Get("inertia.flash_data"); data.Truthy() {
		c.Session.Flash("inertia.flash_data", data)
	}
}

// afterInertia is the part of HandleInertiaRequests after the controller.
func (c *Context) afterInertia(r *Response) *Response {
	r.Header.Set("Vary", "X-Inertia")
	location := r.Header.Get("Location")
	redirect := r.Status >= 300 && r.Status < 400 && location != ""
	if redirect || r.Status == http.StatusConflict && r.Header.Get("X-Inertia-Location") != "" {
		c.reflash()
	}
	if !c.inertia() {
		return r
	}
	get := c.R.Method == http.MethodGet
	if get && c.R.Header.Get("X-Inertia-Version") != c.App.AssetVersion {
		c.Session.Reflash()
		if c.pulledFlash != nil {
			c.Session.Flash("inertia.flash_data", c.pulledFlash)
		}
		r = c.Location(c.FullURL())
		r.Header.Set("X-Inertia-Version", c.App.AssetVersion)
	}
	if r.Status == http.StatusOK && len(r.Body) == 0 {
		r = c.Back()
		c.reflash()
	}
	if r.Status == http.StatusFound && slices.Contains([]string{http.MethodPut, http.MethodPatch, http.MethodDelete}, c.R.Method) {
		r.Status = http.StatusSeeOther
	}
	if redirect && strings.Contains(location, "#") && !c.prefetch() {
		r = respond(http.StatusConflict, "text/html; charset=utf-8", nil)
		r.Header.Set("X-Inertia-Redirect", location)
	}
	if get && r.Status >= 200 && r.Status < 300 && r.Header.Get("X-Inertia") == "" && r.Header.Get("Content-Type") != "application/json" {
		r = c.Location(c.FullURL())
	}
	if target := r.Header.Get("X-Inertia-Location"); target != "" {
		r.Header.Set("X-Inertia-Location", c.keepSvelte(target))
	}
	return r
}
