package websettings

import (
	"errors"
	"log"
	"net/http"

	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/live"
	"app/internal/nophp"
	"app/internal/webauth"
)

// workersPage shows the Go worker nodes. The page reads the workers prop again every few seconds.
func workersPage(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return dashboard(c)
	}
	queue, ok := c.Acting().Queue.(*handoff.Queue)
	if !ok {
		return nil, errors.New("the workers page needs the job queue")
	}
	workers, err := live.Status(c, queue)
	if err != nil {
		log.Printf("workers page: %v", err)
		return nil, &webauth.Abort{Status: http.StatusInternalServerError, Message: "Cannot read the Go queues."}
	}
	props := inertia.P("title", "Workers | Coolify", "workers", workers)
	if nophp.On() {
		props = props.With("withoutHorizon", true)
	}
	return c.Render("Settings/Workers", props)
}
