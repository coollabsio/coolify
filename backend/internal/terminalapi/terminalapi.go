// Package terminalapi ports the trait HandlesTerminalApi, which runs the
// commands of POST /servers/{uuid}/exec and POST /applications/{uuid}/exec.
package terminalapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/remote"
	"app/models"
)

const (
	// DefaultTimeout is the time in seconds of a command without the field timeout.
	DefaultTimeout = 10

	serverRateLimit = 60 // Commands in a minute, for each server.
	serverSlots     = 3
	timeoutGrace    = 5
	outputLimit     = 65536
)

// Disabled is isTerminalDisabledOn(). transferred tells whether another instance manages the server.
func Disabled(settings *models.ServerSetting, transferred bool) bool {
	return !settings.IsTerminalEnabled || settings.ForceDisabled || transferred
}

func tooMany(message string, wait int64) *apiwrite.Response {
	return &apiwrite.Response{
		Status: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {fmt.Sprint(wait)}},
		Body: apiwrite.M("message", message, "retry_after", wait),
	}
}

// RateLimit is enforceTerminalServerRateLimit(). The response is nil below the limit.
func RateLimit(c *apiwrite.Call, serverUUID string) (*apiwrite.Response, error) {
	cache, err := c.Cache()
	if err != nil {
		return nil, err
	}
	key := fmt.Sprintf("terminal-api-exec:server:%d:%s", c.P.TeamID, serverUUID)
	now := c.Now().Unix()
	if _, err := cache.Add(c.Ctx, key+":timer", fmt.Sprint(now+60), time.Minute); err != nil {
		return nil, err
	}
	if _, err := cache.Add(c.Ctx, key, "0", time.Minute); err != nil {
		return nil, err
	}
	// Count first, so parallel requests cannot all pass the check.
	hits, err := c.Effects.Redis.Incr(c.Ctx, c.Effects.Prefix+key).Result()
	if err != nil || hits <= serverRateLimit {
		return nil, err
	}
	until, _, err := cache.Get(c.Ctx, key+":timer")
	if err != nil {
		return nil, err
	}
	wait := max(0, apiwrite.Int(until)-now)
	return tooMany(fmt.Sprintf("Too many terminal commands for this server. Please retry in %d seconds.", wait), wait), nil
}

// WithRemoteTimeout is withRemoteTimeout(): the target stops the command itself,
// because the local limit stops only the SSH client. shell is a shell expression.
func WithRemoteTimeout(command string, timeout int64, shell string) string {
	script := fmt.Sprintf(`s=%s; if timeout 1 true >/dev/null 2>&1; then timeout %d "$s" -c "$1"; r=$?; `, shell, timeout) +
		`if [ "$r" = 143 ] && ! timeout --version >/dev/null 2>&1; then r=124; fi; exit "$r"; fi; ` +
		`exec "$s" -c "$1"`
	return "sh -c " + remote.Quote(script) + " sh " + remote.Quote(command)
}

// InSlot is runInTerminalServerSlot(): it runs fn in one of the slots of the
// server. The response is a 429 when every slot is taken. The rows are saved
// before, and a client that disconnects does not stop fn, so that a command
// always gets its audit event.
func InSlot(c *apiwrite.Call, serverUUID string, timeout int64, fn func() error) (*apiwrite.Response, error) {
	cache, err := c.Cache()
	if err != nil {
		return nil, err
	}
	seconds := time.Duration(timeout+timeoutGrace) * time.Second
	c.SlowReply(seconds + 30*time.Second)
	if err := c.Detach(); err != nil {
		return nil, err
	}
	for slot := 1; slot <= serverSlots; slot++ {
		key := fmt.Sprintf("terminal-api-exec:concurrent:team:%d:server:%s:%d", c.P.TeamID, serverUUID, slot)
		release, ok, err := cache.Lock(c.Ctx, key, seconds+time.Second)
		if err != nil {
			return nil, err
		}
		if ok {
			defer release()
			return nil, fn()
		}
	}
	return tooMany("Too many terminal commands are already running on this server. Please retry shortly.", 1), nil
}

// Run is runConcurrentTerminalProcess(): it runs the command in a slot.
func Run(c *apiwrite.Call, server *remote.Server, command string, timeout int64) (result remote.Result, busy *apiwrite.Response, err error) {
	busy, err = InSlot(c, server.UUID, timeout, func() (err error) {
		result, err = c.Remote.Terminal(c.Ctx, server, command, int(timeout)+timeoutGrace, outputLimit+1)
		return err
	})
	return result, busy, err
}

// Reply is the response for a finished command. err is the error of Run. code is
// the exit code for the audit event.
func Reply(result remote.Result, err error, timeout int64) (response *apiwrite.Response, code int, failed error) {
	stdout, stderr := format(result.Stdout), format(result.Stderr)
	switch {
	case errors.Is(err, remote.ErrTimedOut):
		result.Code, stdout, stderr = 124, "", fmt.Sprintf("Command timed out after %d seconds.", timeout)
	case err != nil:
		return nil, 0, err
	}
	response, err = apiwrite.JSON(200, apiwrite.M("exit_code", result.Code, "stdout", stdout, "stderr", stderr))
	return response, result.Code, err
}

// format is formatTerminalCommandOutput().
func format(output string) string {
	output = strings.TrimRight(remote.SanitizeUTF8(output), "\r\n")
	if len(output) <= outputLimit {
		return output
	}
	marker := fmt.Sprintf("\n[... Output truncated at %d bytes ...]", outputLimit)
	end := outputLimit - len(marker)
	for !utf8.RuneStart(output[end]) {
		end--
	}
	return output[:end] + marker
}
