package deploy

import (
	"cmp"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/deployqueue"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/redaction"
	"app/internal/remote"
	"app/models"
)

// command is one entry of execute_remote_command().
type command struct {
	text string
	// input goes to the stdin of the command. Without it, the command itself goes to the remote shell.
	input         *string
	save          string // Key of saved.
	hidden        bool
	ignoreErrors  bool
	replace       bool // append => false: saved keeps only the last chunk, trimmed.
	commandHidden bool
	skipLog       bool // skip_command_log: the command has secrets.
	sensitive     bool // The output is of the application.
	always        bool // skip_cancellation_check
	logType       string
}

type logSecrets struct {
	redaction.Secrets
	unknown bool
}

// line adds a visible line to the log of the deployment.
func (d *deployment) line(format string, args ...any) {
	if len(args) > 0 {
		format = fmt.Sprintf(format, args...)
	}
	d.entry(deployqueue.Entry{Text: format})
}

// warn adds a line of type stderr.
func (d *deployment) warn(format string, args ...any) {
	if len(args) > 0 {
		format = fmt.Sprintf(format, args...)
	}
	d.entry(deployqueue.Entry{Text: format, Error: true})
}

// hiddenLine adds a line that only the debug log shows.
func (d *deployment) hiddenLine(text string) { d.entry(deployqueue.Entry{Text: text, Hidden: true}) }

func (d *deployment) entry(e deployqueue.Entry) {
	d.log.Remote = d.remoteValues
	d.tx(func(u *apiwrite.Unit) error { return d.log.Add(u, e) })
}

// status reads the status of the deployment.
func (d *deployment) status() string {
	status, err := models.Value[models.ApplicationDeploymentQueue, string](d.Write.Context(d.ctx), "status", "id=$1", d.id)
	d.check(err)
	return status
}

func cancelled(message string) *exception {
	return &exception{message: message, code: cancelledCode}
}

// run is execute_remote_command(): one batch of commands on d.server, with their output in the log.
func (d *deployment) run(commands ...command) {
	d.batch++
	for _, c := range commands {
		text := c.text
		if d.server.IsNonRoot() {
			text = remote.DeploymentLine(text, d.server.User)
		}
		if !c.always && d.status() == deployqueue.Cancelled {
			throw(cancelled("Deployment cancelled by user"))
		}
		var thrown *exception
		err := d.Remote.Retry(d.ctx, d.server.Server, remote.Opts{}, func(notice remote.RetryNotice) error {
			thrown = attempt(func() { d.retryLine(notice, thrown, c.always) })
			if thrown != nil {
				return thrown
			}
			return nil
		}, func() error {
			if thrown = attempt(func() { d.execute(c, text) }); thrown != nil {
				if thrown.cause == nil {
					return &remote.Error{Message: thrown.message, Code: thrown.code}
				}
				return thrown.cause
			}
			return nil
		})
		if thrown != nil {
			throw(thrown)
		}
		d.check(err)
	}
}

// cmd is run for plain commands.
func (d *deployment) cmd(commands ...string) {
	list := make([]command, len(commands))
	for i, text := range commands {
		list[i] = command{text: text}
	}
	d.run(list...)
}

func (d *deployment) retryLine(notice remote.RetryNotice, failed *exception, always bool) {
	message, detail := notice.Err.Error(), ""
	if failed != nil && failed.summary != "" {
		message, detail = failed.summary, failed.detail
	}
	d.entry(deployqueue.Entry{Text: fmt.Sprintf("SSH connection failed. Retrying... (Attempt %d/%d, waiting %ds)\nError: %s", notice.Attempt, notice.Limit, int(notice.Delay/time.Second), message), Batch: d.batch})
	if detail != "" {
		d.entry(deployqueue.Entry{Text: detail, Batch: d.batch, Sensitive: true})
	}
	if !always && d.status() == deployqueue.Cancelled {
		throw(cancelled("Deployment cancelled by user during retry"))
	}
}

// execute is executeCommandWithProcess().
func (d *deployment) execute(c command, text string) {
	if c.commandHidden && !c.skipLog {
		d.hiddenLine("[CMD]: " + d.redact(text))
	}
	// The callbacks cannot stop the process, and they run in other goroutines, so execute panics for them at the end.
	var broken, brokenOutput any
	written := &outputLog{write: d.writeOutput}
	report := func(stream, output string) {
		entry := deployqueue.Entry{Text: phpvalue.Trim(remote.SanitizeUTF8(output)), Error: stream == remote.Stderr, Hidden: c.hidden, Batch: d.batch, Sensitive: c.sensitive, At: d.Now()}
		if c.logType != "" {
			entry.Error = c.logType == "stderr"
		}
		if c.skipLog {
			entry.Text = withoutPayloads(entry.Text, text)
		} else if !c.commandHidden {
			entry.Command = text
		}
		written.add(entry)
	}
	pending := map[string]*string{}
	var streams []string
	result, err := d.Remote.Stream(d.ctx, d.server.Server, text, remote.StreamOpts{
		Input: c.input,
		OnOutput: func(stream, chunk string) {
			if brokenOutput != nil {
				return
			}
			brokenOutput = capture(func() {
				if pending[stream] == nil {
					pending[stream] = new(string)
					streams = append(streams, stream)
				}
				*pending[stream] += chunk
				if complete := remote.TakeCompleteOutput(pending[stream], false); complete != "" {
					report(stream, complete)
				}
				d.save(c, remote.SanitizeUTF8(chunk))
			})
		},
		OnStart: func(pid int) {
			broken = capture(func() {
				_, err := d.DB.ExecContext(d.ctx, "UPDATE application_deployment_queues SET current_process_id=$2,updated_at=$3 WHERE id=$1 AND current_process_id IS DISTINCT FROM $2", d.id, fmt.Sprint(pid), phptime.DateTime(d.Now()))
				d.check(err)
			})
		},
	})
	for _, stream := range streams {
		if rest := remote.TakeCompleteOutput(pending[stream], true); rest != "" {
			report(stream, rest)
		}
	}
	failedWrite := written.close()
	if broken = cmp.Or(broken, brokenOutput); broken != nil {
		panic(broken)
	}
	d.check(failedWrite)
	d.check(err)
	if result.Code == 0 || c.ignoreErrors {
		return
	}
	if d.status() == deployqueue.Cancelled {
		throw(cancelled("Deployment cancelled by user"))
	}
	reason := result.Stderr
	if reason == "" || reason == "0" {
		// A silent exit 255 can be the remote command itself, so it must not look like an SSH error that is tried again.
		if reason = result.Stdout; reason == "" || reason == "0" {
			reason = "Command failed with no error output"
		}
	}
	message := d.commandFailure(text, result.Code, reason, c.skipLog)
	thrown := &exception{kind: deploymentFailed, message: message, code: result.Code}
	if c.sensitive {
		thrown.summary, _, _ = strings.Cut(message, "\nError: ")
		if thrown.detail = strings.TrimLeft(strings.TrimPrefix(message, thrown.summary), "\n"); thrown.detail != "" {
			thrown.message = thrown.summary + "\n" + thrown.detail
		}
	}
	throw(thrown)
}

func (d *deployment) save(c command, output string) {
	switch {
	case c.save == "":
	case c.replace:
		d.saved[c.save] = phpvalue.Trim(output)
	default:
		d.saved[c.save] += output
	}
}

// savedText is trimmedSavedOutput().
func (d *deployment) savedText(key string) string { return phpvalue.Trim(d.saved[key]) }

const hiddenCommand = "[command hidden because it contains sensitive data]"

var (
	registryRefusal = regexp.MustCompile(`(?i)pull access denied|requested access to the resource is denied|no basic auth credentials|unauthorized: authentication required|/v2/[^"\s]*": (?:unauthorized|denied)`)
	gatewayBug      = regexp.MustCompile(`ParseAddr\("[0-9A-Fa-f:.]+/\d+"\)`)
	payload         = regexp.MustCompile(`[A-Za-z0-9+/]{16,}={0,2}`)
)

func (d *deployment) commandFailure(text string, code int, reason string, secret bool) string {
	shown := hiddenCommand
	if secret {
		reason = withoutPayloads(reason, text)
	} else {
		shown = d.redact(text)
	}
	reason = d.redact(reason)
	message := fmt.Sprintf("Command execution failed (exit code %d): %s\nError: %s", code, shown, reason)
	if gatewayBug.MatchString(reason) {
		message += "\nDocker Engine on this server reports a Docker network gateway with a prefix length, which is a Docker Engine bug fixed in 28.0.1. Run 'systemctl restart docker' on the server (this restarts all containers) or upgrade Docker Engine, then deploy again."
	}
	if registryRefusal.MatchString(reason) {
		message += "\nThe registry refused access to the image. Deployments use the Docker registry logins of the SSH user (" + d.server.User + ") on the server " + d.server.Name + ". Log in to the registry on the Registries page of this server, then deploy again. If a 'docker pull' of the image on the server also fails, the token cannot read the image: check its scopes."
	}
	if code == 255 {
		message += "\nExit code 255 usually means that the SSH connection to the server closed before the command finished. Check the network between Coolify and the server, and the sshd logs and memory usage of the server, then deploy again."
	}
	return message
}

// redact is redact_sensitive_info(). It reads the secrets of the application once.
func (d *deployment) redact(text string) string {
	if d.secrets == nil {
		d.secrets = &logSecrets{}
		resource, err := redaction.Load(d.ctx, d.DB, "Application", d.application.ID())
		if err == nil {
			d.secrets.Secrets, err = resource.LogSecretsWith(redaction.LogOptions{Preview: d.pullRequest != 0, SkipRemote: true})
		}
		d.secrets.unknown = err != nil
	}
	if d.secrets.unknown {
		return remote.Redacted
	}
	return remote.Redact(text, d.secrets.Known, append(slices.Clone(d.secrets.Locked), d.remoteValues...))
}

// withoutPayloads is redactSensitiveCommandPayloads(): it removes the encoded parts of a command from output that can
// repeat the command.
func withoutPayloads(text, command string) string {
	if text == "" {
		return text
	}
	var found []string
	for _, candidate := range payload.FindAllString(command, -1) {
		decoded, err := phpBase64(candidate)
		if err == nil && !slices.Contains(found, candidate) && utf8.Valid(decoded) && strings.IndexFunc(string(decoded), hiddenRune) < 0 {
			found = append(found, candidate)
		}
	}
	slices.SortStableFunc(found, func(a, b string) int { return len(b) - len(a) })
	for _, candidate := range found {
		text = strings.ReplaceAll(text, candidate, remote.Redacted)
	}
	return text
}

// phpBase64 is base64_decode($text, true), which also takes missing padding.
func phpBase64(text string) ([]byte, error) {
	bare := strings.TrimRight(text, "=")
	if padding := len(text) - len(bare); padding > 0 && len(text)%4 != 0 || len(bare)%4 == 1 {
		return nil, errors.New("not base64")
	}
	return base64.RawStdEncoding.DecodeString(bare)
}

// hiddenRune is \p{C} without the characters of plain text.
func hiddenRune(r rune) bool {
	if r == '\t' || r == '\n' || r == '\r' {
		return false
	}
	return unicode.Is(unicode.C, r) || !unicode.In(r, unicode.L, unicode.M, unicode.N, unicode.P, unicode.S, unicode.Z)
}

// instant is instant_remote_process(): the commands run without a log line, and a failure throws.
func (d *deployment) instant(on *host, commands ...string) remote.Output {
	return d.instantWith(on, remote.Opts{}, commands...)
}

func (d *deployment) instantWith(on *host, o remote.Opts, commands ...string) remote.Output {
	output, err := d.Remote.Run(d.ctx, on.Server, commands, o)
	d.check(err)
	return output
}

func (d *deployment) sleep(seconds int64) {
	d.check(d.Remote.Sleep(d.ctx, time.Duration(seconds)*time.Second))
}
