package servers

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/live"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/sentinelreport"
	"app/internal/serverstate"
)

func init() {
	live.Register("PullSentinelReportJob", pullReport, live.Options{Tries: 1, Timeout: 30 * time.Second, Overlap: oneAtATime("sentinel-pull-", 30*time.Second)})
}

const pullURL = "http://localhost:8888/api/push-payload"

// pullReport reads the report of a Sentinel that does not push, over SSH.
func pullReport(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	env, server, err := load(ctx, d, raw)
	if err != nil || !env.Functional(server) {
		return err
	}
	problem := func(text string) error { return sentinelreport.RememberProblem(ctx, env, server.ID, text) }
	status, body, err := fetchReport(ctx, env, server)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return problem("Coolify could not read the Sentinel report over SSH: " + phpvalue.Shorten(strings.TrimSpace(err.Error()), 200))
	}
	if status == 404 {
		return problem("Sentinel is too old for pull mode. Update Sentinel.")
	}
	decoded, _ := apiwrite.Decode([]byte(body))
	reply, _ := decoded.(*apiwrite.Map)
	if status != 200 {
		reason, isText := reply.Get("error").(string)
		if !isText {
			reason = "HTTP " + strconv.Itoa(status)
		}
		return problem("Sentinel refused the pull request: " + phpvalue.Shorten(reason, 200))
	}
	var report *apiwrite.Map
	switch payload := reply.Get("payload").(type) {
	case *apiwrite.Map:
		report = payload
	case []any: // A list has no containers key, so it fails the check for it.
		report = apiwrite.M()
	default:
		return problem("Sentinel returned a report that is not valid JSON.")
	}
	version, _ := reply.Get("version").(string)
	err = sentinelreport.Process(ctx, env, server, report, version)
	if errors.Is(err, sentinelreport.ErrNoContainers) {
		return problem("Sentinel returned a report without a containers list.")
	}
	return err
}

// fetchReport gives the token to curl on stdin, so it is not a process argument on the server.
func fetchReport(ctx context.Context, env *serverstate.Env, server *serverstate.Server) (status int, body string, err error) {
	token, err := env.SentinelToken(ctx, server)
	if err != nil {
		return 0, "", err
	}
	curl := `curl -sS --connect-timeout 3 --max-time 10 -w '\n%{http_code}' -H @- "` + pullURL + `" <<'COOLIFY_SENTINEL_AUTH'` +
		"\nAuthorization: Bearer " + token + "\nCOOLIFY_SENTINEL_AUTH"
	out, err := env.Remote.Run(ctx, server.Server, []string{"docker exec -i coolify-sentinel sh -s <<'COOLIFY_SENTINEL_SCRIPT'\n" + curl + "\nCOOLIFY_SENTINEL_SCRIPT"},
		remote.Opts{Timeout: 20 * time.Second, MaxAttempts: 1})
	if err != nil {
		return 0, "", err
	}
	code := out.Text
	if i := strings.LastIndexByte(code, '\n'); i >= 0 {
		body, code = code[:i], code[i+1:]
	}
	return int(apiwrite.Int(code)), body, nil
}
