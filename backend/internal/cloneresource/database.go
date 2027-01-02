package cloneresource

import (
	"strings"

	"app/internal/apiwrite"
)

var databaseVolumes = []string{
	"postgres-data-", "mysql-data-", "redis-data-", "clickhouse-data-", "influxdb-data-", "influxdb-config-",
	"mariadb-data-", "mongodb-data-", "keydb-data-", "dragonfly-data-", "sqlite-data-",
}

// Database is the clone of DatabasesController::clone_by_uuid().
func Database(u *apiwrite.Unit, r Request) (*apiwrite.Record, error) {
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return nil, err
	}
	source := r.Source
	if r.Name == "" {
		r.Name = CloneName(source.Text("name"), uuid)
	}
	// A clone is not managed by coolify.json: config_key is unique per environment.
	c := &copier{Unit: u, Request: r, clone: u.Replicate(source, "config_key")}
	if err := c.save(c.clone, c.place(apiwrite.M("uuid", uuid, "name", r.Name, "status", "exited", "started_at", nil,
		"destination_id", r.Destination.ID(), "destination_type", r.Destination.Model.Class))); err != nil {
		return nil, err
	}
	if err := c.tags(); err != nil {
		return c.clone, err
	}
	if err := c.volumes(source, c.clone, func(name string) string {
		for _, prefix := range databaseVolumes {
			if strings.HasPrefix(name, prefix) {
				return prefix + uuid
			}
		}
		if strings.HasPrefix(name, source.UUID()) {
			return strings.ReplaceAll(name, source.UUID(), uuid)
		}
		return uuid + "-" + name
	}); err != nil {
		return c.clone, err
	}
	if r.From != nil {
		// PHP copies the data on the server of the source, also for a clone on another server: replicate() keeps the
		// loaded destination of the source, and PHP reads the target server from it.
		Transfer(u, source, r.From, r.From, c.copies, nil, nil)
	}
	if err := c.files(source, c.clone); err != nil {
		return c.clone, err
	}
	if err := c.backups(source, c.clone); err != nil {
		return c.clone, err
	}
	var except []string
	if r.Unmanaged {
		except = []string{"config_meta"}
	}
	if err := c.variables(source, c.clone, except...); err != nil {
		return c.clone, err
	}
	return c.clone, c.secretLinks()
}
