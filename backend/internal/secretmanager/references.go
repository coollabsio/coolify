// Package secretmanager reads the secrets of Doppler, Infisical and Vault for the
// environment variables of a resource. Secret values stay in memory.
package secretmanager

import (
	"regexp"
	"slices"
	"strings"

	"app/internal/phpvalue"
)

// Default is the source of {{vault.KEY}}. {{vault.<source>.KEY}} names another one.
const Default = "default"

var (
	reference = regexp.MustCompile(`\{\{[\s\v]*vault\.(?:([a-z0-9][a-z0-9_-]{0,62})\.)?([A-Za-z0-9_]+)[\s\v]*\}\}`)
	loose     = regexp.MustCompile(`\{\{[\s\v]*vault\.[^}]*\}\}`)
	// PCRE lets $ match before a final line break.
	sourceName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}\n?$`)
)

// ValidSource is RemoteSecretReferences::isValidSourceName().
func ValidSource(name any) bool {
	text, ok := name.(string)
	return ok && sourceName.MatchString(text)
}

// HasReference tells if a value reads a secret.
func HasReference(value string) bool { return reference.MatchString(value) }

// Malformed gives the texts that look like a reference but do not work as one.
func Malformed(value string) []string {
	out := []string{}
	if !phpvalue.Filled(value) {
		return out
	}
	for _, text := range loose.FindAllString(value, -1) {
		if !reference.MatchString(text) && !slices.Contains(out, text) {
			out = append(out, text)
		}
	}
	return out
}

// Label is KEY for the default source and <source>.KEY for another one.
func Label(source, key string) string {
	if source == Default || source == "" {
		return key
	}
	return source + "." + key
}

// Reference is the text that a variable stores to read a key.
func Reference(source, key string) string { return "{{vault." + Label(source, key) + "}}" }

type key struct{ source, name string }

func (k key) label() string { return Label(k.source, k.name) }

func references(value string) []key {
	var out []key
	for _, match := range reference.FindAllStringSubmatch(value, -1) {
		found := key{match[1], match[2]}
		if found.source == "" {
			found.source = Default
		}
		if !slices.Contains(out, found) {
			out = append(out, found)
		}
	}
	return out
}

func substitute(value string, secrets map[string]string) string {
	return reference.ReplaceAllStringFunc(value, func(text string) string {
		match := reference.FindStringSubmatch(text)
		if secret, ok := secrets[Label(match[1], match[2])]; ok {
			return secret
		}
		return text
	})
}

// Dotenv writes a secret for a .env file that Docker Compose reads: no
// interpolation, no comments and no extra lines.
func Dotenv(secret string) string {
	if !strings.Contains(secret, "'") && !strings.HasSuffix(secret, `\`) {
		return "'" + secret + "'"
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", "$$").Replace(secret) + `"`
}

// ComposeFile writes a secret into a generated Compose file, where only "$" has a meaning.
func ComposeFile(secret string) string { return strings.ReplaceAll(secret, "$", "$$") }
