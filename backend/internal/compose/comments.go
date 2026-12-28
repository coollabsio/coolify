package compose

import (
	"regexp"
	"strings"

	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/phpvalue"
)

var (
	environmentLine   = regexp.MustCompile(`^([\s\v]*)environment[\s\v]*:[\s\v]*$`)
	inlineEnvironment = regexp.MustCompile(`^[\s\v]*environment[\s\v]*:[\s\v]*\{`)
	mappingLine       = regexp.MustCompile(`^(` + namePattern + `)[\s\v]*:`)
	anchorOrTag       = regexp.MustCompile(`(?s)^[&!][^\s\v]*[\s\v]+(.*)$`)
	singleQuoted      = regexp.MustCompile(`^'(?:[^']|'')*'`)
	trailingComment   = regexp.MustCompile(`[\s\v]+#[\s\v]*(.*)\n?$`)
)

// environmentComments is extractYamlEnvironmentComments(): the comment after each variable in the Compose file.
func environmentComments(source string) map[string]string {
	comments := make(map[string]string)
	inEnvironment, environmentIndent := false, 0
	for line := range strings.SplitSeq(source, "\n") {
		if phpvalue.Trim(line) == "" {
			continue
		}
		if match := environmentLine.FindStringSubmatch(line); match != nil {
			inEnvironment, environmentIndent = true, len(match[1])
			continue
		}
		if !inEnvironment || inlineEnvironment.MatchString(line) {
			continue
		}
		content := phpvalue.TrimLeft(line)
		if len(line)-len(content) <= environmentIndent && !hasAnyPrefix(content, "-", "#") && mappingLine.MatchString(content) {
			inEnvironment = false
			continue
		}
		if strings.HasPrefix(content, "#") {
			continue
		}
		if key, comment := variableComment(content); comment != "" {
			comments[key] = comment
		}
	}
	return withoutValueComments(comments, source)
}

func variableComment(line string) (key, comment string) {
	if item, ok := strings.CutPrefix(line, "-"); ok {
		item = phpvalue.TrimLeft(item)
		if n := nameLength(item); n > 0 {
			return item[:n], commentAfterValue(item)
		}
		return "", ""
	}
	match := mappingLine.FindStringSubmatch(line)
	if match == nil {
		return "", ""
	}
	return match[1], commentAfterValue(line[len(match[0]):])
}

func commentAfterValue(value string) string {
	value = phpvalue.TrimLeft(value)
	if value == "" {
		return ""
	}
	switch value[0] {
	case '#':
		return phpvalue.Trim(value[1:])
	case '&', '!':
		if match := anchorOrTag.FindStringSubmatch(value); match != nil {
			return commentAfterValue(match[1])
		}
	case '"':
		for i := 1; i < len(value); i++ {
			if value[i] == '\\' && i+1 < len(value) {
				i++
			} else if value[i] == '"' {
				return commentAfterQuote(value[i+1:])
			}
		}
		return ""
	case '\'':
		if quoted := singleQuoted.FindString(value); quoted != "" {
			return commentAfterQuote(value[len(quoted):])
		}
		return ""
	}
	if match := trailingComment.FindStringSubmatch(value); match != nil {
		return phpvalue.Trim(match[1])
	}
	return ""
}

func commentAfterQuote(rest string) string {
	if _, comment, ok := strings.Cut(rest, "#"); ok {
		return phpvalue.Trim(comment)
	}
	return ""
}

// withoutValueComments drops the comments that are a part of a multi-line value.
func withoutValueComments(comments map[string]string, source string) map[string]string {
	if len(comments) == 0 {
		return comments
	}
	document, err := yaml.Parse(source, yaml.DefaultMaxAliases)
	if err != nil {
		return nil
	}
	var values []string
	budget := 100_000
	var visit func(any)
	visit = func(node any) {
		if budget--; budget < 0 {
			return
		}
		switch node := node.(type) {
		case string:
			values = append(values, node)
		case *php.Array:
			for _, value := range node.Values() {
				visit(value)
			}
		}
	}
	visit(document)
	if budget < 0 {
		return nil
	}
	all := strings.Join(values, "\n")
	for key, comment := range comments {
		pattern := regexp.MustCompile(`#[\s\v\p{Z}]*` + regexp.QuoteMeta(strings.TrimRight(comment, "\"' \t")))
		if pattern.MatchString(all) {
			delete(comments, key)
		}
	}
	return comments
}
