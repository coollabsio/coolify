package services

import (
	"context"
	"errors"

	"app/internal/apiwrite"
	"app/internal/databaseops"
	"app/internal/handoff"
	"app/internal/jobs/deploysvc"
	"app/internal/live"
	"app/models"
)

// InProgress is the text of ErrInProgress.
const InProgress = "There is a deployment in progress."

// ErrInProgress refuses a start while another start of the service runs. The API answers it as it is.
var ErrInProgress = apiwrite.FailMessage(400, InProgress)

// Options of a start.
type Options struct {
	Pull      bool // Pull the images first.
	StopFirst bool // A restart.
	Force     bool // Start also while another start runs, which can hang.
}

// Start is StartService::run() in the request, for the API, the pages and MCP. It commits the open transaction and returns the ID of
// the activity. Without Force, only one start of a service runs at a time.
func Start(c *apiwrite.Call, service *models.Service, o Options) (int64, error) {
	queue, ok := c.Queue.(*handoff.Queue)
	if !ok {
		return 0, errors.New("no queue")
	}
	if !o.Force {
		// The activity exists only at the end of the start, so the reservation refuses a second request until then.
		token, err := databaseops.Reserve(c.Unit, service.UUID)
		if err != nil {
			return 0, err
		}
		if token == "" {
			return 0, ErrInProgress
		}
		cache, err := c.Cache()
		if err != nil {
			return 0, err
		}
		defer databaseops.Release(context.WithoutCancel(c.Ctx), cache, service.UUID, token)
	}
	// The start uses its own transactions, so it must not wait for the rows of this one. It writes files over SSH, and it must
	// finish when the client disconnects.
	if err := c.Detach(); err != nil {
		return 0, err
	}
	return deploysvc.Start(c.Ctx, &live.Deps{
		DB: c.Effects.Writer, Redis: c.Effects.Redis, CachePrefix: c.Effects.Prefix, Queue: queue, Remote: c.Remote,
		HTTP: c.HTTP, Write: c.Acting(), Key: c.Crypt, Now: c.Now, Instance: live.Instance{Cloud: c.Cloud},
	}, service.ID, o.Pull, o.StopFirst)
}
