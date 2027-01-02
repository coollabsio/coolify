package containerlogs

import (
	"context"

	"app/internal/remote"
	"app/internal/serverstate"
)

// Raw is getContainerLogs(). Its text still has the secrets: redact it before a reply.
func Raw(ctx context.Context, runner *remote.Runner, server *serverstate.Server, container string, o Options) (string, error) {
	output, err := runner.Run(ctx, server.Server, []string{o.command(server.IsSwarm(), container)}, remote.Opts{Timeout: timeout})
	if err != nil {
		return "", err
	}
	return ansiColor.ReplaceAllString(output.Text, ""), nil
}

// Bound reports whether value is a since or until bound for docker logs.
func Bound(value string) bool { return timeBound.MatchString(value) }
