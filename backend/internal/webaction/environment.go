package webaction

import (
	"cmp"
	"errors"
	"os"
	"time"

	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/webauth"
)

// Environment gives the shared server code the connections of the request. Do not use it inside a transaction.
func Environment(c *webauth.Context) (*serverstate.Env, error) {
	service := c.Acting()
	cache, err := service.Cache()
	if err != nil {
		return nil, err
	}
	redis, ok := cache.(remote.RedisCache)
	if !ok {
		return nil, errors.New("webservers: no Redis cache")
	}
	return &serverstate.Env{DB: c.App.DB, Cache: redis, Remote: service.Remote, Queue: service.Queue, Write: service, Now: UTCNow(c), Cloud: service.Cloud,
		Version: c.App.Version, Root: cmp.Or(os.Getenv("COOLIFY_ROOT"), ".."), Storage: remote.ConfigFromEnv().StorageDir}, nil
}

// UTCNow is the clock with the time zone of the texts that Laravel writes.
func UTCNow(c *webauth.Context) func() time.Time {
	return func() time.Time { return c.App.Now().UTC() }
}
