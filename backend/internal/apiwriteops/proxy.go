package apiwriteops

import (
	"app/internal/apiwrite"
	"app/internal/handoff"
)

func RestartProxy(c *apiwrite.Call) (*apiwrite.Response, error) {
	server, err := c.Find("server", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if err := c.Authorize("manageProxy", server); err != nil {
		return nil, err
	}
	if _, ok, err := functional(c, server); err != nil {
		return nil, err
	} else if !ok {
		return nil, apiwrite.FailMessage(400, "Server is not functional.")
	}
	c.Dispatch(handoff.Job{Class: `App\Jobs\RestartProxyJob`, Args: handoff.Args{"server": handoff.Model("Server", server.ID())}})
	if err := c.Audit("api.server.proxy.restarted", auditContext(c, server)); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Proxy restart queued.")
}
