package remote

import (
	"context"
	"strings"
	"time"
)

// RunOnce runs the commands one time and returns the exit code and stderr, for a caller that decides itself
// what a failure means. It does not try again. timeout limits only the local process.
func (r *Runner) RunOnce(ctx context.Context, s *Server, commands []string, timeout time.Duration, disableMultiplexing bool) (Result, error) {
	if s.IsNonRoot() {
		commands = SudoLines(commands, s.User)
	}
	argv, err := r.sshArgv(ctx, s, batchShell, disableMultiplexing, r.config.CommandTimeout)
	if err != nil {
		return Result{}, err
	}
	input := strings.Join(commands, "\n") + "\n"
	return r.execute(ctx, argv, &input, int(timeout/time.Second), nil, nil)
}

// MuxSocket is the control socket of the shared connection of a server.
func MuxSocket(s *Server) string { return muxSocket(s) }
