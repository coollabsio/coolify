// Package remote runs commands on managed servers through the ssh and scp binaries, with the
// arguments, sudo rules, retries and errors of the PHP helpers in bootstrap/helpers/remoteProcess.php.
package remote

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"go.laravel.com/crypt"

	"app/internal/phpvalue"
	"app/internal/sqltext"
)

const batchShell = `sh -c "if command -v bash >/dev/null 2>&1; then exec bash -se; else exec sh -se; fi"`

// Options are the dependencies of a Runner. DB must be writable, because the first connection
// pins the SSH host key of the server.
type Options struct {
	DB  *sqltext.DB
	Key *crypt.Encrypter
	// Cache must be the RedisCache that PHP uses, or multiplexing must be off: the lock in it is
	// what keeps two processes from opening a master on the same socket. Nil turns multiplexing off.
	Cache Cache
	// OnHostKeyMismatch queues App\Jobs\ServerConnectionCheckJob. It is called at most once in ten minutes per server.
	OnHostKeyMismatch func(ctx context.Context, serverID int64)
	// Config is ConfigFromEnv() when nil.
	Config *Config
	Log    *slog.Logger // The log of the process when nil.
	// Sleep waits between retries. Tests replace it.
	Sleep func(ctx context.Context, d time.Duration) error
	// Now gives the times that are stored, time.Now when nil.
	Now func() time.Time
}

// Runner is safe for concurrent use.
type Runner struct {
	Options
	config  Config
	checked sync.Map // The checkedMaster of each socket path.
}

func New(o Options) *Runner {
	r := &Runner{Options: o}
	if o.Config != nil {
		r.config = *o.Config
	} else {
		r.config = ConfigFromEnv()
	}
	if o.Cache == nil {
		r.config.MuxEnabled = false
		r.Cache = NewMemoryCache()
	}
	if o.Log == nil {
		r.Log = slog.Default()
	}
	if o.Now == nil {
		r.Now = time.Now
	}
	if o.Sleep == nil {
		r.Sleep = phpvalue.Sleep
	}
	return r
}

// Error is a failed connection or command. Its text is what PHP puts in the exception.
type Error struct {
	Message string
	// Code is the exit code. 255 comes from ssh itself, 124 means a timeout, 0 means that no command ran.
	Code int
}

func (e *Error) Error() string { return e.Message }

// Opts are the options of instant_remote_process(). The zero value is the PHP default.
type Opts struct {
	// IgnoreErrors is throwError: false. A failure then gives an Output with Null set.
	IgnoreErrors bool
	NoSudo       bool
	// Timeout replaces SSH_COMMAND_TIMEOUT. A negative value turns the limit off.
	Timeout             time.Duration
	DisableMultiplexing bool
	// MaxAttempts replaces SSH_MAX_RETRIES.
	MaxAttempts int
	// Short is instant_remote_process_with_timeout(): Coolify stops waiting after 30 seconds.
	Short bool
}

// Output is the trimmed stdout of a command. Null is the PHP null: an ignored failure, or the text "null".
type Output struct {
	Text string
	Null bool
}

func (r *Runner) commandTimeout(o Opts) int {
	switch {
	case o.Timeout < 0:
		return 0
	case o.Timeout > 0:
		return max(1, int(o.Timeout/time.Second))
	}
	return r.config.CommandTimeout
}

// Run is instant_remote_process(). The commands run as one script, which a non-root user runs with sudo.
// The script goes to ssh on stdin, so its secrets are in no command line on the Coolify host.
func (r *Runner) Run(ctx context.Context, s *Server, commands []string, o Opts) (Output, error) {
	if s.IsNonRoot() && !o.NoSudo {
		commands = SudoLines(commands, s.User)
	}
	script := strings.Join(commands, "\n")
	remoteTimeout, localTimeout := r.commandTimeout(o), r.commandTimeout(o)
	if o.Short {
		remoteTimeout, localTimeout = r.config.CommandTimeout, 30
	}
	var out Output
	err := r.Retry(ctx, s, o, nil, func() error {
		argv, err := r.sshArgv(ctx, s, batchShell, o.DisableMultiplexing, remoteTimeout)
		if err != nil {
			return err
		}
		input := script + "\n"
		result, err := r.finish(ctx, s, argv, &input, localTimeout)
		if err != nil {
			return err
		}
		out = output(result.Stdout, true)
		return nil
	})
	return orNull(out, err)
}

// WriteFile is instant_remote_write_file(). The content goes through stdin, so it has no size limit
// and is in no command line.
func (r *Runner) WriteFile(ctx context.Context, s *Server, path, content string, o Opts) error {
	command := "tee " + Quote(path) + " > /dev/null"
	if s.IsNonRoot() {
		command = "sudo " + command
	}
	return r.RunWithInput(ctx, s, command, content, o)
}

// RunWithInput is instant_remote_process_with_input(). It does not add sudo. Of Opts, only IgnoreErrors and
// DisableMultiplexing apply.
func (r *Runner) RunWithInput(ctx context.Context, s *Server, command, input string, o Opts) error {
	return r.Retry(ctx, s, Opts{IgnoreErrors: o.IgnoreErrors}, nil, func() error {
		argv, err := r.sshArgv(ctx, s, command, o.DisableMultiplexing, r.config.CommandTimeout)
		if err != nil {
			return err
		}
		_, err = r.finish(ctx, s, argv, &input, r.config.CommandTimeout)
		return err
	})
}

// Upload is instant_scp(): local source to remote destination. Only IgnoreErrors of Opts applies.
func (r *Runner) Upload(ctx context.Context, s *Server, source, dest string, o Opts) (Output, error) {
	return r.copy(ctx, s, o, func(host string) []string { return []string{source, host + ":" + dest} })
}

// Download is instant_scp_from_server(): remote source to local destination. Only IgnoreErrors of Opts applies.
func (r *Runner) Download(ctx context.Context, s *Server, source, dest string, o Opts) (Output, error) {
	return r.copy(ctx, s, o, func(host string) []string { return []string{host + ":" + source, dest} })
}

func (r *Runner) copy(ctx context.Context, s *Server, o Opts, paths func(host string) []string) (Output, error) {
	var out Output
	err := r.Retry(ctx, s, Opts{IgnoreErrors: o.IgnoreErrors}, nil, func() error {
		argv, err := r.scpArgv(ctx, s, paths)
		if err != nil {
			return err
		}
		result, err := r.finish(ctx, s, argv, nil, r.config.CommandTimeout)
		if err != nil {
			return err
		}
		out = output(result.Stdout, false)
		return nil
	})
	return orNull(out, err)
}

func orNull(out Output, err error) (Output, error) {
	if errors.Is(err, errIgnored) {
		return Output{Null: true}, nil
	}
	return out, err
}

func output(stdout string, sanitize bool) Output {
	text := phpvalue.Trim(stdout)
	if text == "null" {
		return Output{Null: true}
	}
	if sanitize {
		text = SanitizeUTF8(text)
	}
	return Output{Text: text}
}

// finish runs one ssh or scp process and turns a non-zero exit code into an error.
func (r *Runner) finish(ctx context.Context, s *Server, argv []string, input *string, timeout int) (Result, error) {
	result, err := r.execute(ctx, argv, input, timeout, nil, nil)
	if err != nil {
		return result, err
	}
	r.noticeHostKeyMismatch(ctx, s, result.Stderr)
	if result.Code != 0 {
		return result, FailedCommand(result.Stderr, result.Code)
	}
	return result, nil
}

// FailedCommand is excludeCertainErrors(): the error for the stderr and the exit code of a process.
func FailedCommand(stderr string, code int) *Error {
	generic := fmt.Sprintf("SSH command failed with exit code: %d", code)
	message := phpvalue.Trim(stderr)
	if message == "" || message == "0" {
		message = generic
	}
	if code == 255 && strings.Contains(message, "Host key verification failed") {
		message = HostKeyChangedMessage
	}
	message = phpvalue.Trim(StripHostKeyWarning(message))
	if message == "" || message == "0" {
		message = generic
	}
	return &Error{message, code}
}

// Stream names passed to StreamOpts.OnOutput.
const (
	Stdout = "out"
	Stderr = "err"
)

// StreamOpts are the options of Stream.
type StreamOpts struct {
	// Input goes to the stdin of the command. When it is nil, the command is a script for the remote shell, as in Run.
	Input *string
	// OnOutput gets each chunk of output. Calls do not overlap. The changed host key warning of ssh is left out of
	// stderr, unless RawStderr is set.
	OnOutput  func(stream, chunk string)
	RawStderr bool
	// OnStart gets the id of the local process.
	OnStart func(pid int)
}

// Result is a finished process.
type Result struct {
	Stdout, Stderr string
	Code           int
}

// Stream runs a command once and reports its output while it runs. It adds no sudo (see DeploymentLine
// and SudoLines) and does not retry (see Retry). A non-zero exit code is not an error.
func (r *Runner) Stream(ctx context.Context, s *Server, command string, o StreamOpts) (Result, error) {
	input := o.Input
	if input == nil {
		script := command + "\n"
		input, command = &script, batchShell
	}
	argv, err := r.sshArgv(ctx, s, command, false, r.config.CommandTimeout)
	if err != nil {
		return Result{}, err
	}
	report := o.OnOutput
	var held warningFilter
	if report != nil && !o.RawStderr {
		report = func(stream, chunk string) {
			if stream == Stderr {
				chunk = held.next(chunk, false)
			} else if rest := held.next("", true); rest != "" {
				o.OnOutput(Stderr, rest)
			}
			if chunk != "" {
				o.OnOutput(stream, chunk)
			}
		}
	}
	result, err := r.execute(ctx, argv, input, r.config.CommandTimeout, report, o.OnStart)
	if report != nil {
		if rest := held.next("", true); rest != "" {
			o.OnOutput(Stderr, rest)
		}
	}
	if err != nil {
		return result, err
	}
	r.noticeHostKeyMismatch(ctx, s, result.Stderr)
	return result, nil
}

var errIgnored = errors.New("ignored")

// RetryNotice describes a failed attempt that is tried again.
type RetryNotice struct {
	Attempt, Limit int
	Delay          time.Duration
	Err            error
}

// Retry is executeWithSshRetry(). It repeats run only when the connection failed, never when the
// remote command failed. onRetry can be nil; its error stops the retries.
// With IgnoreErrors, Run and the copy functions turn the final failure into a null output.
func (r *Runner) Retry(ctx context.Context, s *Server, o Opts, onRetry func(RetryNotice) error, run func() error) error {
	for attempt := 0; ; attempt++ {
		err := run()
		if err == nil {
			return nil
		}
		r.checked.Delete(muxSocket(s))
		if ctx.Err() != nil {
			return ctx.Err()
		}
		limit := o.MaxAttempts
		if limit == 0 {
			limit = r.config.MaxRetries
			if refusedHandshake(err.Error()) {
				limit = max(limit, r.config.HandshakeMaxRetries)
			}
		}
		if Retryable(err) && attempt < limit-1 {
			notice := RetryNotice{attempt + 1, limit, r.config.RetryDelay(attempt), err}
			if onRetry != nil {
				if err := onRetry(notice); err != nil {
					return err
				}
			}
			if err := r.Sleep(ctx, notice.Delay); err != nil {
				return err
			}
			continue
		}
		if attempt > 0 {
			r.Log.Error("SSH operation failed after all retries", "server", s.UUID, "attempts", attempt+1)
		}
		if o.IgnoreErrors {
			return errIgnored
		}
		return err
	}
}

// sshd closes the connection before the key exchange when it has too many logins. No command ran.
func refusedHandshake(message string) bool {
	return strings.Contains(message, "kex_exchange_identification") || strings.Contains(message, "ssh_exchange_identification")
}

// PHP matches these as plain text, also "Connection to .* closed".
var retryableErrors = []string{
	"kex_exchange_identification", "connection reset by peer", "connection refused", "connection timed out",
	"connection closed by remote host", "ssh_exchange_identification", "bad file descriptor", "broken pipe",
	"no route to host", "network is unreachable", "host is down", "no buffer space available", "connection reset by",
	"permission denied, please try again", "received disconnect from", "disconnected from", "connection to .* closed",
	"ssh: connect to host .* port .*: connection", "lost connection", "timeout, server not responding",
	"cannot assign requested address", "network is down", "operation timed out", "connection closed unexpectedly",
	"remote host closed connection", "authentication failed", "too many authentication failures",
	"ssh command failed with exit code: 255",
}

// Retryable is isRetryableSshFailure(). An exit code other than 255 comes from the remote command,
// whose output can also contain "Connection refused".
func Retryable(err error) bool {
	var failure *Error
	if errors.As(err, &failure) && failure.Code > 0 && failure.Code != 255 {
		return false
	}
	message := strings.ToLower(err.Error())
	for _, pattern := range retryableErrors {
		if strings.Contains(message, pattern) {
			return true
		}
	}
	return false
}

// SanitizeUTF8 is sanitize_utf8_text(): invalid bytes become "?". PHP also turns "0" into "",
// because empty("0") is true, and callers depend on the result.
func SanitizeUTF8(text string) string {
	if text == "0" {
		return ""
	}
	if utf8.ValidString(text) {
		return text
	}
	var out strings.Builder
	for i := 0; i < len(text); {
		if char, size := utf8.DecodeRuneInString(text[i:]); char != utf8.RuneError || size > 1 {
			out.WriteString(text[i : i+size])
			i += size
			continue
		}
		out.WriteByte('?')
		i += invalidLength(text[i:])
	}
	return out.String()
}

// invalidLength is the length of the maximal invalid subsequence at the start of text, which
// mbstring replaces with one character.
func invalidLength(text string) int {
	first := text[0]
	low, high, need := byte(0x80), byte(0xBF), 0
	switch {
	case first >= 0xC2 && first <= 0xDF:
		need = 1
	case first >= 0xE0 && first <= 0xEF:
		need = 2
		if first == 0xE0 {
			low = 0xA0
		} else if first == 0xED {
			high = 0x9F
		}
	case first >= 0xF0 && first <= 0xF4:
		need = 3
		if first == 0xF0 {
			low = 0x90
		} else if first == 0xF4 {
			high = 0x8F
		}
	}
	size := 1
	for size <= need && size < len(text) && text[size] >= low && text[size] <= high {
		low, high = 0x80, 0xBF
		size++
	}
	return size
}
