package teamresources

import (
	"database/sql"
	"strings"

	"app/internal/apiwrite"
	composephp "app/internal/compose/php"
	"app/internal/dns"
	"app/internal/inertia"
	"app/internal/logos"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/sqltext"
	"app/internal/webauth"
	"app/internal/webshell"
)

// Row is one row of a resource list.
type Row struct {
	ID                        int64
	table, UUID, Name, Status string
	Description, Key, Server  *string
	Restarts, Maximum         int64
	LimitReached, Functional  bool
	Domains                   *string
	Logo                      logos.Source
	labels                    string
	ServiceType               string
	Hash, Dismissed           *string
}

// Rows reads the rows of a resource table. where can use r, and d and w for the Docker and Swarm destination.
func Rows(c *webauth.Context, table, where sqltext.SQL, args ...any) ([]*Row, error) {
	joined := sqltext.SQL(` LEFT JOIN servers s ON s.id=COALESCE(d.server_id,w.server_id) AND s.deleted_at IS NULL LEFT JOIN server_settings t ON t.server_id=s.id`)
	columns := sqltext.SQL(`r.id,r.uuid,COALESCE(r.name,''),r.description,r.config_key,s.name,`)
	if table == "standalone_influxdbs" {
		columns = sqltext.Replace(columns, "r.config_key", "NULL::text")
	}
	switch table {
	case "applications":
		columns += remote.FunctionalServer + ` AND NOT EXISTS(SELECT 1 FROM additional_destinations a JOIN servers s ON s.id=a.server_id AND s.deleted_at IS NULL
 LEFT JOIN server_settings t ON t.server_id=s.id WHERE a.application_id=r.id AND NOT ` + remote.FunctionalServer + `),
 COALESCE(r.status,''),COALESCE(r.restart_count,0),COALESCE(r.max_restart_count,0),COALESCE(r.restart_limit_reached AND r.container_present,false),
 r.fqdn,COALESCE(r.is_archive_source,false),COALESCE(r.is_http_basic_auth_enabled,false),COALESCE(r.build_pack,''),COALESCE(r.source_type,''),
 CASE WHEN r.build_pack<>'dockercompose' AND a.is_container_label_readonly_enabled=false THEN COALESCE(r.custom_labels,'') ELSE '' END`
		joined += ` LEFT JOIN application_settings a ON a.application_id=r.id`
	case "services":
		columns += `COALESCE((SELECT ` + remote.FunctionalServer + ` FROM servers s LEFT JOIN server_settings t ON t.server_id=s.id WHERE s.id=r.server_id AND s.deleted_at IS NULL),false),
 '',0,0,false,COALESCE(r.service_type,''),r.template_reference_hash,r.template_dismissed_hash`
	default:
		columns += remote.FunctionalServer + `,COALESCE(r.status,''),COALESCE(r.restart_count,0),0,false`
	}
	out := []*Row{}
	err := webshell.Rows(c, `SELECT `+columns+` FROM `+table+` r`+apiwrite.DestinationJoins+joined+` WHERE r.deleted_at IS NULL AND `+where+` ORDER BY r.id`, func(rows *sql.Rows) error {
		r := &Row{table: string(table)}
		into := []any{&r.ID, &r.UUID, &r.Name, &r.Description, &r.Key, &r.Server, &r.Functional, &r.Status, &r.Restarts, &r.Maximum, &r.LimitReached}
		switch table {
		case "applications":
			into = append(into, &r.Domains, &r.Logo.Archive, &r.Logo.BasicAuth, &r.Logo.BuildPack, &r.Logo.Source, &r.labels)
		case "services":
			into = append(into, &r.ServiceType, &r.Hash, &r.Dismissed)
		}
		if err := rows.Scan(into...); err != nil {
			return err
		}
		out = append(out, r)
		return nil
	}, args...)
	return out, err
}

// Tags gives the tags of records of one model by record.
func Tags(c *webauth.Context, model string, ids []int64) (map[int64][]inertia.Props, error) {
	out := map[int64][]inertia.Props{}
	return out, webshell.Rows(c, `SELECT g.taggable_id,t.id,t.name FROM tags t INNER JOIN taggables g ON t.id=g.tag_id WHERE g.taggable_type=$1 AND g.taggable_id=ANY($2) ORDER BY t.name`, func(rows *sql.Rows) error {
		var record, id int64
		var name string
		err := rows.Scan(&record, &id, &name)
		out[record] = append(out[record], inertia.P("id", id, "name", name))
		return err
	}, model, ids)
}

// Models are the classes of resourceTables.
var Models = map[string]string{"applications": "Application", "services": "Service", "standalone_postgresqls": "StandalonePostgresql",
	"standalone_redis": "StandaloneRedis", "standalone_keydbs": "StandaloneKeydb", "standalone_dragonflies": "StandaloneDragonfly",
	"standalone_clickhouses": "StandaloneClickhouse", "standalone_influxdbs": "StandaloneInfluxdb", "standalone_mongodbs": "StandaloneMongodb",
	"standalone_mysqls": "StandaloneMysql", "standalone_mariadbs": "StandaloneMariadb", "standalone_sqlites": "StandaloneSqlite"}

func IDs(items []*Row) []int64 {
	out := []int64{}
	for _, item := range items {
		out = append(out, item.ID)
	}
	return out
}

// PublicDomains is Application::publicUrls().
func (r *Row) PublicDomains() any {
	var urls []string
	if phpvalue.Filled(r.labels) {
		urls = dns.LabelURLs(r.labels)
	}
	if urls == nil && r.Domains != nil {
		for url := range strings.SplitSeq(*r.Domains, ",") {
			if url = phpvalue.Trim(url); composephp.Truthy(url) {
				urls = append(urls, url)
			}
		}
	}
	if joined := strings.Join(urls, ","); composephp.Truthy(joined) {
		return joined
	}
	return nil
}
