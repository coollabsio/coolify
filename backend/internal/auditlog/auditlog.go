// Package auditlog writes storage/logs/audit-YYYY-MM-DD.log, the "audit" log channel of PHP. PHP and Go
// append to the same file, so each line is one write.
package auditlog

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"app/internal/phpvalue"
	"app/internal/remote"
)

var levels = []string{"debug", "info", "notice", "warning", "error", "critical", "alert", "emergency"}

// File is the channel with the settings of config/logging.php.
type File struct {
	Storage string // The storage directory of PHP.
	Env     string // APP_ENV, the channel name in each line.
	Level   string // LOG_AUDIT_LEVEL: the lowest level that reaches the file.
	Days    int    // LOG_AUDIT_DAYS: the number of files to keep, 0 for all.
	Redact  bool   // LOG_REDACTION_ENABLED, always true on Coolify Cloud.
}

// FromEnv reads the settings that PHP reads.
func FromEnv(root string, cloud bool) (*File, error) {
	f := &File{
		Storage: filepath.Join(root, "storage"),
		Env:     cmp.Or(os.Getenv("APP_ENV"), "production"),
		Level:   strings.ToLower(cmp.Or(os.Getenv("LOG_AUDIT_LEVEL"), "info")),
		Days:    90,
		Redact:  true,
	}
	if !slices.Contains(levels, f.Level) {
		return nil, errors.New("invalid LOG_AUDIT_LEVEL")
	}
	if raw := os.Getenv("LOG_AUDIT_DAYS"); raw != "" {
		days, err := strconv.Atoi(raw)
		if err != nil || days < 0 {
			return nil, errors.New("invalid LOG_AUDIT_DAYS")
		}
		f.Days = days
	}
	switch strings.ToLower(strings.Trim(os.Getenv("LOG_REDACTION_ENABLED"), "()")) {
	case "false", "0", "empty", "null":
		f.Redact = cloud
	}
	return f, nil
}

// Write appends an event. The context has passed AuditEvent::redactContext() already.
func (f *File) Write(now time.Time, level, event string, context *phpvalue.Map) error {
	if slices.Index(levels, level) < slices.Index(levels, f.Level) {
		return nil
	}
	var values any = context
	if f.Redact {
		event, values = remote.RedactKeepingEmails(event), redact(context)
	}
	var line bytes.Buffer
	fmt.Fprintf(&line, "[%s] %s.%s: %s ", now.UTC().Format(time.DateTime), f.Env, strings.ToUpper(level), event)
	data, err := json.Marshal(values)
	if err != nil {
		return err
	}
	line.Write(escapes.ReplaceAllFunc(data, unescape))
	line.WriteString(" \n")
	return f.append(now, line.Bytes())
}

var escapes = regexp.MustCompile(`\\*\\(?:[rn]|u003c|u003e|u0026)`)

// unescape writes what the formatter of Monolog writes: <, > and & as they are, and a line break for \r and \n,
// because Laravel allows line breaks in log lines.
func unescape(match []byte) []byte {
	at := bytes.LastIndexByte(match, '\\')
	switch code := string(match[at+1:]); {
	case at%2 == 1: // The backslash itself is escaped.
		return match
	case code == "r", code == "n":
		if at > 0 {
			return match
		}
		return []byte("\n")
	default:
		char, _ := strconv.ParseUint(code[1:], 16, 8)
		return append(match[:at:at], byte(char))
	}
}

func (f *File) append(now time.Time, line []byte) error {
	folder := filepath.Join(f.Storage, "logs")
	path := filepath.Join(folder, "audit-"+now.UTC().Format(time.DateOnly)+".log")
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o644)
	if err == nil {
		f.own(file)
		defer f.rotate(folder)
	} else if errors.Is(err, os.ErrExist) {
		file, err = os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	}
	if err != nil {
		return err
	}
	_, err = file.Write(line)
	return errors.Join(err, file.Close())
}

// own gives a new file to the user of PHP, who appends to it too, when Go runs as root.
func (f *File) own(file *os.File) {
	info, err := os.Stat(f.Storage)
	if err != nil || os.Geteuid() != 0 {
		return
	}
	if owner, ok := info.Sys().(*syscall.Stat_t); ok && owner.Uid != 0 {
		_ = file.Chown(int(owner.Uid), int(owner.Gid))
	}
}

// rotate deletes the oldest files when a new day starts, as RotatingFileHandler of Monolog does.
func (f *File) rotate(folder string) {
	if f.Days == 0 {
		return
	}
	files, err := filepath.Glob(filepath.Join(folder, "audit-[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9].log"))
	if err != nil || len(files) <= f.Days {
		return
	}
	slices.Sort(files)
	for _, file := range files[:len(files)-f.Days] {
		_ = os.Remove(file)
	}
}

func redact(value any) any {
	switch v := value.(type) {
	case string:
		return remote.RedactKeepingEmails(v)
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = redact(v[i])
		}
		return out
	case *phpvalue.Map:
		out := phpvalue.New()
		for _, key := range v.Keys() {
			if sensitive(key) {
				out.Set(key, remote.Redacted)
			} else {
				out.Set(key, redact(v.Get(key)))
			}
		}
		return out
	}
	return value
}

var (
	camelCase     = regexp.MustCompile(`([a-z0-9])([A-Z])`)
	separators    = regexp.MustCompile(`[-\s]+`)
	sensitiveKeys = []string{"password", "passwd", "secret", "client_secret", "api_key", "apikey", "access_key", "private_key", "token",
		"access_token", "refresh_token", "auth_token", "authorization", "proxy_authorization", "cookie", "set_cookie", "webhook_secret",
		"signing_secret", "credential", "credentials", "connection_string", "database_url"}
)

// sensitive is SensitiveDataRedactor::isSensitiveKey().
func sensitive(key string) bool {
	name := strings.ToLower(separators.ReplaceAllString(camelCase.ReplaceAllString(key, "${1}_${2}"), "_"))
	return slices.ContainsFunc(sensitiveKeys, func(word string) bool { return name == word || strings.HasSuffix(name, "_"+word) })
}
