package apiwrite

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/phpvalue"
	"app/internal/sqltext"
)

// databaseVolumes are the volumes that the created event of each standalone
// database makes: a name prefix and a mount path.
var databaseVolumes = map[string][][2]string{
	"standalone_postgresql": {{"postgres-data-", ""}}, // The mount path depends on the image.
	"standalone_redis":      {{"redis-data-", "/data"}},
	"standalone_mongodb":    {{"mongodb-configdb-", "/data/configdb"}, {"mongodb-db-", "/data/db"}},
	"standalone_mysql":      {{"mysql-data-", "/var/lib/mysql"}},
	"standalone_mariadb":    {{"mariadb-data-", "/var/lib/mysql"}},
	"standalone_keydb":      {{"keydb-data-", "/data"}},
	"standalone_dragonfly":  {{"dragonfly-data-", "/data"}},
	"standalone_clickhouse": {{"clickhouse-data-", "/var/lib/clickhouse"}},
	"standalone_influxdb":   {{"influxdb-data-", "/var/lib/influxdb2"}, {"influxdb-config-", "/etc/influxdb2"}},
	"standalone_sqlite":     {{"sqlite-data-", "/var/lib/sqlite"}},
}

func init() {
	for _, kind := range Databases {
		status := func(_ *Unit, _ *Record, value any) (any, error) { return databaseStatus(String(value)), nil }
		RegisterMutator(kind, "status", status)
		RegisterAccessor(kind, "status", status)
		// PHP reads getRawOriginal('image') here, so an audit event never shows a new image.
		RegisterAccessor(kind, "image", func(_ *Unit, rec *Record, _ any) (any, error) { return sanitize(rec.original.Get("image")), nil })
		if kind != "standalone_sqlite" {
			RegisterMutator(kind, "ports_mappings", func(_ *Unit, _ *Record, value any) (any, error) {
				if value == "" {
					return nil, nil
				}
				return value, nil
			})
		}
		RegisterHook(kind, "saving", databaseSaving)
		RegisterHook(kind, "created", databaseCreated)
		RegisterHook(kind, "deleting", (*Unit).DeleteScansAndSecretLinks)
		RegisterHook(kind, "deleted", (*Unit).DeleteStarsAndLinks)
		RegisterHook(kind, "forceDeleting", databaseForceDeleting)
	}
}

// databaseStatus gives the "state:health" form of a container status.
func databaseStatus(value string) string {
	if state, rest, found := strings.Cut(value, "("); found {
		health, _, _ := strings.Cut(rest, ")")
		return phpvalue.StrTrim(state) + ":" + phpvalue.StrTrim(health)
	}
	if state, health, found := strings.Cut(value, ":"); found {
		return phpvalue.StrTrim(state) + ":" + phpvalue.StrTrim(health)
	}
	return value + ":unhealthy"
}

var (
	controlCharacters = regexp.MustCompile(`[\x00-\x1F\x7F]`)
	entities          = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
)

// sanitize is sanitize_string().
func sanitize(value any) any {
	if value == nil {
		return nil
	}
	return phpvalue.Trim(controlCharacters.ReplaceAllString(entities.Replace(StripTags(String(value))), ""))
}

func databaseSaving(u *Unit, rec *Record) error {
	dirty := rec.Dirty()
	if slices.Contains(dirty, "status") {
		if err := rec.Set("last_online_at", u.Now().Format(timeFormat)); err != nil {
			return err
		}
	}
	switch rec.Model.Type {
	case "standalone_keydb", "standalone_dragonfly":
		if rec.Exists && slices.Contains(dirty, strings.TrimPrefix(rec.Model.Type, "standalone_")+"_password") {
			return rec.Set("legacy_password_quoting", false)
		}
	}
	return nil
}

var postgresMajor = regexp.MustCompile(`(?i):(?:pg)?(\d+)`)

// DatabaseMount is the mount used when Coolify creates a default volume.
func DatabaseMount(kind, key, image string) string {
	for _, volume := range databaseVolumes[kind] {
		if volume[0] != key+"-" {
			continue
		}
		if volume[1] != "" {
			return volume[1]
		}
		// PostgreSQL 18 moved its volume one level up.
		if match := postgresMajor.FindStringSubmatch(image); match != nil {
			if major, err := strconv.Atoi(match[1]); err != nil || major >= 18 {
				return "/var/lib/postgresql"
			}
		}
		return "/var/lib/postgresql/data"
	}
	return ""
}

func databaseCreated(u *Unit, rec *Record) error {
	for _, volume := range databaseVolumes[rec.Model.Type] {
		path := DatabaseMount(rec.Model.Type, strings.TrimSuffix(volume[0], "-"), String(rec.Raw("image")))
		if _, err := u.Create("local_persistent_volume", M("name", volume[0]+rec.UUID(), "mount_path", path, "host_path", nil,
			"resource_id", rec.ID(), "resource_type", rec.Model.Class)); err != nil {
			return err
		}
	}
	return nil
}

func databaseForceDeleting(u *Unit, rec *Record) error {
	for _, from := range []sqltext.SQL{
		"local_persistent_volumes WHERE resource_type=$1 AND resource_id=$2",
		"scheduled_database_backups WHERE database_type=$1 AND database_id=$2",
		"environment_variables WHERE resourceable_type=$1 AND resourceable_id=$2",
		"taggables WHERE taggable_type=$1 AND taggable_id=$2",
	} {
		// These are deletes by query, so the events of the rows do not run.
		if _, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM "+from, rec.Model.Class, rec.ID()); err != nil {
			return err
		}
	}
	return nil
}
