package webserverops

import (
	"errors"
	"net/http"

	"app/internal/remote"
	"app/internal/webauth"
	"app/internal/webservers"
)

// serverPath is the path of a route with the server in it.
func serverPath(c *webauth.Context, s *webservers.Server, route string, more ...string) string {
	return c.Path(route, append([]string{"server_uuid", s.UUID}, more...)...)
}

// pageServer finds the server of a page. PHP opens the server list when it is missing: the response is then set.
func pageServer(c *webauth.Context) (*webservers.Server, *webauth.Response, error) {
	s, err := webservers.Find(c, c.Params["server_uuid"])
	if abort := (*webauth.Abort)(nil); errors.As(err, &abort) && abort.Status == http.StatusNotFound {
		return nil, c.Redirect(c.Path("server.index")), nil
	}
	return s, nil, err
}

// serverAction wraps an action of a server page. fn runs for an admin of the team of the server. PHP turns each error into
// a toast.
func serverAction(fn func(*webauth.Context, *webservers.Server) (*webauth.Response, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		s, err := webservers.Find(c, c.Params["server_uuid"])
		if err != nil {
			return nil, err
		}
		if err := s.Authorize(c); err != nil {
			return errorToast(c, err, nil)
		}
		response, err := fn(c, s)
		if err != nil {
			return errorToast(c, err, nil)
		}
		return response, nil
	}
}

// authorized answers 403 before an action, where PHP checks the policy outside its try block.
func authorized(next webauth.Handler) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		s, err := webservers.Find(c, c.Params["server_uuid"])
		if err == nil {
			err = s.Authorize(c)
		}
		if err != nil {
			return nil, err
		}
		return next(c)
	}
}

// run sends commands to the server like instant_remote_process().
func run(c *webauth.Context, s *webservers.Server, options remote.Opts, commands ...string) (string, error) {
	output, err := c.App.Write.Remote.Run(c, s.Server.Server, commands, options)
	return output.Text, err
}
