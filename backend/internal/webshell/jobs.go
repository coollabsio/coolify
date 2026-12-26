package webshell

import (
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/webauth"
)

// Jobs are the parts that shared code for background work needs.
func Jobs(c *webauth.Context) *live.Deps {
	service := c.Acting()
	queue, _ := service.Queue.(*handoff.Queue)
	return &live.Deps{DB: c.App.DB, Redis: c.App.Redis, CachePrefix: c.App.CachePrefix, Queue: queue, Remote: service.Remote, HTTP: service.HTTP,
		Write: service, Key: c.App.Crypt, Now: c.App.Now, Instance: live.Instance{Version: c.App.Version, Cloud: service.Cloud, Root: Directories.Root}}
}
