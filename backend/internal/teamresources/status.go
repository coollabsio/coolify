package teamresources

import (
	"database/sql"
	"strings"

	"app/internal/resourcestatus"
	"app/internal/webauth"
	"app/internal/webshell"
)

// ReadableStatus is the status accessor of a database, and of an application with one server.
func ReadableStatus(status string) string {
	state, health := status, "unhealthy"
	if before, after, found := strings.Cut(status, "("); found {
		after, _, _ = strings.Cut(after, ")")
		state, health = strings.TrimSpace(before), strings.TrimSpace(after)
	} else if before, after, found := strings.Cut(status, ":"); found {
		state, health = strings.TrimSpace(before), strings.TrimSpace(after)
	}
	return state + ":" + health
}

// CombinedStatus is the status of an application on more than one server.
func CombinedStatus(main string, others []string) string {
	split := func(status string) (string, string, bool) {
		state, health, found := strings.Cut(status, ":")
		if !found {
			health = status
		}
		return state, health, found
	}
	mainState, mainHealth, _ := split(main)
	state, health := mainState, mainHealth
	for _, other := range others {
		otherState, otherHealth, found := split(other)
		if otherState != mainState {
			state = "degraded"
		}
		if found && otherHealth != mainHealth {
			health = "unhealthy"
		}
	}
	return state + ":" + health
}

// ApplicationStatuses gives the statuses on the additional servers by application.
func ApplicationStatuses(c *webauth.Context, ids []int64) (map[int64][]string, error) {
	out := map[int64][]string{}
	return out, webshell.Rows(c, `SELECT a.application_id,COALESCE(a.status,'') FROM additional_destinations a JOIN servers s ON s.id=a.server_id AND s.deleted_at IS NULL
 WHERE a.application_id=ANY($1) ORDER BY a.id`, func(rows *sql.Rows) error {
		var id int64
		var status string
		err := rows.Scan(&id, &status)
		out[id] = append(out[id], status)
		return err
	}, ids)
}

// ServiceStatuses is the status of each service from its containers.
func ServiceStatuses(c *webauth.Context, ids []int64) (map[int64]string, error) {
	out, parts := map[int64]string{}, map[int64][]string{}
	err := webshell.Rows(c, `SELECT service_id,COALESCE(status,'')||CASE WHEN exclude_from_status THEN ':excluded' ELSE '' END FROM (
 SELECT service_id,status,exclude_from_status,is_removed_from_compose,0 AS o,id FROM service_applications WHERE service_id=ANY($1) AND deleted_at IS NULL
 UNION ALL SELECT service_id,status,exclude_from_status,is_removed_from_compose,1,id FROM service_databases WHERE service_id=ANY($1) AND deleted_at IS NULL) p
 WHERE is_removed_from_compose IS NOT TRUE ORDER BY o,id`, func(rows *sql.Rows) error {
		var id int64
		var status string
		err := rows.Scan(&id, &status)
		parts[id] = append(parts[id], status)
		return err
	}, ids)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		out[id] = resourcestatus.ServiceStatus(parts[id])
	}
	return out, webshell.Rows(c, `SELECT id FROM services r WHERE id=ANY($1) AND (SELECT properties->>'status' IN ('queued','in_progress') AND COALESCE(updated_at,created_at) >
 $2::timestamp - CASE WHEN properties->>'status'='queued' THEN interval '600 seconds' ELSE interval '900 seconds' END
 FROM activity_log WHERE properties->>'type_uuid'=r.uuid ORDER BY created_at DESC LIMIT 1)`, func(rows *sql.Rows) error {
		var id int64
		err := rows.Scan(&id)
		out[id] = "starting:unhealthy"
		return err
	}, ids, c.App.Now().UTC())
}
