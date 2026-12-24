package webresource

import (
	"cmp"
	"errors"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/containerlogs"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/redaction"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/stopping"
	"app/internal/webauth"
)

func init() {
	layoutRoutes["resource.logs.targets"] = layoutEndpoint(logTargets)
	layoutRoutes["resource.logs.read"] = readLogs((*logReader).read)
	layoutRoutes["resource.logs.copy"] = readLogs(func(l *logReader) (*webauth.Response, error) { return l.export(false) })
	layoutRoutes["resource.logs.download"] = readLogs(func(l *logReader) (*webauth.Response, error) { return l.export(true) })
}

// logServer is a server of the resource with the containers that it lists.
type logServer struct {
	*serverstate.Server
	timezone   any
	archives   bool // It keeps the logs of removed containers.
	listed     bool
	containers []logContainer
}

func (p *Page) logServer(id int64) (*logServer, error) {
	state, err := serverstate.Load(p.Unit.Ctx, p.Unit.Tx, id)
	if err != nil {
		return nil, err
	}
	s := &logServer{Server: state}
	var timezone *string
	err = p.Unit.Tx.QueryRowContext(p.Unit.Ctx, "SELECT server_timezone,COALESCE(is_container_log_archive_enabled,false) FROM server_settings WHERE server_id=$1 ORDER BY id LIMIT 1", id).Scan(&timezone, &s.archives)
	if timezone != nil {
		s.timezone = *timezone
	}
	return s, err
}

// errNoLogServer is a 500 like in PHP, which asks a missing server for its containers.
var errNoLogServer = errors.New("the resource has no server")

// logServers are the servers whose containers belong to the resource.
func (p *Page) logServers() ([]*logServer, error) {
	hosts, err := p.maintenanceHosts()
	if err != nil {
		return nil, err
	}
	var out []*logServer
	for _, host := range hosts {
		s, err := p.logServer(host.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// list is ListLogContainers: the containers of the resource on one server.
func (p *Page) list(s *logServer) error {
	if s.listed || !s.Functional() {
		return nil
	}
	s.listed = true
	if s.IsSwarm() {
		s.containers = []logContainer{{id: p.Record.UUID(), name: p.Record.UUID() + "_" + p.Record.UUID()}}
		return nil
	}
	output, err := p.Unit.Remote.Run(p.Unit.Ctx, s.Server.Server, stopping.OwnerCommands(p.Type, p.Record.UUID(), nil, nil, "{{json .}}"), remote.Opts{})
	if err == nil {
		s.containers = parseLogContainers(output.Text)
	}
	return err
}

// logArchive is a file of a removed container that Sentinel keeps (ContainerLogArchive).
type logArchive struct {
	server              *logServer
	file, container, id string
	modified            int64
}

func (a *logArchive) value() string { return a.server.UUID + "/" + a.file }

const archiveDirectory = "/data/coolify/sentinel/container-logs/"

var (
	archiveFile  = apiwrite.Regex(`/^([A-Za-z0-9][A-Za-z0-9_.-]*)\.([0-9a-f]{12})\.log$/`)
	archiveOwner = apiwrite.Regex(`/^[A-Za-z0-9][A-Za-z0-9_-]*$/`)
)

func (p *Page) archivesOn(s *logServer, existing []logContainer) []*logArchive {
	if !archiveOwner.Match(p.Record.UUID()) || !s.Functional() || s.IsSwarm() {
		return nil
	}
	output, err := p.Unit.Remote.Run(p.Unit.Ctx, s.Server.Server, []string{"find " + remote.Quote(archiveDirectory+p.Record.UUID()) + " -maxdepth 1 -type f -name '*.log' -printf '%T@ %f\\n' 2>/dev/null || true"}, remote.Opts{IgnoreErrors: true})
	if err != nil {
		return nil
	}
	var out []*logArchive
	for line := range strings.SplitSeq(output.Text, "\n") {
		stamp, file, ok := strings.Cut(phpvalue.Trim(line), " ")
		modified, err := strconv.ParseFloat(stamp, 64)
		if !ok || err != nil || math.IsInf(modified, 0) || math.IsNaN(modified) || !archiveFile.Match(file) {
			continue
		}
		name := strings.TrimSuffix(file, ".log")
		id := name[len(name)-12:]
		if slices.ContainsFunc(existing, func(c logContainer) bool { return c.id != "" && c.id[:min(12, len(c.id))] == id }) {
			continue
		}
		out = append(out, &logArchive{s, file, name[:len(name)-13], id, int64(modified)})
	}
	newestFirst(out)
	return out
}

func newestFirst(archives []*logArchive) {
	slices.SortStableFunc(archives, func(a, b *logArchive) int { return cmp.Compare(b.modified, a.modified) })
}

// logTargets is ResourceLogsController::targets().
func logTargets(p *Page) (*webauth.Response, error) {
	in := p.Form()
	if err := invalid(in.Validate(nil, apiwrite.F("deployment", "nullable|string|max:255"), apiwrite.F("service", "nullable|string|max:255"), apiwrite.F("archive", "nullable|string|max:512"))); err != nil {
		return nil, err
	}
	servers, err := p.logServers()
	if err != nil {
		return nil, err
	}
	if len(servers) == 0 {
		return nil, errNoLogServer
	}
	servers = slices.DeleteFunc(servers, func(s *logServer) bool { return !s.Functional() })
	var (
		archives   []*logArchive
		firstError any
		total      int
		notices    = []inertia.Props{}
		off        = []inertia.Props{}
	)
	for _, s := range servers {
		if err := p.list(s); err != nil {
			if firstError == nil {
				firstError = err.Error()
			}
			notices = append(notices, inertia.P("type", "error", "server", s.Name, "message", err.Error()))
		}
		total += len(s.containers)
		archives = append(archives, p.archivesOn(s, s.containers)...)
		if s.SentinelEnabled() && !s.archives {
			update, err := p.updatesServer(s.ID)
			if err != nil {
				return nil, err
			}
			if update {
				off = append(off, inertia.P("name", s.Name, "url", p.Path("server.sentinel", "server_uuid", s.UUID)))
			}
		}
	}
	newestFirst(archives)
	deployment := "0"
	if in.Has("deployment") {
		deployment = in.Text("deployment")
	}
	targets, sources := selectLogs(servers, deployment, in.Text("service"), p.Type == "application")
	server, options, archive := any(nil), []inertia.Props{}, any(nil)
	if len(sources) > 0 {
		server = inertia.P("uuid", sources[0].server.UUID, "timezone", sources[0].server.timezone)
		options = append(options, inertia.P("value", "", "label", "Current containers"))
	}
	for _, a := range archives {
		options = append(options, inertia.P("value", a.value(), "label", a.container, "description", "Removed. Last log "+phptime.Ago(time.Unix(a.modified, 0), p.Unit.Now())+"."))
	}
	chosen := slices.IndexFunc(archives, func(a *logArchive) bool { return a.value() == in.Text("archive") })
	if chosen < 0 && len(sources) == 0 && len(archives) > 0 {
		chosen = 0
	}
	if chosen >= 0 {
		a := archives[chosen]
		archive = inertia.P("value", a.value(), "container", a.container, "serverName", a.server.Name, "timezone", a.server.timezone)
	}
	return p.JSON(http.StatusOK, inertia.P(
		"hasServers", len(servers) > 0,
		"hasFunctionalServers", len(servers) > 0,
		"totalContainers", total,
		"serverNotices", notices,
		"firstError", firstError,
		"targets", targets,
		"server", server,
		"hasArchives", len(archives) > 0,
		"archiveOptions", options,
		"archive", archive,
		"archiveOffServers", off))
}

// logReader answers one read of the viewer. Logs can hold secrets, so it needs the right to change the resource.
type logReader struct {
	*Page
	in      apiwrite.Input
	lines   int64
	servers []*logServer
}

func readLogs(fn func(*logReader) (*webauth.Response, error)) webauth.Handler {
	return openLayout(func(p *Page) (*webauth.Response, error) {
		if !p.CanIgnoringFile() {
			return nil, &webauth.Abort{Status: http.StatusForbidden}
		}
		servers, err := p.logServers()
		if err != nil {
			return nil, err
		}
		in := p.Form()
		return fn(&logReader{Page: p, in: in, lines: logLines(in), servers: servers})
	})
}

// logLines is the lines input of a log viewer. -1 means all lines.
func logLines(in apiwrite.Input) int64 {
	lines := apiwrite.Int(integerInput(in.Get("lines")))
	if lines == -1 {
		return lines
	}
	if lines <= 0 {
		lines = 1000
	}
	return min(lines, containerlogs.MaxViewerLines)
}

// integerInput is filter_var($value, FILTER_VALIDATE_INT), or 0.
func integerInput(value any) any {
	switch value := value.(type) {
	case int64:
		return value
	case float64:
		if value == math.Trunc(value) && math.Abs(value) < 1<<53 {
			return int64(value)
		}
	case bool:
		if value {
			return int64(1)
		}
	case string:
		text := phpvalue.Trim(value)
		if number, err := strconv.ParseInt(text, 10, 64); err == nil && apiwrite.Regex(`/\A[+-]?(0|[1-9][0-9]*)\z/`).Match(text) {
			return number
		}
	}
	return int64(0)
}

func (l *logReader) validate(fields ...apiwrite.FieldRules) error {
	return invalid(l.in.Validate(nil, fields...))
}

// team is the server of the resource with the uuid in the team of the resource, or nil.
func (l *logReader) team(uuid string) *logServer {
	for _, s := range l.servers {
		if s.UUID == uuid && s.TeamID == l.TeamID {
			return s
		}
	}
	return nil
}

func (l *logReader) lists(s *logServer, container string) bool {
	if err := l.list(s); err != nil {
		return false
	}
	return slices.ContainsFunc(s.containers, func(c logContainer) bool {
		name := strings.TrimLeft(c.name, "/")
		return apiwrite.Bool(name) && name == container
	})
}

// denied is the text that the viewer shows instead of logs.
type denied string

func (d denied) Error() string { return string(d) }

// logRead is a checked request: an archive file, one container, or the containers of a merged stream.
type logRead struct {
	server  *logServer
	archive string
	name    string
	sources []logSource
	merged  bool
}

// target checks what the request wants to read. It gives a denied error for the text of the viewer.
func (l *logReader) target() (*logRead, error) {
	if l.in.Filled("archive") {
		return l.archiveTarget()
	}
	if err := l.validate(apiwrite.F("sources", "nullable|array"), apiwrite.F("sources.*", "array"), apiwrite.F("sources.*.server", "nullable|string"),
		apiwrite.F("sources.*.container", "nullable|string"), apiwrite.F("sources.*.label", "nullable|string")); err != nil {
		return nil, err
	}
	var sources []any
	switch list := l.in.Get("sources").(type) {
	case []any:
		sources = list
	case *apiwrite.Map:
		for _, key := range list.Keys() {
			sources = append(sources, list.Get(key))
		}
	}
	if len(sources) > 1 {
		return l.mergedTarget(sources)
	}
	if err := l.validate(apiwrite.F("server", "nullable|string"), apiwrite.F("container", "nullable|string")); err != nil {
		return nil, err
	}
	s, container := l.team(l.in.Text("server")), l.in.Text("container")
	switch {
	case s == nil:
		return nil, denied("Unauthorized.")
	case !s.Functional() || container == "":
		return nil, denied("")
	case !containerName.Match(container):
		return nil, denied("Invalid container name.")
	case !l.lists(s, container):
		return nil, denied("Unauthorized.")
	}
	return &logRead{server: s, name: container}, nil
}

func (l *logReader) archiveTarget() (*logRead, error) {
	if err := l.validate(apiwrite.F("archive", "nullable|string|max:512")); err != nil {
		return nil, err
	}
	uuid, file, _ := strings.Cut(l.in.Text("archive"), "/")
	s := l.team(uuid)
	if s == nil || !s.Functional() || !archiveFile.Match(file) ||
		!slices.ContainsFunc(l.archivesOn(s, nil), func(a *logArchive) bool { return a.file == file }) {
		return nil, denied("Unauthorized.")
	}
	return &logRead{server: s, archive: file, name: file}, nil
}

// maxLogSources limits the containers of one merged stream, because each one is a command on a server and up to a whole download in
// the memory. PHP has only its memory limit.
const maxLogSources = 100

func (l *logReader) mergedTarget(sources []any) (*logRead, error) {
	if len(sources) > maxLogSources {
		return nil, denied("Too many containers.")
	}
	read, labels := &logRead{merged: true}, map[string]bool{}
	for _, item := range sources {
		field := func(name string) string {
			source, _ := item.(*apiwrite.Map)
			if source == nil {
				return ""
			}
			return apiwrite.String(source.Get(name))
		}
		label, container := field("label"), field("container")
		s := l.team(field("server"))
		if label == "" || strings.ContainsAny(label, "\t\n") || labels[label] || s == nil || !containerName.Match(container) {
			return nil, denied("Unauthorized.")
		}
		if s.Functional() {
			labels[label] = true
			read.sources = append(read.sources, logSource{s, container, label})
		}
	}
	for _, source := range read.sources {
		if !l.lists(source.server, source.container) {
			return nil, denied("Unauthorized.")
		}
	}
	return read, nil
}

func (l *logReader) read() (*webauth.Response, error) {
	answer := func(logs string) (*webauth.Response, error) {
		return l.JSON(http.StatusOK, inertia.P("logs", logs, "lines", l.lines))
	}
	target, err := l.target()
	if text, ok := err.(denied); ok {
		return answer(string(text))
	}
	if err != nil {
		return nil, err
	}
	since, tail := l.in.Get("since"), "-n "+containerlogs.Tail(l.lines)+" -t"
	var logs string
	switch {
	case target.merged:
		stamps, _ := since.(*apiwrite.Map)
		logs, err = l.merge(target.sources, stamps, tail, containerlogs.MaxDisplay, false, true)
	case target.archive != "":
		switch since.(type) {
		case string, []any, *apiwrite.Map:
			tail = "--since"
		}
		logs, err = l.readArchive(target, tail, containerlogs.MaxDisplay, true)
	default:
		if text, ok := since.(string); ok {
			if flags, ok := containerlogs.SinceFlags(text); ok {
				tail = flags
			}
		}
		logs, err = l.view(target.server, target.name, tail, containerlogs.MaxDisplay, true)
	}
	if err != nil {
		return nil, err
	}
	return answer(logs)
}

func (l *logReader) view(s *logServer, container, flags string, limit int, timestamps bool) (string, error) {
	return containerlogs.View(l.Unit.Ctx, l.Unit.Remote, s.Server.Server, s.IsSwarm(), container, flags, limit, timestamps)
}

// readArchive is ContainerLogArchive::serverReadCommand(). A removed container gets no new lines, so --since reads nothing.
func (l *logReader) readArchive(target *logRead, flags string, limit int, timestamps bool) (string, error) {
	command := "true"
	if !strings.Contains(flags, "--since") {
		path := archiveDirectory + l.Record.UUID() + "/" + target.archive
		command = "cat " + remote.Quote(path+".1") + " " + remote.Quote(path) + " 2>/dev/null"
		if count, ok := strings.CutPrefix(phpvalue.Trim(flags), "-n "); ok {
			if count, _, _ = strings.Cut(count, " "); count != "all" {
				command += " | tail -n " + count
			}
		}
		if !strings.Contains(flags, "-t") {
			command += " | cut -d ' ' -f 2-"
		}
	}
	return containerlogs.ViewCommand(l.Unit.Ctx, l.Unit.Remote, target.server.Server.Server, command, limit, timestamps)
}

// export is copy() and download(): the logs without secrets, unless an admin of the team turns that off.
func (l *logReader) export(download bool) (*webauth.Response, error) {
	answer := func(logs string) (*webauth.Response, error) {
		return l.JSON(http.StatusOK, inertia.P("logs", logs))
	}
	target, err := l.target()
	if _, ok := err.(denied); ok {
		return answer("")
	}
	if err != nil {
		return nil, err
	}
	timestamps, limit, flags := l.in.Boolean("timestamps", true), containerlogs.MaxDisplay, "-n "+containerlogs.Tail(l.lines)
	if download {
		limit, flags = containerlogs.MaxDownload, ""
	}
	if timestamps {
		flags += " -t"
	}
	var (
		logs  string
		names = []string{target.name}
	)
	switch {
	case target.merged:
		if flags = "-n " + containerlogs.Tail(l.lines) + " -t"; download {
			flags = "-t"
		}
		if logs, err = l.merge(target.sources, nil, flags, limit, download, timestamps); err == nil {
			names = []string{}
			for _, source := range target.sources {
				names = append(names, source.container)
			}
			if primary, ok := l.in.Get("container").(string); ok {
				names = append(names, primary)
			}
		}
	case target.archive != "":
		logs, err = l.readArchive(target, flags, limit, timestamps)
	default:
		logs, err = l.view(target.server, target.name, flags, limit, timestamps)
	}
	if err != nil {
		return nil, err
	}
	if err := l.validate(apiwrite.F("hide_secrets", "nullable|boolean")); err != nil {
		return nil, err
	}
	logs, err = l.exportText(l.in, logs, l.Type == "application" && slices.ContainsFunc(names, func(name string) bool { return strings.Contains(name, "-pr-") }))
	if err != nil {
		return nil, err
	}
	return answer(logs)
}

// exportText is ReadContainerLogs::exportText(): without secrets, unless an admin of the team turns that off.
func (p *Page) exportText(in apiwrite.Input, logs string, preview bool) (string, error) {
	if member := p.User.TeamByID(p.TeamID); !in.Boolean("hide_secrets", true) && member != nil && member.Admin() {
		return logs, nil
	}
	owner, err := redaction.Load(p.Unit.Ctx, p.Unit.Tx, p.Record.Model.Class, p.Record.ID())
	if err != nil {
		return "", err
	}
	options := redaction.LogOptions{Preview: preview}
	if options.Remote, err = owner.Resolver(p.Unit); err != nil {
		return "", err
	}
	secrets, err := owner.LogSecretsWith(options)
	if err != nil {
		return "", err
	}
	return secrets.Redact(logs), nil
}

type logRow struct{ stamp, label, text string }

type logRows []logRow

// first sorts the rows and keeps those that begin in the first bytes of the merged text. left tells whether there are more.
func (rows logRows) first(bytes int) (kept logRows, left bool) {
	slices.SortStableFunc(rows, func(a, b logRow) int {
		return cmp.Or(phpvalue.Compare(a.stamp, b.stamp), strings.Compare(a.label, b.label))
	})
	size := 0
	for i, row := range rows {
		if size > bytes {
			return slices.Clone(rows[:i]), true
		}
		size += len(row.text) + 1
	}
	return rows, false
}

// merge is ReadMergedContainerLogs::run(): one stream in the order of the timestamps, each line with the label of its source.
func (l *logReader) merge(sources []logSource, since *apiwrite.Map, flags string, limit int, export, timestamps bool) (string, error) {
	var rows logRows
	separator := "\t"
	if export {
		separator = " | "
	}
	note := "\n\n[... Output truncated at " + strconv.Itoa(limit/1024/1024) + "MB limit ...]"
	cut := false
	for _, source := range sources {
		options := flags
		if since != nil {
			if text, ok := since.Get(source.label).(string); ok {
				if after, ok := containerlogs.SinceFlags(text); ok {
					options = after
				}
			}
		}
		text, err := l.view(source.server, source.container, options, limit, false)
		if err != nil {
			return "", err
		}
		text, long := strings.CutSuffix(text, note)
		cut = cut || long
		for line := range strings.SplitSeq(text, "\n") {
			if phpvalue.Trim(line) != "" {
				stamp, rest, ok := strings.Cut(line, " ")
				if !timestamps && ok {
					if _, valid := containerlogs.SinceFlags(stamp); valid {
						line = rest
					}
				}
				rows = append(rows, logRow{strings.Clone(stamp), source.label, source.label + separator + line})
			}
		}
		// The answer has only the first lines, so the others do not have to stay in the memory for the next containers.
		var left bool
		rows, left = rows.first(limit)
		cut = cut || left
	}
	lines := make([]string, len(rows))
	for i, row := range rows {
		lines[i] = row.text
	}
	merged := strings.Join(lines, "\n")
	if len(merged) > limit {
		end := limit
		for end > 0 && merged[end]&0xC0 == 0x80 {
			end--
		}
		merged, cut = strings.TrimRight(merged[:end], "\n"), true
	}
	if cut && merged != "" {
		merged += note
	}
	return merged, nil
}
