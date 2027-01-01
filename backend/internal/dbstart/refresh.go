package dbstart

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/remote"
)

const (
	healthAttempts = 8
	healthInterval = 2 * time.Second
)

type container struct {
	Name  string
	State struct {
		Status string
		Health *struct{ Status *string }
	}
}

func (c container) health() string {
	if c.State.Health == nil || c.State.Health.Status == nil {
		return "unknown"
	}
	return *c.State.Health.Status
}

// Refresh is ResourceStatusRefresher::refreshDatabase(): it stores the status of the new container, and waits a short
// time while the first health check runs.
func (d Deps) Refresh(ctx context.Context, db *Database) error {
	if !d.Functional(db.server.Server) || db.server.IsSwarm() {
		return nil
	}
	command := "docker container inspect " + remote.Quote(db.UUID()) + " --format '{{json .}}'"
	for attempt := 1; ; attempt++ {
		out, err := d.Remote.Run(ctx, db.server.Server.Server, []string{command}, remote.Opts{IgnoreErrors: true})
		if err != nil {
			return err
		}
		found, starting := false, false
		for line := range strings.SplitSeq(out.Text, "\n") {
			var c container
			if strings.TrimSpace(line) == "" || json.Unmarshal([]byte(line), &c) != nil {
				continue
			}
			starting = starting || c.health() == "starting"
			if c.Name == "/"+db.UUID() && !found {
				found = true
				if err := d.storeStatus(ctx, db, c); err != nil {
					return err
				}
			}
		}
		if !starting || attempt >= healthAttempts {
			return nil
		}
		if err := d.Remote.Sleep(ctx, healthInterval); err != nil {
			return err
		}
	}
}

func (d Deps) storeStatus(ctx context.Context, db *Database, c container) error {
	status := c.State.Status
	if status != "exited" {
		status += ":" + c.health()
	}
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		column, value := "status", status
		if db.Text("status") == status {
			column, value = "last_online_at", u.Now().Format(time.DateTime)
		}
		if err := db.Set(column, value); err != nil {
			return err
		}
		return u.Save(db.Record)
	})
}
