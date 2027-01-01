package apiwrite

import (
	"errors"
	"regexp"
	"slices"
	"strings"

	"app/internal/phpvalue"
)

var (
	buildPlaceholder  = regexp.MustCompile(`\{\{([^}]*)\}\}`)
	buildPlaceholders = []string{"COOLIFY_BRANCH", "COOLIFY_RESOURCE_UUID", "SOURCE_COMMIT"}
	// "--pull" is a switch, the others take a value.
	buildOptions = []string{"--add-host", "--build-arg", "--cache-from", "--cache-to", "--label", "--no-cache-filter", "--platform", "--pull", "--shm-size", "--ulimit"}
	errOpenQuote = errors.New("The custom Docker build options have a quote that is not closed.")
)

// ValidDockerBuildOptions is App\Rules\ValidDockerBuildOptions.
func ValidDockerBuildOptions(_ *Validation, _ string, value any) []string {
	text, ok := value.(string)
	if value == nil {
		return nil
	}
	if !ok {
		return []string{"The :attribute must be a string."}
	}
	if _, err := DockerBuildOptions(text); err != nil {
		return []string{err.Error()}
	}
	return nil
}

// DockerBuildOptions is DockerBuildOptions::parse(): the arguments without
// shell quotes. Escape each of them, and replace the placeholders.
func DockerBuildOptions(options string) ([]string, error) {
	options = phpvalue.StrTrim(options)
	if options == "" {
		return nil, nil
	}
	if len(options) > 2000 {
		return nil, errors.New("The custom Docker build options must not be longer than 2000 characters.")
	}
	if strings.ContainsFunc(options, func(r rune) bool { return r < 0x20 && !strings.ContainsRune("\t\n\r", r) || r == 0x7f }) {
		return nil, errors.New("The custom Docker build options must not contain control characters.")
	}
	for _, match := range buildPlaceholder.FindAllStringSubmatch(options, -1) {
		if !slices.Contains(buildPlaceholders, match[1]) {
			return nil, errors.New("Unknown placeholder {{" + match[1] + "}}. Use one of: {{" + strings.Join(buildPlaceholders, "}}, {{") + "}}.")
		}
	}
	words, err := splitWords(options)
	if err != nil {
		return nil, err
	}
	var arguments []string
	for i := 0; i < len(words); i++ {
		word := words[i]
		option, value, inline := strings.Cut(word, "=")
		if !strings.HasPrefix(option, "--") {
			return nil, errors.New(`Unexpected argument "` + word + `". Each value must follow its option, for example --build-arg KEY=value.`)
		}
		if !slices.Contains(buildOptions, option) {
			return nil, errors.New("The option " + option + " is not supported. Use one of: " + strings.Join(buildOptions, ", ") + ".")
		}
		if option == "--pull" {
			if inline && value != "true" && value != "false" {
				return nil, errors.New("The option " + option + " accepts only true or false.")
			}
			arguments = append(arguments, word)
			continue
		}
		if !inline && i+1 < len(words) && !strings.HasPrefix(words[i+1], "--") {
			i++
			value = words[i]
		}
		if value == "" {
			return nil, errors.New("The option " + option + " needs a value.")
		}
		arguments = append(arguments, option+"="+value)
	}
	return arguments, nil
}

// splitWords splits like a POSIX shell and expands nothing.
func splitWords(text string) ([]string, error) {
	var words []string
	var word strings.Builder
	inWord := false
	for i := 0; i < len(text); i++ {
		char := text[i]
		if strings.IndexByte(" \t\n\r\v\f", char) >= 0 {
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
			continue
		}
		inWord = true
		switch {
		case char == '\'':
			end := strings.IndexByte(text[i+1:], '\'')
			if end < 0 {
				return nil, errOpenQuote
			}
			word.WriteString(text[i+1 : i+1+end])
			i += end + 1
		case char == '"':
			for i++; i < len(text) && text[i] != '"'; i++ {
				if text[i] == '\\' && i+1 < len(text) && strings.IndexByte("\"\\$`", text[i+1]) >= 0 {
					i++
				}
				word.WriteByte(text[i])
			}
			if i >= len(text) {
				return nil, errOpenQuote
			}
		case char == '\\' && i+1 < len(text):
			i++
			word.WriteByte(text[i])
		default:
			word.WriteByte(char)
		}
	}
	if inWord {
		words = append(words, word.String())
	}
	return words, nil
}
