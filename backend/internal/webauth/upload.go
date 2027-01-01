package webauth

import (
	"net/http"
	"time"

	"app/internal/memorybudget"
	"app/internal/websession"
)

// MaxUpload is post_max_size of the production image.
const MaxUpload = 256 << 20

// uploadTime is the time for one slow upload. The server allows much less for other requests.
const uploadTime = 30 * time.Minute

// HandleUpload is Handle for a POST route that takes files in Context.Files. A body over limit bytes gets a 413.
func (a *App) HandleUpload(name string, limit int64, h Handler) {
	if a.uploads == nil {
		a.uploads = map[string]int64{}
	}
	if limit <= 0 || limit > MaxUpload {
		panic("webauth: " + name + " needs an upload limit up to MaxUpload")
	}
	a.Handle(name, h)
	a.uploads[name] = limit
}

// slowRoute stands in uploads for a route of HandleSlow.
const slowRoute = -1

// HandleSlow is Handle for a route whose answer waits for a server or a storage longer than the server allows.
func (a *App) HandleSlow(name string, h Handler) {
	if a.uploads == nil {
		a.uploads = map[string]int64{}
	}
	a.Handle(name, h)
	a.uploads[name] = slowRoute
}

// readInput reads files only for a user with a login in the session. PHP answers a file of anybody else.
func (c *Context) readInput(w http.ResponseWriter, memory *memorybudget.Reservation) (websession.Input, map[string]websession.File, error) {
	a, r := c.App, c.R
	read := func() (websession.Input, error) {
		if err := websession.Reserve(r, memory); err != nil {
			return nil, err
		}
		return websession.ReadInput(r)
	}
	route, _, _ := a.Table.Find(r.Method, r.URL.Path)
	if route == nil || a.uploads[route.key()] == 0 || r.Method != http.MethodPost && a.uploads[route.key()] != slowRoute {
		input, err := read()
		return input, nil, err
	}
	limit := a.uploads[route.key()]
	// A test recorder has no deadlines.
	control, until := http.NewResponseController(w), time.Now().Add(uploadTime)
	if limit == slowRoute {
		_ = control.SetWriteDeadline(until)
		input, err := read()
		return input, nil, err
	}
	session, err := a.Sessions.Load(c, c.Cookies.SessionID())
	if err != nil {
		return nil, nil, err
	}
	if _, ok := session.Int(loginKey); !ok {
		input, err := read()
		return input, nil, err
	}
	if r.ContentLength > limit {
		return nil, nil, websession.ErrTooLarge
	}
	_ = control.SetReadDeadline(until)
	_ = control.SetWriteDeadline(until)
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	return websession.ReadUpload(r, "")
}
