package operator

import (
	"slices"
	"strings"
	"time"

	"app/internal/remote"
	"github.com/redis/go-redis/v9"
)

var commands []Command

func add(command Command) { commands = append(commands, command) }

// Commands are all commands of this package by name.
func Commands() []Command {
	return slices.SortedFunc(slices.Values(commands), func(a, b Command) int { return strings.Compare(a.Name, b.Name) })
}

// stamp is now() as the database stores it.
func (c *Console) stamp() string { return c.Now().UTC().Format(time.DateTime) }

func quote(text string) string { return remote.Quote(text) }

// cmpErr returns the first error.
func cmpErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// runOn runs a command on a server and waits for it.
func (c *Console) runOn(server int64, commands ...string) error {
	target, err := remote.LoadServer(c, c.DB, server)
	if err != nil {
		return err
	}
	_, err = c.Remote.Run(c, target, commands, remote.Opts{})
	return err
}

func (c *Console) cache() remote.RedisCache {
	locks, _ := c.Queue.Redis.(*redis.Client)
	return remote.RedisCache{Values: c.Redis, Locks: locks, Prefix: c.CachePrefix}
}
