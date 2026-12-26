// Package variables reads and writes the environment variables of applications, databases and services, and
// writes the shared variables of teams, projects, environments and servers.
package variables

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"app/internal/access"
	"app/internal/api"
	"app/internal/cryptreader"
	"go.laravel.com/crypt"
)

var (
	errDenied  = errors.New("You are not authorized to perform this action.")
	errProject = errors.New("Project not found.")
	errArchive = errors.New("Archive sites do not use environment variables.")
)

type reader struct {
	ctx   context.Context
	tx    *sql.Tx
	user  access.Principal
	crypt *crypt.Encrypter
}

func (q *reader) decrypt(value string, shared bool) (string, error) {
	if q.crypt == nil {
		var err error
		q.crypt, err = cryptreader.New()
		if err != nil {
			return "", err
		}
	}
	if shared {
		return cryptreader.String(q.crypt, value)
	}
	return cryptreader.SerializedString(q.crypt, value)
}

// Team lists the shared variables of a team.
func Team(c *api.Context) { list(c, "team") }

// Project lists the shared variables of a project.
func Project(c *api.Context) { list(c, "project") }

// Environment lists the shared variables of an environment.
func Environment(c *api.Context) { list(c, "environment") }

// Server lists the shared variables of a server.
func Server(c *api.Context) { list(c, "server") }

// Application lists the variables of an application.
func Application(c *api.Context) { list(c, "application") }

// Database lists the variables of a database.
func Database(c *api.Context) { list(c, "database") }

// Service lists the variables of a service.
func Service(c *api.Context) { list(c, "service") }

// Resolve the parent and read its variables from one snapshot. A concurrent
// resource transfer must not let a second query cross the team boundary.
func list(c *api.Context, kind string) {
	c.W.Header().Set("Content-Type", "application/json")
	c.W.Header().Set("Cache-Control", "no-cache, private")
	var result []map[string]any
	tx, err := c.DB.BeginTx(c.R.Context(), &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err == nil {
		q := reader{ctx: c.R.Context(), tx: tx, user: c.P}
		switch kind {
		case "team", "server", "project", "environment":
			result, err = q.shared(kind, c.R.PathValue("uuid"), c.R.PathValue("environment_name_or_uuid"))
		default:
			result, err = q.resource(kind, c.R.PathValue("uuid"))
		}
		tx.Rollback()
	}
	if err == nil {
		json.NewEncoder(c.W).Encode(result)
		return
	}
	status := 500
	body := map[string]string{"message": "Server Error"}
	switch {
	case errors.Is(err, errDenied):
		c.Effects.AuditPolicyDenied(c.R, c.DB, c.Cloud, &c.P)
		status, body["message"], body["error"] = 403, err.Error(), "Unauthorized"
	case errors.Is(err, errArchive):
		status, body["message"] = 422, err.Error()
	case errors.Is(err, errProject):
		status, body["message"] = 404, err.Error()
	case errors.Is(err, sql.ErrNoRows):
		status = 404
		body["message"] = map[string]string{"server": "Server", "environment": "Environment", "application": "Application", "service": "Service", "database": "Database"}[kind] + " not found."
	}
	c.W.WriteHeader(status)
	json.NewEncoder(c.W).Encode(body)
}

const timestamps = `to_char(created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS created_at,
 to_char(updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS updated_at`

func (q *reader) shared(kind, uuid, env string) ([]map[string]any, error) {
	p := q.user
	var id int64
	var err error
	allowed := len(p.Layers) == 0
	reveal := p.ServerSensitive
	switch kind {
	case "team":
		id = p.TeamID
	case "server":
		err = q.tx.QueryRowContext(q.ctx, "SELECT id FROM servers WHERE team_id=$1 AND uuid=$2 AND deleted_at IS NULL", p.TeamID, uuid).Scan(&id)
	case "project", "environment":
		err = q.tx.QueryRowContext(q.ctx, "SELECT id FROM projects WHERE team_id=$1 AND uuid=$2", p.TeamID, uuid).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) || err == nil && !p.CanOpen(uuid, "") {
			return nil, errProject
		}
		if err != nil {
			return nil, err
		}
		allowed = p.CanReadProject(uuid)
		if kind == "environment" {
			// A name can equal a different environment's UUID.
			var envUUID string
			err = q.tx.QueryRowContext(q.ctx, `SELECT id,uuid FROM environments WHERE project_id=$1 AND (uuid=$2 OR name=$2)
     ORDER BY (uuid=$2) DESC,id LIMIT 1`, id, env).Scan(&id, &envUUID)
			if err == nil && !p.CanOpen(uuid, envUUID) {
				return nil, sql.ErrNoRows
			}
			allowed = p.CanReadEnvironment(uuid, envUUID)
		}
		reveal = p.HasAbility("read:sensitive")
	default:
		return nil, errDenied
	}
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, errDenied
	}
	// kind is a constant selected by the route switch above.
	rows, err := q.tx.QueryContext(q.ctx, `SELECT row_to_json(fields), CASE WHEN $4 AND NOT fields.is_shown_once THEN s.value END
 FROM shared_environment_variables s
 CROSS JOIN LATERAL (SELECT id,key,type,is_shown_once,is_literal,is_multiline,comment,`+timestamps+`) fields
 WHERE s.team_id=$1 AND s.type=$2 AND s.`+kind+`_id=$3 ORDER BY s.id`, p.TeamID, kind, id, reveal)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var raw []byte
		var encrypted *string
		if err := rows.Scan(&raw, &encrypted); err != nil {
			return nil, err
		}
		var item map[string]any
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, err
		}
		if reveal && item["is_shown_once"] == false {
			item["value"] = nil
			if encrypted != nil {
				value, err := q.decrypt(*encrypted, true)
				if err != nil {
					return nil, err
				}
				item["value"] = value
			}
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
