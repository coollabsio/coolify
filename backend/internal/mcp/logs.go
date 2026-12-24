package mcp

import (
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/containerlogs"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/stopping"
)

func init() { register("get_logs", "read:sensitive", getLogs) }

// logSource is the resource whose logs a client asks for.
type logSource struct {
	kind, uuid, name string
	status           any
	owner            *row // The resource itself, or the service of a part.
	service          any  // service_name of a Compose application.
}

// unavailable is an answer without logs, which is not an error of the tool.
type unavailable struct {
	reason, message string
	choices         []any
}

func (u *unavailable) Error() string { return u.message }

var (
	timestampPrefix = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?Z) `)
	phpInteger      = regexp.MustCompile(`^[+-]?(0|[1-9][0-9]*)$`)
)

// validInt is filter_var($value, FILTER_VALIDATE_INT).
func validInt(value any) (int64, bool) {
	switch v := value.(type) {
	case nil, fields, []any:
		return 0, false
	case float64:
		if v != math.Trunc(v) {
			return 0, false
		}
	}
	text := strings.Trim(apiwrite.String(value), " \t\n\r\v\f")
	number, err := strconv.ParseInt(text, 10, 64)
	return number, err == nil && phpInteger.MatchString(text)
}

func getLogs(c *call) (*response, error) {
	s := logSource{service: c.args.Get("service_name")}
	s.kind, _ = c.args.Get("resource").(string)
	if !slices.Contains([]string{"application", "database", "service", "service_application", "service_database"}, s.kind) {
		return c.fail("resource must be one of: application, database, service, service_application, service_database.")
	}
	uuid, refused, err := c.uuidOf("uuid")
	if refused != nil || err != nil {
		return refused, err
	}
	s.uuid = uuid
	if s.service != nil {
		if _, ok := c.text("service_name"); !ok {
			return c.fail("service_name must be a non-empty string.")
		}
		if s.kind != "application" {
			return c.fail("service_name is only supported for resource=application.")
		}
	}
	if found, err := c.logOwner(&s); err != nil {
		return nil, err
	} else if !found {
		return c.missing(title(strings.ReplaceAll(s.kind, "_", " ")), uuid)
	}
	lines := int64(100)
	if number, ok := validInt(c.args.Get("lines")); ok && number > 0 {
		lines = min(number, 500)
	}
	bounds := map[string]string{}
	for _, name := range []string{"since", "until"} {
		value := c.args.Get(name)
		if value == nil || value == "" {
			continue
		}
		text, _ := value.(string)
		if !containerlogs.Bound(text) {
			return c.fail(name+" must be a timestamp such as 2026-12-17T19:15:00Z, a Unix timestamp, or a duration before now such as 2h or 1h30m.", "resource_uuid", uuid)
		}
		bounds[name] = text
	}
	server, about, err := c.logServer(s)
	if err != nil {
		return nil, err
	}
	if server == nil {
		return c.noLogs(s, nil, &unavailable{reason: "no_server", message: "Resource has no server destination; cannot fetch logs."}, "unavailable")
	}
	if about.Get("is_reachable") == false {
		return c.noLogs(s, about, &unavailable{reason: "server_unreachable", message: "Destination server is not reachable from Coolify; cannot fetch live logs."}, "unavailable")
	}
	secrets, err := c.secretsOf(s.owner.model, s.owner.id)
	if err != nil {
		return nil, err
	}
	// One more line tells whether older lines in the range were left out.
	output, err := c.readLogs(s, server, containerlogs.Options{Lines: strconv.FormatInt(lines+1, 10), Since: bounds["since"], Until: bounds["until"], Timestamps: true})
	var none *unavailable
	switch {
	case errors.As(err, &none) && none.choices != nil:
		none.message = secrets.Redact(none.message)
		return c.noLogs(s, about, none, none.reason)
	case errors.As(err, &none) && none.reason == "no_container":
		return c.noLogs(s, about, none, "unavailable")
	case err != nil:
		return c.noLogs(s, about, &unavailable{reason: "log_fetch_failed", message: secrets.Redact(err.Error())}, "error")
	}
	var logLines []string
	if output != "" {
		logLines = strings.Split(strings.TrimRight(output, "\n"), "\n")
	}
	truncated := int64(len(logLines)) > lines
	if truncated {
		logLines = logLines[1:]
	}
	var first, last any
	keep := truth(c.args.Get("show_timestamps"))
	for i, line := range logLines {
		match := timestampPrefix.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		if last = match[1]; first == nil {
			first = last
		}
		if !keep {
			logLines[i] = line[len(match[0]):]
		}
	}
	reply := m("ok", true, "resource", s.kind, "uuid", uuid)
	if s.service != nil {
		reply.Set("service_name", s.service)
	}
	for _, pair := range [][2]any{{"lines", lines}, {"since", orNull(bounds["since"])}, {"until", orNull(bounds["until"])}, {"returned_lines", len(logLines)}, {"truncated", truncated},
		{"first_timestamp", first}, {"last_timestamp", last}, {"logs", secrets.Redact(strings.Join(logLines, "\n"))}, {"redacted", true}} {
		reply.Set(pair[0].(string), pair[1])
	}
	return c.success(c.respond(reply, nil, nil), "resource_uuid", uuid)
}

// logOwner is resolveTeamLogResource().
func (c *call) logOwner(s *logSource) (found bool, err error) {
	part, ofService := strings.CutPrefix(s.kind, "service_")
	if !ofService {
		if s.owner, err = c.find(s.kind, s.uuid); err != nil || s.owner == nil {
			return false, err
		}
		s.name, s.status = deref(s.owner.name), s.owner.state()
		return true, nil
	}
	parent, _ := c.args.Get("parent_uuid").(string)
	item, err := c.part("service_"+part+"s", "x.name,x.status,s.uuid AS service", s.uuid, parent)
	if err != nil || item == nil {
		return false, err
	}
	s.name, s.status = apiwrite.String(item.Get("name")), item.Get("status")
	s.owner, err = c.find("service", item.Get("service").(string))
	return s.owner != nil, err
}

// logServer gives the server of the containers, and what the client sees of it.
func (c *call) logServer(s logSource) (*serverstate.Server, fields, error) {
	where := "s.id=(SELECT server_id FROM services WHERE id=$1)"
	if s.owner.kind != "service" {
		where = `s.id=(SELECT COALESCE(d.server_id,w.server_id) FROM ` + apiwrite.ModelOf(s.owner.model).Table + ` r LEFT JOIN standalone_dockers d ON r.destination_type='App\Models\StandaloneDocker' AND d.id=r.destination_id
 LEFT JOIN swarm_dockers w ON r.destination_type='App\Models\SwarmDocker' AND w.id=r.destination_id WHERE r.id=$1)`
	}
	about, err := c.one("SELECT s.id,s.uuid,s.name,x.is_reachable FROM servers s LEFT JOIN server_settings x ON x.server_id=s.id WHERE s.deleted_at IS NULL AND "+where, s.owner.id)
	if err != nil || about == nil {
		return nil, nil, err
	}
	server, err := serverstate.Load(c.ctx, c.s.DB, about.Get("id").(int64))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	about.Delete("id")
	return server, about, err
}

func (c *call) readLogs(s logSource, server *serverstate.Server, options containerlogs.Options) (string, error) {
	container := s.name + "-" + s.owner.uuid
	switch s.kind {
	case "application":
		id, err := c.applicationContainer(s, server)
		if err != nil {
			return "", err
		}
		return containerlogs.Raw(c.ctx, c.s.Write.Remote, server, id, options)
	case "database":
		container = s.uuid
	case "service":
		parts, err := c.query(`SELECT resource,uuid,name FROM (SELECT 1 AS pos,id,'service_application' AS resource,uuid,name FROM service_applications WHERE service_id=$1 AND deleted_at IS NULL
 UNION ALL SELECT 2,id,'service_database',uuid,name FROM service_databases WHERE service_id=$1 AND deleted_at IS NULL) x ORDER BY pos,id`, s.owner.id)
		if err != nil {
			return "", err
		}
		if len(parts) == 0 {
			return "", errors.New("Service has no containers.")
		}
		if len(parts) > 1 {
			return "", &unavailable{"multiple_containers", "Service has multiple containers. Call get_logs with resource=service_application or service_database and the child uuid.", parts}
		}
		container = apiwrite.String(parts[0].(fields).Get("name")) + "-" + s.uuid
	}
	if exists, err := c.containerExists(server, container); err != nil {
		return "", err
	} else if !exists {
		return "", &unavailable{reason: "no_container", message: "No container exists on the server."}
	}
	return containerlogs.Raw(c.ctx, c.s.Write.Remote, server, container, options)
}

func (c *call) applicationContainer(s logSource, server *serverstate.Server) (string, error) {
	containers, err := stopping.Deps{Env: &serverstate.Env{Remote: c.s.Write.Remote}}.ApplicationContainers(c.ctx, &stopping.Server{Server: server}, s.uuid, 0, false)
	if err != nil {
		return "", err
	}
	if len(containers) == 0 {
		return "", &unavailable{reason: "no_container", message: "Application has no container on the server."}
	}
	var services []string
	for _, container := range containers {
		if name := composeService(container.Labels); name != "" && name != "0" && !slices.Contains(services, name) {
			services = append(services, name)
		}
	}
	slices.SortStableFunc(services, phpvalue.Compare)
	choices := []any{}
	for _, name := range services {
		choices = append(choices, m("resource", "application", "uuid", s.uuid, "service_name", name))
	}
	if s.service != nil {
		for _, container := range containers {
			if composeService(container.Labels) == s.service {
				return container.ID, nil
			}
		}
		return "", &unavailable{"service_not_found", "No container found for service_name '" + s.service.(string) + "'.", choices}
	}
	if len(choices) > 1 {
		app, err := c.one("SELECT build_pack FROM applications WHERE id=$1", s.owner.id)
		if err != nil {
			return "", err
		}
		if app.Get("build_pack") == "dockercompose" {
			return "", &unavailable{"multiple_containers", "Application has multiple compose services. Call get_logs with resource=application, the uuid, and service_name.", choices}
		}
	}
	i := max(0, slices.IndexFunc(containers, func(container stopping.Container) bool { return container.State == "running" }))
	return containers[i].ID, nil
}

// composeService is the last label com.docker.compose.service.
func composeService(labels string) string {
	name := ""
	for label := range strings.SplitSeq(labels, ",") {
		if value, ok := strings.CutPrefix(label, "com.docker.compose.service="); ok {
			name = value
		}
	}
	return name
}

func (c *call) containerExists(server *serverstate.Server, container string) (bool, error) {
	command := "docker inspect --format '{{json .}}' " + remote.Quote(container)
	if server.IsSwarm() {
		command = "docker service ls --filter " + remote.Quote("name="+container) + " --format '{{json .}}' "
	}
	out, err := c.s.Write.Remote.Run(c.ctx, server.Server, []string{"timeout -k 5s 20s " + command}, remote.Opts{IgnoreErrors: true, Timeout: 30 * time.Second})
	if err != nil {
		return false, err
	}
	first, _, _ := strings.Cut(out.Text, "\n")
	return strings.HasPrefix(first, "{") && json.Valid([]byte(first)), nil
}

func (c *call) noLogs(s logSource, server fields, why *unavailable, outcome string) (*response, error) {
	history := any(emptyObject)
	if s.kind == "application" {
		history = m("application_uuid", s.uuid)
	}
	next := []any{suggest("list_unhealthy_resources", emptyObject, "See all unhealthy resources"), suggest("list_deployments", history, "Check deploy history")}
	switch s.kind {
	case "application":
		next = append(next, suggest("get_application", m("uuid", s.uuid), "Refresh application status"),
			suggest("get_deployment", m("uuid", "{deployment_uuid}", "include_log_summary", true), "If a failed deploy exists, use its UUID"),
			control("application", "start", s.uuid, "Start/deploy if token has deploy ability"))
	case "database", "service":
		next = append(next, suggest("get_"+s.kind, m("uuid", s.uuid), "Refresh "+s.kind+" status"), control(s.kind, "start", s.uuid, "Start if token has deploy ability"))
	}
	var about any
	if server != nil {
		about = server
	}
	reply := m("ok", false, "reason", why.reason, "message", why.message, "resource", s.kind, "uuid", s.uuid, "status", s.status, "server", about, "next_tools", c.onlyVisible(next))
	if why.choices != nil {
		reply.Set("choices", why.choices)
	}
	return c.success(c.respond(reply, nil, nil), "resource_uuid", s.uuid, "outcome", outcome)
}
