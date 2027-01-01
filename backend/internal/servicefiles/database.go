package servicefiles

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"strings"

	"app/internal/apiwrite"
)

// Columns that each database type adds to the hash of its configuration.
var hashColumns = map[string][]string{
	"standalone_postgresql": {"image", "ports_mappings", "postgres_initdb_args", "postgres_host_auth_method"},
	"standalone_redis":      {"image", "ports_mappings", "redis_conf"},
	"standalone_mongodb":    {"image", "ports_mappings", "mongo_conf"},
	"standalone_mysql":      {"image", "ports_mappings", "mysql_conf"},
	"standalone_mariadb":    {"image", "ports_mappings", "mariadb_conf"},
	"standalone_keydb":      {"image", "ports_mappings", "keydb_conf"},
	"standalone_dragonfly":  {"image", "ports_mappings"},
	"standalone_clickhouse": {"image", "ports_mappings"},
	"standalone_influxdb":   {"image", "ports_mappings"},
	"standalone_sqlite":     {"image", "sqlite_databases"},
}

// DatabaseChanged is isConfigurationChanged($save) of a standalone database.
func DatabaseChanged(u *apiwrite.Unit, database *apiwrite.Record, save bool) (bool, error) {
	columns := hashColumns[database.Model.Type]
	if columns == nil {
		return false, errors.New("no configuration hash for " + database.Model.Type)
	}
	var b strings.Builder
	for _, column := range columns {
		b.WriteString(database.Text(column))
	}
	enabled := "1"
	if value := database.Raw("health_check_enabled"); value != nil && !apiwrite.Bool(value) {
		enabled = "0"
	}
	check := []string{enabled}
	for _, field := range [][2]string{{"interval", "15"}, {"timeout", "5"}, {"retries", "5"}, {"start_period", "5"}} {
		value := field[1]
		if database.Raw("health_check_"+field[0]) != nil {
			value = database.Text("health_check_" + field[0])
		}
		check = append(check, value)
	}
	b.WriteString(strings.Join(check, "|"))
	variables, err := VariablesJSON(u, database)
	if err != nil {
		return false, err
	}
	b.WriteString(variables)
	if database.Model.Type != "standalone_influxdb" {
		return UpdateHash(u, database, b.String(), save)
	}
	// InfluxDB still has the plain hash.
	sum := md5.Sum([]byte(b.String()))
	hash := hex.EncodeToString(sum[:])
	if database.Raw("config_hash") == any(hash) {
		return false, nil
	}
	if save {
		database.SetRaw("config_hash", hash)
		return true, u.Save(database)
	}
	return true, nil
}
