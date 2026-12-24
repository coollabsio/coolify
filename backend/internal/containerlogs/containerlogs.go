// Package containerlogs reads the logs of a container for the log routes of
// applications, databases and services: getContainerLogs() with
// sanitizeLogsForExport().
package containerlogs

import (
	"context"
	"database/sql"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/redaction"
	"app/internal/remote"
	"app/internal/serverstate"
)

const timeout = 45 * time.Second // DOCKER_LOGS_LOCAL_TIMEOUT

// Options are the query fields of every log route.
type Options struct {
	Lines, Since, Until string
	Timestamps          bool
}

const (
	timestampBound = `\d{4}-\d{2}-\d{2}(T\d{2}:\d{2}(:\d{2}(\.\d{1,9})?)?(Z|[+-]\d{2}:\d{2})?)?`
	unixBound      = `\d{1,10}(\.\d{1,9})?`
	durationBound  = `(\d{1,6}(\.\d{1,6})?(ns|us|ms|s|m|h)){1,6}`
)

var (
	timeBound = regexp.MustCompile(`\A(` + timestampBound + `|` + unixBound + `|` + durationBound + `)\z`)
	ansiColor = regexp.MustCompile(`\x1b\[[A-Za-z0-9];?[0-9]*m?`)
	integer   = regexp.MustCompile(`\A[+-]?(0|[1-9][0-9]*)\z`)
)

// Query is $request->query(). TrimStrings trims it, and an empty text is null.
func Query(c *apiwrite.Call, key string) string {
	// PHP keeps a semicolon in a value, and Go drops the field.
	values, _ := url.ParseQuery(strings.ReplaceAll(c.R.URL.RawQuery, ";", "%3B"))
	if access.BridgeOf(c.Ctx) != nil {
		return values.Get(key) // The middleware runs once, for the /mcp request.
	}
	return apiwrite.Trim(values.Get(key))
}

// Parse reads the options of a request. Its error is the 422 reply.
func Parse(c *apiwrite.Call) (o Options, err error) {
	errs := apiwrite.NewErrors()
	for _, field := range []string{"since", "until"} {
		if value := Query(c, field); value != "" && !timeBound.MatchString(value) {
			errs.Add(field, field+" must be a timestamp such as 2026-12-17T19:15:00Z, a Unix timestamp, or a duration before now such as 2h or 1h30m.")
		}
	}
	if errs.Any() {
		return o, apiwrite.Invalid(errs)
	}
	o.Since, o.Until, o.Lines = Query(c, "since"), Query(c, "until"), lines(Query(c, "lines"))
	switch strings.ToLower(Query(c, "show_timestamps")) {
	case "1", "true", "on", "yes":
		o.Timestamps = true
	}
	return o, nil
}

// lines is normalizeLogLines().
func lines(value string) string {
	if value == "all" {
		return value
	}
	number, err := strconv.ParseInt(value, 10, 64)
	switch {
	case !integer.MatchString(value) || err != nil || number < -1:
		return "100"
	case number == -1:
		return "all"
	}
	return strconv.FormatInt(min(number, 10000), 10)
}

// command is buildContainerLogsCommand(). docker logs takes the last lines of the
// whole log before it applies --until, so tail does it then.
func (o Options) command(swarm bool, container string) string {
	command := "docker logs"
	if swarm {
		command = "docker service logs"
	}
	if o.Until == "" {
		command += " -n " + o.Lines
	}
	if o.Timestamps {
		command += " --timestamps"
	}
	if o.Since != "" {
		command += " --since " + remote.Quote(o.Since)
	}
	if o.Until != "" {
		command += " --until " + remote.Quote(o.Until)
	}
	command = "timeout -k 5s 30s " + command + " " + remote.Quote(container) + " 2>&1"
	if o.Until != "" && o.Lines != "all" {
		command += " | tail -n " + o.Lines
	}
	return command
}

// Read gives the logs without the secrets of the resource. When its secrets
// cannot be read, for example because they are in a secret manager, it gives an
// error and no logs. Commit the transaction before, because it runs SSH.
func Read(ctx context.Context, db *sql.DB, runner *remote.Runner, server *serverstate.Server, container string, o Options, resource *apiwrite.Record, preview bool) (string, error) {
	output, err := runner.Run(ctx, server.Server, []string{o.command(server.IsSwarm(), container)}, remote.Opts{Timeout: timeout})
	if err != nil {
		return "", err
	}
	owner, err := redaction.Load(ctx, db, resource.Model.Class, resource.ID())
	if err != nil {
		return "", err
	}
	secrets, err := owner.LogSecretsWith(redaction.LogOptions{Preview: preview})
	if err != nil {
		return "", err
	}
	return secrets.Redact(ansiColor.ReplaceAllString(output.Text, "")), nil
}
