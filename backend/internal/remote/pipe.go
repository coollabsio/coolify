package remote

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// ErrPipeStopped tells that Pipe ended before the command: it was idle too long, sent too much, or the reader went away.
var ErrPipeStopped = errors.New("the stream was stopped")

// PipeOpts limits Pipe. A zero value means no limit.
type PipeOpts struct {
	// Script sends the command on stdin to a remote shell, as Run does. Else ssh runs it as its remote command.
	Script bool
	// Unlimited is commandTimeout: 0. Else the limit of SSH_COMMAND_TIMEOUT applies to the whole stream.
	Unlimited bool
	Idle      time.Duration
	MaxBytes  int64
}

// Pipe copies the output of a command to w while it runs, without keeping it. It adds no sudo and does not retry.
func (r *Runner) Pipe(ctx context.Context, s *Server, command string, w io.Writer, o PipeOpts) (sent int64, result Result, err error) {
	timeout, remote := r.config.CommandTimeout, command
	if o.Unlimited {
		timeout = 0
	}
	if o.Script {
		remote = batchShell
	}
	argv, err := r.sshArgv(ctx, s, remote, false, timeout)
	if err != nil {
		return 0, result, err
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = jobEnvironment(ctx)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
	if o.Script {
		cmd.Stdin = strings.NewReader(command + "\n")
	}
	stderr := &limitedText{limit: 64 << 10}
	cmd.Stderr = stderr
	// A pipe of our own: a multiplexing master must not keep Wait open, and a deadline ends an idle read.
	reader, writer, err := os.Pipe()
	if err != nil {
		return 0, result, err
	}
	defer reader.Close()
	cmd.Stdout = writer
	if err := cmd.Start(); err != nil {
		writer.Close()
		return 0, result, err
	}
	writer.Close()
	stop := func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	defer context.AfterFunc(ctx, func() { stop(); _ = reader.SetReadDeadline(time.Now()) })()

	buffer := make([]byte, 64<<10)
	for err == nil {
		if o.Idle > 0 && ctx.Err() == nil {
			_ = reader.SetReadDeadline(time.Now().Add(o.Idle))
		}
		n, failed := reader.Read(buffer)
		if n > 0 {
			sent += int64(n)
			if o.MaxBytes > 0 && sent > o.MaxBytes {
				err = ErrPipeStopped
				break
			}
			if _, writeErr := w.Write(buffer[:n]); writeErr != nil {
				err = ErrPipeStopped
				break
			}
		}
		if errors.Is(failed, io.EOF) {
			break
		}
		if failed != nil {
			err = ErrPipeStopped
		}
	}
	if err != nil {
		stop()
		time.AfterFunc(5*time.Second, func() { _ = cmd.Process.Kill() })
	}
	_ = cmd.Wait()
	result = Result{Stderr: stderr.String(), Code: cmd.ProcessState.ExitCode()}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return sent, result, err
}

// limitedText keeps the start of a text.
type limitedText struct {
	strings.Builder
	limit int
}

func (t *limitedText) Write(p []byte) (int, error) {
	t.Builder.Write(p[:min(len(p), max(0, t.limit-t.Len()))])
	return len(p), nil
}
