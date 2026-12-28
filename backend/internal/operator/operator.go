package operator

import (
	"slices"
	"strings"
	"time"

	"app/internal/handoff"
	"app/internal/remote"
	"app/models"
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

func (c *Console) serverIDs() ([]int64, error) {
	return models.Pluck[models.Server, int64](c, "id", "id", "true")
}

// push queues a job for a server.
func (c *Console) pushFor(class string, server int64) error {
	return c.ServerEnv().Push(c, class, handoff.Args{"server": handoff.Model("Server", server)})
}

// on is (bool) env().
func on(value string) bool {
	return value != "" && value != "0" && !strings.EqualFold(value, "false") && !strings.EqualFold(value, "(false)")
}
