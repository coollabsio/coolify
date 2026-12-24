package cloneresource

import (
	"strings"

	"app/internal/apiwrite"
)

var databaseVolumes = []string{
	"postgres-data-", "mysql-data-", "redis-data-", "clickhouse-data-", "influxdb-data-", "influxdb-config-",
	"mariadb-data-", "mongodb-data-", "keydb-data-", "dragonfly-data-", "sqlite-data-",
}

// Options are the fields of a clone request.
type Options struct {
	Name        string // Empty means a name after the source.
	CopyData    bool
	Destination *Destination
}

// Database is the clone of DatabasesController::clone_by_uuid().
func Database(u *apiwrite.Unit, team int64, source *apiwrite.Record, from *apiwrite.Record, o Options) (*apiwrite.Record, error) {
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return nil, err
	}
	if o.Name == "" {
		o.Name = CloneName(source.Text("name"), uuid)
	}
	c := &copier{Unit: u, team: team, source: source, clone: u.Replicate(source), copyData: o.CopyData}
	if err := c.save(c.clone, apiwrite.M("uuid", uuid, "name", o.Name, "status", "exited", "started_at", nil,
		"destination_id", o.Destination.ID(), "destination_type", o.Destination.Model.Class)); err != nil {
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
	if from != nil {
		// PHP copies the data on the server of the source, also for a clone on another server: replicate() keeps the
		// loaded destination of the source, and PHP reads the target server from it.
		Transfer(u, source, from, from, c.copies, nil)
	}
	if err := c.files(source, c.clone); err != nil {
		return c.clone, err
	}
	if err := c.backups(source, c.clone); err != nil {
		return c.clone, err
	}
	return c.clone, c.variables(source, c.clone)
}
