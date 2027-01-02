package teams

import (
	"database/sql"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/cryptreader"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/sqltext"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/webshell"
)

func text(c *webauth.Context, name, fallback string) string {
	if value, ok := c.Input[name].(string); ok {
		return value
	}
	return fallback
}

func oneOf(c *webauth.Context, name string, allowed ...string) string {
	if value := text(c, name, ""); slices.Contains(allowed, value) {
		return value
	}
	return allowed[0]
}

// pages is the part of a list that the page shows.
type pages struct{ size, current, total int64 }

func newPages(c *webauth.Context, least, fallback int64) pages {
	p := pages{size: fallback, current: 1}
	if value, sent := c.Input["perPage"]; sent {
		p.size = max(least, min(100, apiwrite.Int(value)))
	}
	if page, err := strconv.ParseInt(text(c, "page", ""), 10, 64); err == nil && page > 0 {
		p.current = page
	}
	return p
}

func (p pages) props(rows []inertia.Props) inertia.Props {
	from, to := int64(0), int64(0)
	if len(rows) > 0 {
		from = (p.current-1)*p.size + 1
		to = from + int64(len(rows)) - 1
	}
	return inertia.P("data", rows, "from", from, "to", to, "total", p.total, "currentPage", p.current, "lastPage", max(1, (p.total+p.size-1)/p.size))
}

var auditSorts = map[string]sqltext.SQL{"time": "created_at", "actor": "actor_name", "activity": "description", "source": "source"}

func AuditLog(c *webauth.Context) (*webauth.Response, error) {
	team := c.Team
	if !team.Admin() {
		return nil, webaction.Refused
	}
	search, action, source := text(c, "search", ""), text(c, "action", "all"), text(c, "source", "all")
	list, sort, order := newPages(c, 10, 25), "time-desc", sqltext.SQL("created_at DESC,id DESC")
	if field, direction, _ := strings.Cut(text(c, "sort", ""), "-"); auditSorts[field] != "" && (direction == "asc" || direction == "desc") && field+direction != "timedesc" {
		sort, order = field+"-"+direction, auditSorts[field]+" "+sqltext.Name(direction)+","+order
	}
	const visible = `(team_id=$1 OR ($2::boolean AND team_id IS NULL))`
	instance := team.ID == 0 && c.User.InstanceAdmin()
	actions := []inertia.Props{inertia.P("value", "all", "label", "All actions")}
	err := webshell.Rows(c, `SELECT DISTINCT action FROM audit_events WHERE `+visible+` ORDER BY action`, func(rows *sql.Rows) error {
		var name string
		err := rows.Scan(&name)
		actions = append(actions, inertia.P("value", name, "label", apiwrite.Headline(name)))
		return err
	}, team.ID, instance)
	if err != nil {
		return nil, err
	}
	const filtered = ` FROM audit_events WHERE ` + visible + ` AND ($3='all' OR action=$3) AND ($4='all' OR source=$4) AND ($5='' OR event LIKE '%'||$5||'%' OR description LIKE '%'||$5||'%'
 OR resource_name LIKE '%'||$5||'%' OR actor_name LIKE '%'||$5||'%' OR actor_email LIKE '%'||$5||'%')`
	args := []any{team.ID, instance, action, source, strings.TrimSpace(search)}
	if err := c.App.DB.QueryRowContext(c, `SELECT COUNT(*)`+filtered, args...).Scan(&list.total); err != nil {
		return nil, err
	}
	events := []inertia.Props{}
	err = webshell.Rows(c, `SELECT id,actor_name,actor_type,actor_email,actor_token_name,description,event,source,action,created_at,changes`+filtered+` ORDER BY `+order+` LIMIT $6 OFFSET $7`, func(rows *sql.Rows) error {
		var id int64
		var actor, email, token, description, sealed *string
		var kind, event, source, action string
		var created time.Time
		if err := rows.Scan(&id, &actor, &kind, &email, &token, &description, &event, &source, &action, &created, &sealed); err != nil {
			return err
		}
		if present(actor) == nil {
			name := apiwrite.Headline(kind)
			actor = &name
		}
		changes, err := auditChanges(c, sealed)
		events = append(events, inertia.P("id", id, "actor", *actor, "actorEmail", present(email), "actorTokenName", present(token), "description", description, "event", event,
			"source", strings.ToUpper(source), "action", apiwrite.Headline(action), "createdAt", created.Format("2006-01-02T15:04:05-07:00"),
			"createdAtTitle", created.Format("Mon, Jan 2, 2006 3:04 PM"), "createdAtHuman", phptime.Ago(created, c.App.Now()), "changes", changes))
		return err
	}, append(args, list.size, (list.current-1)*list.size)...)
	if err != nil {
		return nil, err
	}
	layout, err := teamLayout(c, team)
	if err != nil {
		return nil, err
	}
	return c.Render("Team/AuditLog", inertia.P("title", "Team Audit Log | Coolify", "teamLayout", layout,
		"filters", inertia.P("search", search, "action", action, "source", source, "sort", sort, "perPage", list.size), "actionOptions", actions, "events", list.props(events)))
}

// present is $text ?: null.
func present(text *string) any {
	if text == nil || *text == "" || *text == "0" {
		return nil
	}
	return *text
}

func auditChanges(c *webauth.Context, sealed *string) (any, error) {
	if sealed == nil {
		return nil, nil
	}
	plain, err := cryptreader.String(c.App.Crypt, *sealed)
	if err != nil {
		return nil, err
	}
	value, err := apiwrite.Decode([]byte(plain))
	if err != nil {
		return nil, err
	}
	fields, ok := value.(*apiwrite.Map)
	if !ok || fields.Len() == 0 {
		return nil, nil
	}
	out := []inertia.Props{}
	for _, field := range fields.Keys() {
		change, _ := fields.Get(field).(*apiwrite.Map)
		if change == nil {
			change = apiwrite.M()
		}
		out = append(out, inertia.P("field", apiwrite.Headline(field), "old", changeText(change.Get("old")), "new", changeText(change.Get("new"))))
	}
	return out, nil
}

// changeText is an earlier or new value as text.
func changeText(value any) string {
	switch v := value.(type) {
	case nil:
		return "None"
	case bool:
		if v {
			return "True"
		}
		return "False"
	case []any, *apiwrite.Map:
		raw, err := apiwrite.Encode(v)
		if err != nil {
			return ""
		}
		return strings.ReplaceAll(string(raw), `\/`, "/")
	}
	return apiwrite.String(value)
}
