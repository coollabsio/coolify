package notify

import (
	"context"
	"database/sql"
	"net/mail"
	"strings"

	"app/internal/apiwrite"
	"app/internal/live"
	"app/internal/webauth"
)

type member struct {
	id    int64
	email string
}

func members(ctx context.Context, d *live.Deps, team int64) (list []member, err error) {
	rows, err := d.DB.QueryContext(ctx, "SELECT u.id, u.email FROM users u JOIN team_user m ON m.user_id = u.id WHERE m.team_id = $1 ORDER BY u.id", team)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m member
		if err := rows.Scan(&m.id, &m.email); err != nil {
			return nil, err
		}
		list = append(list, m)
	}
	return list, rows.Err()
}

// recipients is Team::getRecipients(): the members who may see the record of the email. ability is a policy method.
func (n *Notification) recipients(ctx context.Context, d *live.Deps, team int64, ability string) ([]string, error) {
	all, err := members(ctx, d, team)
	if err != nil {
		return nil, err
	}
	addresses := []string{}
	for _, m := range all {
		if n.about != nil {
			allowed, err := n.about.allows(ctx, d, m.id, team, ability)
			if err != nil {
				return nil, err
			}
			if !allowed {
				continue
			}
		}
		if validEmail(m.email) {
			addresses = append(addresses, m.email)
		}
	}
	return addresses, nil
}

// validEmail is FILTER_VALIDATE_EMAIL for the addresses that Coolify stores.
func validEmail(email string) bool {
	parsed, err := mail.ParseAddress(email)
	return err == nil && parsed.Address == email && strings.Contains(email[strings.LastIndexByte(email, '@'):], ".")
}

// allows is the policy of the record that a notification is about.
func (s *subject) allows(ctx context.Context, d *live.Deps, user, team int64, ability string) (bool, error) {
	kind := s.Model.Type
	if kind == "team" || kind == "server" {
		of := s.ID()
		if kind == "server" {
			of = apiwrite.Int(s.Raw("team_id"))
		}
		access, admin, err := webauth.MemberAccess(ctx, d.DB, user, team)
		if err != nil || access == nil {
			return false, err
		}
		return of == team && access.WholeTeam() && (kind == "team" || ability == "view" || admin), nil
	}
	at := s.Record
	if s.owner != nil {
		at = s.owner
	}
	level := map[string]string{"view": "read", "viewSensitive": "read:sensitive", "update": "write"}[ability]
	if at.ID() == 0 && at.Model.Type != "application" && at.Model.Type != "service" {
		// The database of the instance has no project.
		access, admin, err := webauth.MemberAccess(ctx, d.DB, user, 0)
		if err != nil || access == nil {
			return false, err
		}
		return ability == "view" || admin && access.Allows(level, "", "", ""), nil
	}
	if s.project == nil {
		return false, nil
	}
	access, _, err := webauth.MemberAccess(ctx, d.DB, user, apiwrite.Int(s.project.Raw("team_id")))
	if err != nil || access == nil {
		return false, err
	}
	if ability == "update" {
		if managed, err := isManaged(ctx, d.DB, at); err != nil || managed {
			return false, err
		}
	}
	return access.Allows(level, s.project.UUID(), s.environment.UUID(), at.UUID()), nil
}

// isManaged is ManagedResources::isManaged(): a coolify.json file owns the resource.
func isManaged(ctx context.Context, db *sql.DB, rec *apiwrite.Record) (managed bool, err error) {
	if rec.Raw("config_key") == nil {
		return false, nil
	}
	err = db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM environment_config_links WHERE environment_id = $1 AND suspended_at IS NULL)", rec.Raw("environment_id")).Scan(&managed)
	return managed, err
}
