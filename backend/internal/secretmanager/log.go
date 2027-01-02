package secretmanager

import (
	"regexp"
	"slices"
	"strings"
)

var lineBreak = regexp.MustCompile(`\r\n|\r|\n`)

// LogValues is EnvironmentVariable::remoteSecretLogRedactionValues(): the forms in which secrets can appear in a log.
func LogValues(secrets ...string) []string {
	var out []string
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		escaped := strings.ReplaceAll(secret, "'", `'\''`)
		forms := []string{secret, "'" + escaped + "'", escaped, lineBreak.ReplaceAllString(secret, `\n`), ComposeFile(secret)}
		if strings.ContainsAny(secret, "\r\n") {
			forms = append(forms, lineBreak.Split(secret, -1)...)
		}
		for _, form := range forms {
			if form != "" && !slices.Contains(out, form) {
				out = append(out, form)
			}
		}
	}
	return out
}

// LogValues hides a variable whose references cannot all be read: the secrets that the sources gave.
func (r *Resolver) LogValues(value string) []string {
	var found []string
	for _, reference := range references(value) {
		if secret, ok := r.secrets[reference.label()]; ok {
			found = append(found, secret)
		}
	}
	return LogValues(found...)
}

// Fetched tells if a source gave secrets.
func (r *Resolver) Fetched() bool { return len(r.secrets) > 0 }
