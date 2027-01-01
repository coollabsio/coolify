package deployments

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"regexp"
	"slices"
	"strings"
	"sync"

	"app/handlers/web/resourcepage"
	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/deployqueue"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/redaction"
	"app/internal/remote"
	"app/internal/secretmanager"
	"app/internal/vulnerabilities"
	"app/models"
)

// logReader is ReadDeploymentLogs with decode_remote_command_output(). It never gives a line before the secrets are
// known: a failure to read them ends the request.
type logReader struct {
	u          *apiwrite.Unit
	app        *resourcepage.Resource
	deployment *models.ApplicationDeploymentQueue
	debug      bool // is_debug_enabled of the application.
	canUpdate  bool // can('update'), which is false for an application that coolify.json manages.
	zone       string
	remote     *secretmanager.Resolver // Set by the first read of the secret manager.
	// The secrets of one request, by whether they include the secret manager.
	cachedSecrets    *redaction.Secrets
	cachedWithRemote bool
}

type logLine struct {
	text, time              string
	stderr, hidden, command bool
}

func (l logLine) String() string {
	if l.command {
		return "[CMD]: " + phpvalue.Trim(l.text)
	}
	return phpvalue.Trim(l.text)
}

// commandAttributes is Application::COMMAND_AND_CONFIGURATION_ATTRIBUTES.
var commandAttributes = []string{"install_command", "build_command", "start_command", "pre_deployment_command", "post_deployment_command", "health_check_command",
	"health_check_response_text", "custom_docker_run_options", "custom_docker_build_options", "docker_compose_custom_start_command", "docker_compose_custom_build_command",
	"custom_nginx_configuration"}

// secrets is redactionSecrets(). A user who cannot change the application does not see its commands and configuration.
func (r *logReader) secrets(withRemote bool) (redaction.Secrets, error) {
	if r.cachedSecrets != nil && r.cachedWithRemote == withRemote {
		return *r.cachedSecrets, nil
	}
	stored, err := redaction.Load(r.u.Ctx, r.u.Tx, "Application", r.app.ID())
	if err != nil {
		return redaction.Secrets{}, err
	}
	if withRemote && r.remote == nil {
		if r.remote, err = stored.Resolver(r.u); err != nil {
			return redaction.Secrets{}, err
		}
	}
	secrets, err := stored.LogSecretsWith(redaction.LogOptions{Preview: r.deployment.PullRequestID != 0, SkipRemote: !withRemote, Remote: r.remote})
	if err != nil {
		return secrets, err
	}
	if !r.canUpdate {
		for _, attribute := range commandAttributes {
			value := phpvalue.Trim(apiwrite.String(r.app.Get(attribute)))
			if value == "" || value == "0" {
				continue
			}
			oneLine := strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(value)
			for _, form := range []string{value, oneLine, strings.ReplaceAll(oneLine, "'", `'\''`)} {
				if !slices.Contains(secrets.Known, form) {
					secrets.Known = append(secrets.Known, form)
				}
			}
		}
	}
	r.cachedSecrets, r.cachedWithRemote = &secrets, withRemote
	return secrets, nil
}

// decode is decode_remote_command_output(). Debug lines and the output of the application show only to a user who can
// change it.
func (r *logReader) decode(all bool) []logLine {
	raw := phpvalue.OrEmpty(r.deployment.Logs)
	if raw == "" || raw == "0" {
		return nil
	}
	value, err := apiwrite.Decode([]byte(remote.SanitizeUTF8(raw)))
	if err != nil {
		return nil
	}
	var entries []*apiwrite.Map
	add := func(item any) {
		if entry, ok := item.(*apiwrite.Map); ok {
			entries = append(entries, entry)
		}
	}
	switch v := value.(type) {
	case []any:
		for _, item := range v {
			add(item)
		}
	case *apiwrite.Map:
		for _, key := range v.Keys() {
			add(v.Get(key))
		}
	}
	entries = slices.DeleteFunc(entries, func(entry *apiwrite.Map) bool {
		return !all && !(r.debug && r.canUpdate) && entry.Get("hidden") != false || !r.canUpdate && apiwrite.Bool(entry.Get("sensitive"))
	})
	slices.SortStableFunc(entries, func(a, b *apiwrite.Map) int { return int(apiwrite.Int(a.Get("order")) - apiwrite.Int(b.Get("order"))) })

	type command struct {
		text  string
		batch int64
	}
	zone, seen, lines := phptime.Zone(r.zone), map[command]bool{}, []logLine{}
	for _, entry := range entries {
		at, _ := phptime.Parse(apiwrite.String(entry.Get("timestamp")))
		line := logLine{time: at.In(zone).Format("2006-Jan-02 15:04:05"), stderr: entry.Get("type") == "stderr", hidden: apiwrite.Bool(entry.Get("hidden"))}
		if text := entry.Get("command"); text != nil {
			key := command{apiwrite.String(text), apiwrite.Int(entry.Get("batch"))}
			if !seen[key] {
				seen[key] = true
				shown := line
				shown.text, shown.command = key.text, true
				lines = append(lines, shown)
			}
		}
		for text := range strings.SplitSeq(apiwrite.String(entry.Get("output")), "\n") {
			line.text = text
			lines = append(lines, line)
		}
	}
	return lines
}

var (
	keyBegin = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)
	keyEnd   = regexp.MustCompile(`-----END [A-Z ]*PRIVATE KEY-----`)
)

// openKey finds a private key that begins in the text and does not end in it.
func openKey(text string) int {
	for _, at := range keyBegin.FindAllStringIndex(text, -1) {
		if !keyEnd.MatchString(text[at[1]:]) {
			return at[0]
		}
	}
	return -1
}

// lines are the shown lines without secrets. A private key over many lines becomes one line.
func (r *logReader) lines() ([]logLine, error) {
	secrets, err := r.secrets(done(r.deployment))
	if err != nil {
		return nil, err
	}
	fingerprint := secretsFingerprint(secrets)
	inside, out := false, []logLine{}
	for _, line := range r.decode(false) {
		if inside {
			end := keyEnd.FindStringIndex(line.text)
			if end == nil {
				continue
			}
			inside = false
			if line.text = line.text[end[1]:]; phpvalue.Trim(line.text) == "" {
				continue
			}
		}
		if at := openKey(line.text); at >= 0 {
			inside, line.text = true, line.text[:at]+remote.Redacted
		}
		line.text = redactLine(secrets, fingerprint, line.text)
		out = append(out, line)
	}
	return out, nil
}

// The redacted lines of one text and one set of secrets. The key holds only digests, so the cache stores no secrets
// and no raw line. A changed set of secrets has another key, so an old line is redacted again. The limits bound memory.
const (
	redactedLineEntries = 16384
	redactedLineBytes   = 8 << 20
)

type redactedLineKey struct {
	secrets, text [32]byte
	length        int
}

var redactedLines = struct {
	sync.Mutex
	values map[redactedLineKey]string
	bytes  int
}{values: map[redactedLineKey]string{}}

func secretsFingerprint(secrets redaction.Secrets) (sum [32]byte) {
	h := sha256.New()
	var size [8]byte
	for _, list := range [][]string{secrets.Known, secrets.Locked} {
		binary.LittleEndian.PutUint64(size[:], uint64(len(list)))
		h.Write(size[:])
		for _, value := range list {
			binary.LittleEndian.PutUint64(size[:], uint64(len(value)))
			h.Write(size[:])
			h.Write([]byte(value))
		}
	}
	copy(sum[:], h.Sum(nil))
	return sum
}

// lineDigest identifies the shown fields of the first n lines. The key keeps the digest opaque.
func lineDigest(lines []logLine, n int) string {
	mac := hmac.New(sha256.New, []byte(config.Get().App.Key))
	mac.Write([]byte("deployment-log-lines\x00"))
	var size [8]byte
	write := func(value string) {
		binary.LittleEndian.PutUint64(size[:], uint64(len(value)))
		mac.Write(size[:])
		mac.Write([]byte(value))
	}
	for _, line := range lines[:n] {
		write(line.time)
		write(line.String())
		for _, flag := range []bool{line.command, line.hidden, line.stderr} {
			if flag {
				write("1")
			} else {
				write("0")
			}
		}
	}
	return hex.EncodeToString(mac.Sum(nil))
}

func matchesLineDigest(lines []logLine, n int, digest string) bool {
	if n < 0 || n > len(lines) || digest == "" {
		return false
	}
	return hmac.Equal([]byte(lineDigest(lines, n)), []byte(digest))
}

func redactLine(secrets redaction.Secrets, fingerprint [32]byte, text string) string {
	key := redactedLineKey{secrets: fingerprint, text: sha256.Sum256([]byte(text)), length: len(text)}
	redactedLines.Lock()
	redacted, ok := redactedLines.values[key]
	redactedLines.Unlock()
	if ok {
		return redacted
	}
	// The text can be a part of the raw log, which must not stay in memory with it.
	redacted = strings.Clone(secrets.Redact(text))
	redactedLines.Lock()
	if _, exists := redactedLines.values[key]; !exists {
		size := len(redacted) + 256
		if size <= redactedLineBytes {
			if len(redactedLines.values) >= redactedLineEntries || redactedLines.bytes+size > redactedLineBytes {
				redactedLines.values = map[redactedLineKey]string{}
				redactedLines.bytes = 0
			}
			redactedLines.values[key] = redacted
			redactedLines.bytes += size
		}
	}
	redactedLines.Unlock()
	return redacted
}

func (r *logReader) export(timestamps bool, search string) (string, error) {
	lines, err := r.lines()
	if err != nil {
		return "", err
	}
	secrets, err := r.secrets(true)
	if err != nil {
		return "", err
	}
	search = strings.ToLower(phpvalue.Trim(search))
	out := []string{}
	for _, line := range lines {
		text := line.String()
		if search != "" && !strings.Contains(strings.ToLower(line.time+" "+text), search) {
			continue
		}
		if timestamps {
			text = line.time + " " + text
		}
		out = append(out, text)
	}
	return secrets.Redact(strings.Join(out, "\n")), nil
}

// all are the lines of the log with the debug lines.
func (r *logReader) all() (string, error) {
	secrets, err := r.secrets(true)
	if err != nil {
		return "", err
	}
	out := []string{}
	for _, line := range r.decode(true) {
		mark := ""
		if line.hidden {
			mark = "[DEBUG] "
		}
		out = append(out, line.time+" "+mark+line.String())
	}
	return secrets.Redact(strings.Join(out, "\n")), nil
}

func done(deployment *models.ApplicationDeploymentQueue) bool {
	return slices.Contains([]string{deployqueue.Finished, deployqueue.Failed, "skipped"}, deployment.Status)
}

// reader opens the log of a deployment for the user of the request.
func reader(u *apiwrite.Unit, app *resourcepage.Resource, deployment *models.ApplicationDeploymentQueue) (*logReader, error) {
	settings, err := app.Settings(u)
	if err != nil {
		return nil, err
	}
	server, err := app.Server(u)
	if err != nil {
		return nil, err
	}
	r := &logReader{u: u, app: app, deployment: deployment, debug: settings.IsDebugEnabled}
	if r.zone, err = resourcepage.Timezone(u, server); err != nil {
		return nil, err
	}
	r.canUpdate, err = app.Can("update")
	return r, err
}

// scanGate is ReadDeploymentLogs::imageScanGate().
func scanGate(u *apiwrite.Unit, app *resourcepage.Resource, deployment *models.ApplicationDeploymentQueue) (gate any, blocked bool, err error) {
	result, _ := deployment.ScanGateResult.Decode().(*apiwrite.Map)
	if result == nil {
		return nil, false, nil
	}
	blocked = apiwrite.Bool(result.Get("blocked"))
	if !blocked && apiwrite.Blank(result.Get("error")) {
		return nil, false, nil
	}
	var action any
	if blocked {
		stored, _ := result.Get("action").(*apiwrite.Map)
		if stored != nil && !apiwrite.Blank(stored.Get("sentence")) {
			action = apiwrite.String(stored.Get("sentence"))
		} else if sentence, err := vulnerabilities.GateAction(u, app.ID(), deployment.ID); err != nil {
			return nil, true, err
		} else if sentence != "" {
			action = sentence
		}
	}
	return inertia.P("result", result, "blocked", blocked, "action", action), blocked, nil
}

// hostKeyChangedHint is ApplicationDeploymentJob::GIT_HOST_KEY_CHANGED_HINT.
const hostKeyChangedHint = "The Git host sent an SSH host key that is not the saved or published key. This can be an attack. Ask the administrator of the Git host if the key changed. Then open Source > SSH host keys, click Fetch current host key, and accept the key only if its fingerprint is the same as the fingerprint from the administrator. For GitHub and Bitbucket Cloud, Fetch current host key also reads the keys that they publish. For GitLab.com, compare the fingerprint with the keys on docs.gitlab.com."
