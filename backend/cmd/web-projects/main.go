// web-projects is a private, single-request reader for the Svelte project list.
// PHP resolves the session, policies and visible identifiers before spawning it.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type request struct {
	User         *int64   `json:"user"`
	Team         *int64   `json:"team"`
	Projects     []string `json:"projects"`
	Environments []int64  `json:"environments"`
	Full         []int64  `json:"full"`
	Resources    []string `json:"resources"`
}

type summary struct {
	Count   int64    `json:"count"`
	Servers []string `json:"servers"`
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := run(ctx, os.Stdin, os.Stdout); err != nil {
		// Never send connection details or request identifiers to the application log.
		fmt.Fprintln(os.Stderr, "project summary unavailable")
		os.Exit(1)
	}
}

func run(ctx context.Context, in io.Reader, out io.Writer) error {
	var q request
	if err := json.NewDecoder(in).Decode(&q); err != nil {
		return err
	}
	if q.Team == nil || q.User == nil || len(q.Projects) == 0 {
		return errors.New("missing project scope")
	}
	cfg, err := pgx.ParseConfig("")
	if err != nil {
		return err
	}
	cfg.RuntimeParams["default_transaction_read_only"] = "on"
	cfg.RuntimeParams["search_path"] = pgx.Identifier{os.Getenv("COOLIFY_PROJECT_SCHEMA")}.Sanitize()
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	rows, err := conn.Query(ctx, query, *q.User, *q.Team, q.Projects, q.Environments, q.Full, q.Resources)
	if err != nil {
		return err
	}
	defer rows.Close()
	result := make(map[string]summary)
	for rows.Next() {
		var uuid string
		var s summary
		if err := rows.Scan(&uuid, &s.Count, &s.Servers); err != nil {
			return err
		}
		result[uuid] = s
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(result) != len(q.Projects) {
		return errors.New("project scope changed")
	}
	return json.NewEncoder(out).Encode(result)
}

// Table names are fixed at build time. An environment can be visible solely
// because it contains one granted resource. Never count its ungranted siblings.
func resourceUnion() string {
	tables := []string{"applications", "services", "standalone_postgresqls", "standalone_redis", "standalone_keydbs", "standalone_dragonflies", "standalone_clickhouses", "standalone_influxdbs", "standalone_mongodbs", "standalone_mysqls", "standalone_mariadbs", "standalone_sqlites"}
	selects := make([]string, 0, len(tables))
	for _, table := range tables {
		application := "NULL::bigint"
		if table == "applications" {
			application = "r.id"
		}
		selects = append(selects, `SELECT e.project_id, r.destination_type, r.destination_id, `+application+` AS application_id
 FROM `+table+` r JOIN visible_environments e ON r.environment_id=e.id
 WHERE r.deleted_at IS NULL AND (e.id=ANY($5::bigint[]) OR r.uuid=ANY($6::text[]))`)
	}
	return strings.Join(selects, " UNION ALL ")
}

var query = `
WITH visible_projects AS (
 SELECT id,uuid FROM projects WHERE team_id=$2 AND uuid=ANY($3::text[])
 AND EXISTS (SELECT 1 FROM team_user WHERE user_id=$1 AND team_id=$2)
), visible_environments AS (
 SELECT e.id,e.project_id FROM environments e JOIN visible_projects p ON p.id=e.project_id
 WHERE e.id=ANY($4::bigint[])
), resources AS (` + resourceUnion() + `),
hosts AS (
 SELECT r.project_id,d.server_id FROM resources r JOIN standalone_dockers d
 ON r.destination_type='App\Models\StandaloneDocker' AND r.destination_id=d.id
 UNION ALL
 SELECT r.project_id,d.server_id FROM resources r JOIN swarm_dockers d
 ON r.destination_type='App\Models\SwarmDocker' AND r.destination_id=d.id
 UNION ALL
 SELECT r.project_id,a.server_id FROM resources r JOIN additional_destinations a ON r.application_id=a.application_id
), counts AS (
 SELECT project_id,count(*) AS total FROM resources GROUP BY project_id
), names AS (
 SELECT h.project_id,array_agg(DISTINCT s.name) AS servers
 FROM hosts h JOIN servers s ON s.id=h.server_id AND s.team_id=$2 AND s.deleted_at IS NULL
 WHERE s.name IS NOT NULL GROUP BY h.project_id
)
SELECT p.uuid,COALESCE(c.total,0),COALESCE(n.servers,'{}') FROM visible_projects p
LEFT JOIN counts c ON c.project_id=p.id LEFT JOIN names n ON n.project_id=p.id`
