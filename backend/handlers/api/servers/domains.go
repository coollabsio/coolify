package servers

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"app/internal/access"
	"app/internal/apiview"
)

var errAppNotFound = errors.New("application not found")

func domainHost(raw string) string {
	raw = strings.ReplaceAll(strings.ReplaceAll(raw, "http://", ""), "https://", "")
	authority, _, _ := strings.Cut(raw, "/")
	if strings.HasPrefix(authority, "[") {
		if i := strings.IndexByte(authority, ']'); i >= 0 {
			return authority[:i+1]
		}
	}
	host, _, _ := strings.Cut(authority, ":")
	return host
}

func domains(r *http.Request, db *sql.DB, p access.Principal, uuid string) (any, error) {
	ctx := r.Context()
	var id int64
	var ip, v4, v6 string
	if err := db.QueryRowContext(ctx, `SELECT s.id,regexp_replace(s.ip,'[^0-9a-zA-Z.:%-]','','g'),
  COALESCE(i.public_ipv4,''),COALESCE(i.public_ipv6,'') FROM servers s
  LEFT JOIN instance_settings i ON i.id=0 WHERE s.team_id=$1 AND s.uuid=$2 AND s.deleted_at IS NULL`,
		p.TeamID, uuid).Scan(&id, &ip, &v4, &v6); err != nil {
		return nil, err
	}
	if app := r.URL.Query().Get("uuid"); app != "" && app != "0" {
		var project, env string
		var fqdn *string
		err := db.QueryRowContext(ctx, `SELECT pr.uuid,e.uuid,a.fqdn FROM applications a JOIN environments e ON a.environment_id=e.id
    JOIN projects pr ON e.project_id=pr.id WHERE pr.team_id=$1 AND a.uuid=$2 AND a.deleted_at IS NULL`, p.TeamID, app).Scan(&project, &env, &fqdn)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errAppNotFound
		}
		if err != nil {
			return nil, err
		}
		if !p.CanReadResource(project, env, app) {
			return nil, errAppNotFound
		}
		if fqdn == nil {
			return []string{}, nil
		}
		return strings.Split(*fqdn, ","), nil
	}
	rows, err := db.QueryContext(ctx, `
 WITH ips AS (
  SELECT 1 AS pos,a.id,a.uuid,a.fqdn,a.environment_id FROM applications a
  JOIN (
   SELECT id,'App\Models\StandaloneDocker' AS kind FROM standalone_dockers WHERE server_id=$1
   UNION ALL SELECT id,'App\Models\SwarmDocker' FROM swarm_dockers WHERE server_id=$1
  ) d ON d.id=a.destination_id AND d.kind=a.destination_type WHERE a.deleted_at IS NULL
  UNION ALL
  SELECT 2,sa.id,s.uuid,sa.fqdn,s.environment_id FROM services s
  JOIN service_applications sa ON sa.service_id=s.id AND sa.deleted_at IS NULL
  WHERE s.server_id=$1 AND s.deleted_at IS NULL)
 SELECT pr.uuid,e.uuid,i.uuid,COALESCE(i.fqdn,'') FROM ips i
 JOIN environments e ON e.id=i.environment_id JOIN projects pr ON pr.id=e.project_id
 WHERE pr.team_id=$2 ORDER BY i.pos,pr.id,i.id`, id, p.TeamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := false
	hosts := []string{}
	for rows.Next() {
		var project, env, resource, fqdns string
		if err := rows.Scan(&project, &env, &resource, &fqdns); err != nil {
			return nil, err
		}
		if !p.CanReadResource(project, env, resource) {
			continue
		}
		seen = true
		for fqdn := range strings.SplitSeq(fqdns, ",") {
			if host := domainHost(fqdn); host != "" {
				hosts = append(hosts, host)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	result := []apiview.ServerObject{}
	if !seen {
		return result, nil
	}
	ips := []string{ip}
	if ip == "host.docker.internal" && (v4 != "" || v6 != "") {
		ips = nil
		if v4 != "" {
			ips = append(ips, v4)
		}
		if v6 != "" && v6 != v4 {
			ips = append(ips, v6)
		}
	}
	for _, ip := range ips {
		result = append(result, apiview.ServerObject{"ip": ip, "domains": hosts})
	}
	return result, nil
}
