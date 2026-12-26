package webresource

import (
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/databaseops"
	"app/internal/resourcestatus"
	"app/internal/servicefiles"
)

// Host is a server of a resource.
type Host struct {
	ID    int64
	IP    string
	Name  string
	Swarm bool
	// Functional is Server::isFunctional().
	Functional bool
	// Proxy is $server->proxyType().
	Proxy string
}

const hostColumns = `s.id,s.ip,s.name,COALESCE(c.is_swarm_manager,false) OR COALESCE(c.is_swarm_worker,false),
 COALESCE(c.is_reachable AND c.is_usable AND NOT c.force_disabled,false) AND trim(s.ip) NOT IN ('','1.2.3.4','0.0.0.0','::'),COALESCE(s.proxy->>'type','')`

func scanHost(row interface{ Scan(...any) error }) (*Host, error) {
	h := &Host{}
	if err := row.Scan(&h.ID, &h.IP, &h.Name, &h.Swarm, &h.Functional, &h.Proxy); err != nil {
		return nil, err
	}
	return h, nil
}

// Host is $resource->destination->server, or $service->server. It is nil when the server is gone.
func (p *Page) Host() (*Host, error) {
	if p.host != nil {
		return p.host, nil
	}
	if p.Type != "service" {
		host, err := p.destinationHost()
		p.host = host
		return host, err
	}
	host, err := p.hostByID(p.Record.Raw("server_id"))
	p.host = host
	return host, err
}

// destinationHost is $resource->destination->server.
func (p *Page) destinationHost() (*Host, error) {
	table := "standalone_dockers"
	if p.Record.Raw("destination_type") == apiwrite.ModelOf("swarm_docker").Class {
		table = "swarm_dockers"
	}
	var id any
	err := p.Unit.Tx.QueryRowContext(p.Unit.Ctx, "SELECT server_id FROM "+table+" WHERE id=$1", p.Record.Raw("destination_id")).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return p.hostByID(id)
}

func (p *Page) hostByID(id any) (*Host, error) {
	host, err := scanHost(p.Unit.Tx.QueryRowContext(p.Unit.Ctx, "SELECT "+hostColumns+" FROM servers s LEFT JOIN server_settings c ON c.server_id=s.id WHERE s.id=$1 AND s.deleted_at IS NULL", id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return host, err
}

// extraHost is one of $application->additional_servers.
type extraHost struct {
	*Host
	Status string
}

func (p *Page) extraHosts() ([]extraHost, error) {
	rows, err := p.Unit.Tx.QueryContext(p.Unit.Ctx, "SELECT "+hostColumns+`,COALESCE(a.status,'') FROM additional_destinations a JOIN servers s ON s.id=a.server_id
 LEFT JOIN server_settings c ON c.server_id=s.id WHERE a.application_id=$1 AND s.deleted_at IS NULL ORDER BY a.ctid`, p.Record.ID())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []extraHost
	for rows.Next() {
		h := extraHost{Host: &Host{}}
		if err := rows.Scan(&h.ID, &h.IP, &h.Name, &h.Swarm, &h.Functional, &h.Proxy, &h.Status); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// status is $resource->status.
func (p *Page) status() (string, error) {
	switch p.Type {
	case "application":
		extra, err := p.extraHosts()
		var statuses []string
		for _, h := range extra {
			statuses = append(statuses, h.Status)
		}
		return resourcestatus.DestinationStatus(p.Record.Text("status"), statuses), err
	case "database":
		return resourcestatus.DestinationStatus(p.Record.Text("status"), nil), nil
	}
	if _, running, err := databaseops.RunningActivity(p.Unit, p.Record.UUID()); err != nil || running {
		return "starting:unhealthy", err
	}
	rows, err := p.Unit.Tx.QueryContext(p.Unit.Ctx, `SELECT status||CASE WHEN exclude_from_status THEN ':excluded' ELSE '' END FROM (
 SELECT 1 pos,id,status,exclude_from_status FROM service_applications WHERE service_id=$1 AND deleted_at IS NULL AND NOT is_removed_from_compose
 UNION ALL SELECT 2,id,status,exclude_from_status FROM service_databases WHERE service_id=$1 AND deleted_at IS NULL AND NOT is_removed_from_compose) parts ORDER BY pos,id`, p.Record.ID())
	if err != nil {
		return "", err
	}
	defer rows.Close()
	parts := []string{}
	for rows.Next() {
		var part string
		if err := rows.Scan(&part); err != nil {
			return "", err
		}
		parts = append(parts, part)
	}
	return resourcestatus.ServiceStatus(parts), rows.Err()
}

func (p *Page) gitBased() bool {
	return !filled(p.Record.Raw("dockerfile")) && !apiwrite.Bool(p.Record.Raw("is_archive_source")) && p.Record.Text("build_pack") != "dockerimage"
}

// filled is a value that is true for PHP.
func filled(value any) bool { return apiwrite.Bool(value) }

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

// configurationChanged is isConfigurationChanged($save) of a database or a service.
func (p *Page) configurationChanged(save bool) (bool, error) {
	if p.Type == "service" {
		return servicefiles.Changed(p.Unit, p.Record, save)
	}
	columns := hashColumns[p.Record.Model.Type]
	if columns == nil {
		return false, errors.New("no configuration hash for " + p.Record.Model.Type)
	}
	var b strings.Builder
	for _, column := range columns {
		b.WriteString(p.Record.Text(column))
	}
	enabled := "1"
	if value := p.Record.Raw("health_check_enabled"); value != nil && !apiwrite.Bool(value) {
		enabled = "0"
	}
	check := []string{enabled}
	for _, field := range [][2]string{{"interval", "15"}, {"timeout", "5"}, {"retries", "5"}, {"start_period", "5"}} {
		value := field[1]
		if p.Record.Raw("health_check_"+field[0]) != nil {
			value = p.Record.Text("health_check_" + field[0])
		}
		check = append(check, value)
	}
	b.WriteString(strings.Join(check, "|"))
	variables, err := servicefiles.VariablesJSON(p.Unit, p.Record)
	if err != nil {
		return false, err
	}
	b.WriteString(variables)
	if p.Record.Model.Type != "standalone_influxdb" {
		return servicefiles.UpdateHash(p.Unit, p.Record, b.String(), save)
	}
	// InfluxDB still has the plain hash.
	hash := md5Text(b.String())
	if p.Record.Raw("config_hash") == any(hash) {
		return false, nil
	}
	if save {
		p.Record.SetRaw("config_hash", hash)
		return true, p.Unit.Save(p.Record)
	}
	return true, nil
}

func md5Text(text string) string {
	sum := md5.Sum([]byte(text))
	return hex.EncodeToString(sum[:])
}

// app is the application with its settings and its server, for the shared packages.
func (p *Page) app() (*application.Application, error) { return application.Open(p.Unit, p.Record) }
