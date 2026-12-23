package deployment

import (
	"errors"
	"regexp"
	"strings"
)

var (
	invalidBuildOption = errors.New("invalid custom Docker build options")
	buildPlaceholder   = regexp.MustCompile(`\{\{[^}]*\}\}`)
)

// Follow DockerBuildOptions. Parse first, then replace placeholders and
// quote each complete argument. Never evaluate shell expansions.
func dockerBuildOptions(text, branch, id, commit string) (string, error) {
	text = strings.TrimSpace(text)
	if len(text) > 2000 || strings.IndexFunc(text, func(r rune) bool { return r < 32 && r != '\t' && r != '\r' && r != '\n' || r == 127 }) >= 0 {
		return "", invalidBuildOption
	}
	values := map[string]string{"{{COOLIFY_BRANCH}}": branch, "{{COOLIFY_RESOURCE_UUID}}": id, "{{SOURCE_COMMIT}}": commit}
	for _, name := range buildPlaceholder.FindAllString(text, -1) {
		if _, ok := values[name]; !ok {
			return "", invalidBuildOption
		}
	}
	words, err := buildOptionWords(text)
	if err != nil {
		return "", err
	}
	var args strings.Builder
	for i := 0; i < len(words); i++ {
		word := words[i]
		flag, value, inline := strings.Cut(word, "=")
		switch flag {
		case "--pull":
			if inline && value != "true" && value != "false" {
				return "", invalidBuildOption
			}
		case "--add-host", "--build-arg", "--cache-from", "--cache-to", "--label", "--no-cache-filter", "--platform", "--shm-size", "--ulimit":
			if !inline {
				i++
				if i >= len(words) || strings.HasPrefix(words[i], "--") {
					return "", invalidBuildOption
				}
				value = words[i]
			}
			if value == "" {
				return "", invalidBuildOption
			}
			word = flag + "=" + value
		default:
			return "", invalidBuildOption
		}
		expanded := buildPlaceholder.ReplaceAllStringFunc(word, func(name string) string {
			if v, ok := values[name]; ok {
				return v
			}
			return name
		})
		args.WriteByte(' ')
		args.WriteString(quote(expanded))
	}
	return args.String(), nil
}

func buildOptionWords(text string) ([]string, error) {
	var words []string
	var word strings.Builder
	var delim byte
	started := false
	for i := 0; i < len(text); i++ {
		ch := text[i]
		if delim == 0 && strings.IndexByte(" \t\r\n", ch) >= 0 {
			if started {
				words = append(words, word.String())
				word.Reset()
				started = false
			}
			continue
		}
		started = true
		switch {
		case delim == 0 && (ch == '\'' || ch == '"'):
			delim = ch
		case ch == delim:
			delim = 0
		case ch == '\\' && i+1 < len(text) && (delim == 0 || delim == '"' && strings.IndexByte("\"\\$`", text[i+1]) >= 0):
			i++
			word.WriteByte(text[i])
		default:
			word.WriteByte(ch)
		}
	}
	if delim != 0 {
		return nil, invalidBuildOption
	}
	if started {
		words = append(words, word.String())
	}
	return words, nil
}
