package deployqueue

import (
	"database/sql"
	"errors"
	"log"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/redaction"
	"app/internal/remote"
	"app/models"
)

const hiddenValuesHint = `Some environment variable values are hidden in this log. To show values that are not locked, go to Environment Variables > Environment values in logs and select "Hide locked values only".`

// Log appends to the log of one deployment. It reads the secrets of the
// application once.
type Log struct {
	// Remote are the values of the secret manager that a deployment uses. They are never saved.
	Remote []string

	deployment *models.ApplicationDeploymentQueue
	secrets    *redaction.Secrets
	hidden     bool // The secrets are unknown, so every text is hidden.
	hinted     bool
}

// LogOf opens the log of a deployment.
func LogOf(deployment *models.ApplicationDeploymentQueue) *Log { return &Log{deployment: deployment} }

// Entry is one line of addLogEntry().
type Entry struct {
	Text      string
	Command   any // nil or string
	Error     bool
	Kind      string // Another type than stdout and stderr: info or warning.
	Hidden    bool
	Batch     int64     // 0 is batch 1.
	Sensitive bool      // Output of the application, which only its editors can read.
	At        time.Time // Now when zero.
}

// Add is addLogEntry() for each entry. It redacts the texts and locks the row, so that another
// writer cannot lose a line. Each call rewrites the whole log.
func (l *Log) Add(u *apiwrite.Unit, added ...Entry) error {
	l.load(u)
	var stored *string
	if err := u.Tx.QueryRowContext(u.Ctx, "SELECT logs FROM application_deployment_queues WHERE id=$1 FOR UPDATE", l.deployment.ID).Scan(&stored); errors.Is(err, sql.ErrNoRows) {
		return nil // The deployment was deleted. The job still has to clean up on the server.
	} else if err != nil {
		return err
	}
	entries := []any{}
	if stored != nil && !apiwrite.Blank(*stored) {
		value, err := apiwrite.Decode([]byte(*stored))
		switch v := value.(type) {
		case []any:
			entries = v
		case *apiwrite.Map:
			for _, key := range v.Keys() {
				entries = append(entries, v.Get(key))
			}
		default:
			err = errNotAList
		}
		if err != nil {
			// Keep the stored history instead of a new list.
			log.Print("skipped a deployment log entry because the stored log cannot be decoded")
			return nil
		}
	}
	for _, e := range added {
		entries = l.append(entries, e, u.Now())
	}
	raw, err := apiwrite.Encode(entries)
	if err != nil {
		return err
	}
	if _, err := u.Tx.ExecContext(u.Ctx, "UPDATE application_deployment_queues SET logs=$2,updated_at=$3 WHERE id=$1", l.deployment.ID, string(raw), stamp(u.Now())); err != nil {
		return err
	}
	logHint(u, l.deployment.DeploymentUUID)
	return nil
}

// append adds an entry, and once the hint that the log hides values.
func (l *Log) append(entries []any, e Entry, now time.Time) []any {
	text := phpvalue.StrTrim(e.Text)
	if strings.HasPrefix(text, "╔") {
		text = "\n" + text
	}
	kind := "stdout"
	if e.Error {
		kind = "stderr"
	}
	if e.Kind != "" {
		kind = e.Kind
	}
	command := e.Command
	if e.Command != nil {
		command = l.redact(apiwrite.String(e.Command))
	}
	if !e.At.IsZero() {
		now = e.At.UTC()
	}
	entry := func(command any, text, kind string, hidden bool) *apiwrite.Map {
		m := apiwrite.M("command", command, "output", text, "type", kind, "timestamp", now.Format("2006-01-02T15:04:05.000000Z"), "hidden", hidden, "batch", max(1, e.Batch))
		if e.Sensitive {
			m.Set("sensitive", true)
		}
		m.Set("order", len(entries)+1)
		return m
	}
	entries = append(entries, entry(command, l.redact(text), kind, e.Hidden))
	if !l.hinted && l.hidesUnlocked(text+" "+apiwrite.String(e.Command)) {
		l.hinted = true
		if !hasHint(entries) {
			entries = append(entries, entry(nil, hiddenValuesHint, "stdout", false))
		}
	}
	return entries
}

type logError string

func (e logError) Error() string { return string(e) }

const errNotAList = logError("the log is not a list")

func hasHint(entries []any) bool {
	for _, entry := range entries {
		if m, ok := entry.(*apiwrite.Map); ok && m.Get("output") == hiddenValuesHint {
			return true
		}
	}
	return false
}

func (l *Log) load(u *apiwrite.Unit) {
	if l.secrets != nil || l.hidden {
		return
	}
	id := apiwrite.Int(l.deployment.ApplicationID)
	found, err := models.Exists[models.Application](u.Ctx, "id=$1", id)
	l.secrets = &redaction.Secrets{}
	if err != nil || !found {
		l.hidden = err != nil
		return
	}
	app, err := redaction.Load(u.Ctx, u.Tx, "Application", id)
	if err == nil {
		*l.secrets, err = app.LogSecretsWith(redaction.LogOptions{Preview: l.deployment.PullRequestID != 0, SkipRemote: true})
	}
	l.hidden = err != nil
}

func (l *Log) redact(text string) string {
	if l.hidden {
		return remote.Redacted
	}
	return remote.Redact(text, l.secrets.Known, append(append([]string{}, l.secrets.Locked...), l.Remote...))
}

// hidesUnlocked reports whether "redact all values" hides a value that is not locked.
func (l *Log) hidesUnlocked(text string) bool {
	other := map[string]bool{}
	for _, value := range append(append([]string{}, l.secrets.Locked...), l.Remote...) {
		other[value] = true
	}
	for _, value := range l.secrets.Known {
		if !other[value] && len(value) >= 8 && strings.TrimSpace(value) != "" && strings.Contains(text, value) {
			return true
		}
	}
	return false
}
