package live

import (
	"app/internal/apiwrite"
	"app/internal/handoff"
)

// ForCall are the parts that shared code for background work needs, for the user of an API request.
func ForCall(c *apiwrite.Call) *Deps {
	queue, _ := c.Queue.(*handoff.Queue)
	return &Deps{DB: c.Effects.Writer, Redis: c.Effects.Redis, CachePrefix: c.Effects.Prefix, Queue: queue, Remote: c.Remote, HTTP: c.HTTP,
		Write: c.Acting(), Key: c.Crypt, Now: c.Now, Instance: Instance{Cloud: c.Cloud}}
}
