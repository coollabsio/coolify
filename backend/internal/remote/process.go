package remote

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

type timeoutError struct{ seconds int }

func (e timeoutError) Error() string {
	return fmt.Sprintf("The command on the server timed out after %d seconds.", e.seconds)
}

type streamWriter struct {
	lock   *sync.Mutex
	buffer bytes.Buffer
	keep   int // The number of bytes to keep. 0 keeps all.
	report func(chunk string)
}

func (w *streamWriter) Write(chunk []byte) (int, error) {
	w.lock.Lock()
	defer w.lock.Unlock()
	kept := chunk
	if w.keep > 0 {
		kept = chunk[:min(len(chunk), max(0, w.keep-w.buffer.Len()))]
	}
	w.buffer.Write(kept)
	if w.report != nil {
		w.report(string(chunk))
	}
	return len(chunk), nil
}

// execute runs one local process without a shell. A timeout of 0 means no limit. The timeout error has
// no command line, and its code 124 marks it as a failure that must not run the command again.
func (r *Runner) execute(ctx context.Context, argv []string, input *string, seconds int, onOutput func(stream, chunk string), onStart func(pid int)) (Result, error) {
	result, err := execute(ctx, argv, input, seconds, onOutput, onStart)
	if timeout, ok := errors.AsType[timeoutError](err); ok {
		return result, &Error{timeout.Error(), 124}
	}
	return result, err
}

func execute(parent context.Context, argv []string, input *string, seconds int, onOutput func(stream, chunk string), onStart func(pid int)) (Result, error) {
	return executeKeeping(parent, 0, argv, input, seconds, onOutput, onStart)
}

func executeKeeping(parent context.Context, keep int, argv []string, input *string, seconds int, onOutput func(stream, chunk string), onStart func(pid int)) (Result, error) {
	ctx, cancel := parent, context.CancelFunc(func() {})
	if seconds > 0 {
		ctx, cancel = context.WithTimeout(parent, time.Duration(seconds)*time.Second)
	}
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	// The process group holds `timeout` and its ssh. A multiplexing master leaves the group and stays.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) != nil {
			return os.ErrProcessDone
		}
		return nil
	}
	cmd.WaitDelay = 2 * time.Second
	if input != nil {
		cmd.Stdin = strings.NewReader(*input)
	}
	var lock sync.Mutex
	stdout, stderr := &streamWriter{lock: &lock, keep: keep}, &streamWriter{lock: &lock, keep: keep}
	if onOutput != nil {
		stdout.report = func(chunk string) { onOutput(Stdout, chunk) }
		stderr.report = func(chunk string) { onOutput(Stderr, chunk) }
	}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := cmd.Start()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return Result{Stderr: "sh: 1: " + argv[0] + ": not found", Code: 127}, nil
		}
		return Result{}, fmt.Errorf("start %s: %w", argv[0], err)
	}
	if onStart != nil {
		onStart(cmd.Process.Pid)
	}
	err = cmd.Wait()
	lock.Lock()
	defer lock.Unlock()
	result := Result{Stdout: stdout.buffer.String(), Stderr: stderr.buffer.String(), Code: cmd.ProcessState.ExitCode()}
	switch {
	case parent.Err() != nil:
		return result, parent.Err()
	case ctx.Err() != nil && !cmd.ProcessState.Success():
		return result, timeoutError{seconds}
	}
	if status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return result, &Error{Message: fmt.Sprintf(`The process has been signaled with signal "%d".`, status.Signal())}
	}
	// An ssh master in the background can keep a pipe open. The command itself is done.
	if _, ok := errors.AsType[*exec.ExitError](err); err != nil && !ok && !errors.Is(err, exec.ErrWaitDelay) {
		return result, err
	}
	return result, nil
}
