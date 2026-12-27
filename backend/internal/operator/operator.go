package operator

import (
	"slices"
	"strings"
	"time"

	"app/internal/handoff"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/webauth"
	"github.com/redis/go-redis/v9"
)

var commands []Command

func add(command Command) {
	commands = append(commands, command)
	for _, alias := range command.Aliases {
		other := command
		other.Name, other.Help = alias, "The same as "+command.Name
		commands = append(commands, other)
	}
}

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

func (c *Console) ids(query string, args ...any) ([]int64, error) {
	rows, err := c.DB.QueryContext(c, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (c *Console) env() *serverstate.Env {
	return &serverstate.Env{DB: c.DB, Cache: c.cache(), Remote: c.Remote, Queue: c.Queue, Write: c.Write, Now: c.Now, Cloud: c.Instance.Cloud,
		Version: c.Instance.Version, Root: c.Instance.Root, Storage: remote.ConfigFromEnv().StorageDir}
}

// push queues a job for a server.
func (c *Console) pushFor(class string, server int64) error {
	return c.env().Push(c, class, handoff.Args{"server": handoff.Model("Server", server)})
}

// setting is env(): a missing or null variable is "".
func setting(name string) string { return webauth.Setting(name, "") }

// on is (bool) env().
func on(value string) bool {
	return value != "" && value != "0" && !strings.EqualFold(value, "false") && !strings.EqualFold(value, "(false)")
}
