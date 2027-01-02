// Package databases creates and checks the standalone databases. One table describes the ten engines.
package databases

import (
	"encoding/base64"
	"slices"
	"strings"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/sqltext"
)

type rules string

const (
	identifier rules = "databaseIdentifierRules(required: false)"
	password   rules = "databasePasswordRules(required: false)"
	text       rules = "string"
	config     rules = "config" // Base64 in the request, plain text in the column.
	fileNames  rules = "sqlite_databases"
)

type field struct {
	name  string
	rules rules
}

type Engine struct {
	Name    sqltext.SQL // In the route, the name of a new database and the audit event.
	image   string      // Set by the create function. The other engines use the default of the column.
	secrets []string
	fields  []field
	// Bare is a create reply with only the uuid.
	Bare bool
	// Backups is $database->isBackupSolutionAvailable(). DatabaseName is the
	// column with the database that a schedule backs up by default.
	Backups      bool
	DatabaseName string
}

var Engines = []Engine{
	{Name: "postgresql", image: "postgres:19-alpine", secrets: []string{"postgres_password"}, Backups: true, DatabaseName: "postgres_db", fields: []field{
		{"postgres_user", identifier}, {"postgres_password", password}, {"postgres_db", identifier},
		{"postgres_initdb_args", text}, {"postgres_host_auth_method", text}, {"postgres_conf", config}}},
	{Name: "mysql", secrets: []string{"mysql_root_password", "mysql_password"}, Backups: true, DatabaseName: "mysql_database", fields: []field{
		{"mysql_root_password", password}, {"mysql_password", password}, {"mysql_user", identifier}, {"mysql_database", identifier}, {"mysql_conf", config}}},
	{Name: "mariadb", secrets: []string{"mariadb_root_password", "mariadb_password"}, Backups: true, DatabaseName: "mariadb_database", fields: []field{
		{"mariadb_conf", config}, {"mariadb_root_password", password}, {"mariadb_user", identifier}, {"mariadb_password", password}, {"mariadb_database", identifier}}},
	{Name: "mongodb", Backups: true, secrets: []string{"mongo_initdb_root_password"}, fields: []field{
		{"mongo_conf", config}, {"mongo_initdb_root_username", identifier}, {"mongo_initdb_root_password", password}, {"mongo_initdb_database", identifier}}},
	{Name: "redis", fields: []field{{"redis_password", password}, {"redis_conf", config}}},
	{Name: "keydb", secrets: []string{"keydb_password"}, fields: []field{{"keydb_password", password}, {"keydb_conf", config}}},
	{Name: "dragonfly", secrets: []string{"dragonfly_password"}, Bare: true, fields: []field{{"dragonfly_password", password}}},
	{Name: "clickhouse", secrets: []string{"clickhouse_admin_password"}, Backups: true, DatabaseName: "clickhouse_db", fields: []field{
		{"clickhouse_admin_user", identifier}, {"clickhouse_admin_password", password}}},
	{Name: "influxdb", secrets: []string{"influxdb_admin_password", "influxdb_admin_token"}, Backups: true, DatabaseName: "influxdb_bucket", fields: []field{
		{"influxdb_admin_user", identifier}, {"influxdb_admin_password", password}, {"influxdb_admin_token", password},
		{"influxdb_org", identifier}, {"influxdb_bucket", identifier}}},
	{Name: "sqlite", Backups: true, image: "peakimages/sqlite:3.55.0-v0.4.0", Bare: true, fields: []field{{"sqlite_databases", fileNames}}},
}

// EngineNames are the names in the create routes.
func EngineNames() []string {
	names := make([]string, len(Engines))
	for i, e := range Engines {
		names[i] = string(e.Name)
	}
	return names
}

func EngineOf(rec *apiwrite.Record) Engine {
	return EngineNamed(strings.TrimPrefix(rec.Model.Type, "standalone_"))
}

func EngineNamed(name string) Engine {
	return Engines[slices.IndexFunc(Engines, func(e Engine) bool { return string(e.Name) == name })]
}

// kind is the snake case name of the model.
func (e Engine) kind() sqltext.SQL { return "standalone_" + e.Name }

// TypeOf is $database->type().
func TypeOf(rec *apiwrite.Record) string { return string("standalone-" + EngineOf(rec).Name) }

func (e Engine) Rules() []apiwrite.FieldRules {
	var out []apiwrite.FieldRules
	for _, f := range e.fields {
		switch f.rules {
		case text, config:
			out = append(out, apiwrite.F(f.name, "string"))
		case fileNames:
			out = append(out, apiwrite.F(f.name, "string", "max:255", "regex:/^[A-Za-z0-9][A-Za-z0-9._-]*(,[A-Za-z0-9][A-Za-z0-9._-]*)*$/"))
		default:
			out = append(out, apiwrite.F(f.name, apiwrite.RulesOf(string(f.rules))...))
		}
	}
	return out
}

func (e Engine) FieldNames() []string {
	names := make([]string, len(e.fields))
	for i, f := range e.fields {
		names[i] = f.name
	}
	return names
}

var LimitColumns = []string{"limits_memory", "limits_memory_swap", "limits_memory_swappiness", "limits_memory_reservation", "limits_cpus", "limits_cpuset", "limits_cpu_shares"}

// Columns are the fields of a request that all engines share, in the order of PHP.
func (e Engine) Columns() []string {
	out := []string{"name", "description", "image"}
	if e.Public() {
		out = append(out, "public_port", "public_port_timeout", "is_public")
	}
	return append(out, LimitColumns...)
}

// Public reports whether the engine can have a public port.
func (e Engine) Public() bool { return e.Name != "sqlite" }

// DecodeConfig replaces the base64 text of the configuration file.
func (e Engine) DecodeConfig(in apiwrite.Input) error {
	for _, f := range e.fields {
		if f.rules != config || !in.Has(f.name) {
			continue
		}
		encoded, isText := in.Get(f.name).(string)
		plain, err := base64.StdEncoding.Strict().DecodeString(encoded)
		if !isText || err != nil || strings.ContainsAny(encoded, "\r\n") || !utf8.Valid(plain) {
			return apiwrite.InvalidField(f.name, "The "+f.name+" should be base64 encoded.")
		}
		in.Set(f.name, string(plain))
	}
	return nil
}

// IsEngine tells whether the name is one of DATABASE_TYPES.
func IsEngine(name string) bool {
	return slices.ContainsFunc(Engines, func(e Engine) bool { return string(e.Name) == name })
}
