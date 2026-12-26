package services

import (
	"errors"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/jobs/deploysvc"
	"app/internal/live"
)

// RunStart is StartService::run() in the request.
func RunStart(c *apiwrite.Call, service *apiwrite.Record, pull, stopFirst bool) (int64, error) {
	queue, ok := c.Queue.(*handoff.Queue)
	if !ok {
		return 0, errors.New("no queue")
	}
	// The start uses its own transactions, so it must not wait for the rows of this one.
	if err := c.Commit(); err != nil {
		return 0, err
	}
	return deploysvc.Start(c.Ctx, &live.Deps{
		DB: c.Effects.Writer, Redis: c.Effects.Redis, CachePrefix: c.Effects.Prefix, Queue: queue, Remote: c.Remote,
		HTTP: c.HTTP, Write: c.Acting(), Key: c.Crypt, Now: c.Now, Instance: live.Instance{Cloud: c.Cloud},
	}, service.ID(), pull, stopFirst)
}

// Run is StartService::run() with its options. It commits the open transaction and returns the ID of the activity.
func Run(c *apiwrite.Call, service *apiwrite.Record, pull, stopFirst bool) (int64, error) {
	return RunStart(c, service, pull, stopFirst)
}

// StartNow is StartService::run() with pullLatestImages, for POST /deploy. It
// commits the open transaction and returns the ID of the activity.
func StartNow(c *apiwrite.Call, service *apiwrite.Record) (int64, error) {
	return RunStart(c, service, true, false)
}
