package webauth

import (
	"bytes"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/access"
)

// actAsToken runs the middleware UseSessionTeamApiToken, api.token.team and api.sensitive: the user acts with a token in
// memory for the team of the open canvas, which the page sends in a header. The session can have another team by now.
func (c *Context) actAsToken() (*Response, error) {
	header := c.R.Header.Get("X-Canvas-Team")
	if header == "" || strings.Trim(header, "0123456789") != "" {
		return c.JSON(http.StatusBadRequest, map[string]string{"message": "Missing canvas team."})
	}
	id, err := strconv.ParseInt(header, 10, 64)
	team := c.User.Membership(id)
	if err != nil || team == nil {
		return c.JSON(http.StatusUnauthorized, map[string]string{"message": "Invalid token."})
	}
	if team.TwoFactorRequired && !c.User.TwoFactor && !c.User.ForcePasswordReset {
		return c.JSON(http.StatusForbidden, map[string]string{"message": twoFactorMessage})
	}
	token, err := access.ForSession(c, c.App.DB, c.User.ID, team.ID, team.Role, team.access)
	if err != nil {
		return nil, err
	}
	c.Token, c.tokenTeam = &token, team
	return nil, nil
}

// TokenTeam is the team of Token.
func (c *Context) TokenTeam() *Team { return c.tokenTeam }

// lacksAbility is the api.ability middleware for the token of actAsToken. It is nil when the token has the ability.
func (c *Context) lacksAbility() *Response {
	for _, middleware := range c.Route.Middleware {
		if ability, ok := strings.CutPrefix(middleware, "ApiAbility:"); ok && !c.Token.HasAbility(ability) {
			w := newBuffer(nil)
			c.App.Write.Effects.DenyAbility(w, c.R, c.App.DB, false, *c.Token, ability)
			return w.response()
		}
	}
	return nil
}

// API runs a handler of the REST API for the token of the canvas. The handler gets the same request as at /api/v1. A
// policy denial there has the JSON of the API.
func (c *Context) API(handler func(http.ResponseWriter, *http.Request, access.Principal)) *Response {
	r := c.R.Clone(c)
	path := func(uri string) string { return "/api/v1" + strings.TrimPrefix(uri, "/canvas/api") }
	r.URL.Path = path(r.URL.Path)
	if r.URL.RawPath != "" {
		r.URL.RawPath = path(r.URL.RawPath)
	}
	r.Pattern = r.Method + " " + path("/"+c.Route.URI)
	for name, value := range c.Params {
		r.SetPathValue(name, value)
	}
	w := newBuffer(c.writer)
	handler(w, r, *c.Token)
	return w.response()
}

// buffer keeps the reply of an API handler, because the session is saved before the first byte of it is sent.
type buffer struct {
	connection http.ResponseWriter
	header     http.Header
	status     int
	body       bytes.Buffer
}

func newBuffer(connection http.ResponseWriter) *buffer {
	return &buffer{connection: connection, header: http.Header{}, status: http.StatusOK}
}

func (b *buffer) Header() http.Header         { return b.header }
func (b *buffer) WriteHeader(status int)      { b.status = status }
func (b *buffer) Write(p []byte) (int, error) { return b.body.Write(p) }
func (b *buffer) SetWriteDeadline(t time.Time) error {
	return http.NewResponseController(b.connection).SetWriteDeadline(t)
}

func (b *buffer) response() *Response {
	return &Response{Status: b.status, Header: b.header, Body: bytes.TrimSuffix(b.body.Bytes(), []byte("\n"))}
}

func (r *Route) actsAsToken() bool { return slices.Contains(r.Middleware, "UseSessionTeamApiToken") }
