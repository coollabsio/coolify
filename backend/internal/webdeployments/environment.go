package webdeployments

import (
	"cmp"
	"errors"
	"os"

	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/webauth"
)

// environment gives the shared server code the connections of the request. That code opens its own transactions, so commit
// first.
func environment(c *webauth.Context) (*serverstate.Env, error) {
	service := c.Acting()
	cache, err := service.Cache()
	if err != nil {
		return nil, err
	}
	redis, ok := cache.(remote.RedisCache)
	if !ok {
		return nil, errors.New("webdeployments: no Redis cache")
	}
	return &serverstate.Env{DB: c.App.DB, Cache: redis, Remote: service.Remote, Queue: service.Queue, Write: service, Now: c.App.Now, Cloud: service.Cloud,
		Version: c.App.Version, Root: rootDirectory(), Storage: remote.ConfigFromEnv().StorageDir}, nil
}

// rootDirectory is the directory of the PHP application.
func rootDirectory() string { return cmp.Or(os.Getenv("COOLIFY_ROOT"), "..") }
