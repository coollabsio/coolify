package remote

import (
	"context"
	"errors"
)

// ErrTimedOut is ProcessTimedOutException.
var ErrTimedOut = errors.New("the process timed out")

// Terminal runs one command of the terminal API: once, on its own connection, without sudo, and as the SSH
// user. seconds limits the local process. keep limits the bytes of each output stream.
func (r *Runner) Terminal(ctx context.Context, s *Server, command string, seconds, keep int) (Result, error) {
	// The ssh limit ends after the process limit, because some versions of timeout return 255 for a stopped client.
	argv, err := r.sshArgv(ctx, s, batchShell, true, seconds+1)
	if err != nil {
		return Result{}, err
	}
	input := command + "\n"
	result, err := executeKeeping(ctx, keep, argv, &input, seconds, nil, nil)
	if _, ok := errors.AsType[timeoutError](err); ok {
		return result, ErrTimedOut
	}
	return result, err
}
