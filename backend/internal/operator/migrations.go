package operator

import (
	"strconv"
	"strings"

	"app/internal/schema"
)

func init() {
	add(Command{Name: "migrate:status", Input: "{--pending= : Only list pending migrations, and end with this exit code when there are any}",
		Help: "Show the status of each migration", Run: migrationStatus})
}

func migrationStatus(c *Console) error {
	batches, err := schema.Batches(c, c.DB)
	if err != nil {
		return err
	}
	if batches == nil {
		return c.Fail("Migration table not found.")
	}
	shown, pending := 0, false
	for _, name := range schema.Names() {
		status := "Pending"
		if batch, ran := batches[name]; ran {
			if c.Flag("pending") {
				continue
			}
			status = "[" + strconv.Itoa(batch) + "] Ran"
		} else {
			pending = true
		}
		shown++
		c.Line("  %s %s %s", name, strings.Repeat(".", max(1, 100-len(name)-len(status))), status)
	}
	if shown == 0 {
		c.Line("No pending migrations")
	}
	if code := c.Number("pending"); pending && code != 0 {
		return Exit(code)
	}
	return nil
}
