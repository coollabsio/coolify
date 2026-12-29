package compose

import (
	"errors"
	"regexp"
	"slices"
	"strings"

	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/phpvalue"
)

const maxAliases = 256

var anchorOnNextLine = regexp.MustCompile(`(?m)^([ \t]*)((?:- )?[^\s\v#][^\n]*?:)[ \t]*(?:#[^\n]*)?\r?\n([ \t]+)(&[^\s\v#]+)[ \t]*(?:#[^\n]*)?\r?$`)

// ParseDocument is parseDockerComposeYaml().
func ParseDocument(text string) (any, error) { return parseDocument(text, false) }

// ParseWithoutTags reads a value with a tag like the value without it. Docker Compose accepts tags such as "!override".
func ParseWithoutTags(text string) (any, error) {
	document, err := parseDocument(text, true)
	return yaml.WithoutTags(document), err
}

func parseDocument(text string, tags bool) (any, error) {
	text = strings.TrimPrefix(text, "\uFEFF")
	options := yaml.ParseOptions{Tags: tags, MaxAliases: maxAliases}
	document, err := yaml.ParseWith(text, options)
	if err == nil {
		return document, nil
	}
	if joined := joinAnchors(text); joined != text {
		if document, retryErr := yaml.ParseWith(joined, options); retryErr == nil {
			return document, nil
		}
	}
	return nil, &Error{Class: "ParseException", Message: err.Error()}
}

func joinAnchors(text string) string {
	return anchorOnNextLine.ReplaceAllStringFunc(text, func(match string) string {
		parts := anchorOnNextLine.FindStringSubmatch(match)
		if len(parts[3]) > len(parts[1]) {
			return parts[1] + parts[2] + " " + parts[4]
		}
		return match
	})
}

func mustParse(text string) any {
	document, err := ParseDocument(text)
	var failure *Error
	if errors.As(err, &failure) {
		panic(failure)
	}
	return document
}

func dumpDocument(document any) string {
	return yaml.Dump(document, yaml.Options{Inline: 10, Indent: 2})
}

// topLevel holds the sections of the parsed document.
type topLevel struct {
	volumes, networks, configs, secrets, services *php.Array
}

func readTopLevel(document any) *topLevel {
	return &topLevel{
		volumes:  collect(get(document, "volumes")),
		networks: collect(get(document, "networks")),
		configs:  collect(get(document, "configs")),
		secrets:  collect(get(document, "secrets")),
		services: php.NewArray(),
	}
}

func (t *topLevel) document() *php.Array {
	document := php.Map("services", t.services)
	for _, section := range []struct {
		name  string
		value *php.Array
	}{{"volumes", t.volumes}, {"networks", t.networks}, {"configs", t.configs}, {"secrets", t.secrets}} {
		if section.value.Len() > 0 {
			document.Set(section.name, section.value)
		}
	}
	return document
}

// contentFields are the keys that only Coolify reads.
var contentFields = []string{"content", "isDirectory", "is_directory"}

func forgetContentFields(volume any) { forgetFields(volume, contentFields) }

func forgetFields(volume any, fields []string) {
	if array, ok := volume.(*php.Array); ok {
		for _, field := range fields {
			array.Delete(field)
		}
	}
}

// withoutVolumeFields removes the fields of the volumes from the text of a
// Compose file. ok is false when the file has none.
func withoutVolumeFields(source string, fields []string) (cleaned string, ok bool) {
	document, err := ParseDocument(source)
	if err != nil {
		return "", false
	}
	original := php.CloneValue(document)
	if services, isArray := get(document, "services").(*php.Array); isArray {
		for _, name := range services.Keys() {
			if volumes, isArray := get(services.Get(name), "volumes").(*php.Array); isArray {
				for _, volume := range volumes.Values() {
					forgetFields(volume, fields)
				}
			}
		}
	}
	if php.Identical(document, original) {
		return "", false
	}
	return removeVolumeFields(source, document, fields), true
}

var (
	listItem    = regexp.MustCompile(`^-[\s\v]+`)
	yamlKeyLine = regexp.MustCompile(`^([\w.-]+|"[^"]+"|'[^']+')[\s\v]*:(.*)$`)
	blockScalar = regexp.MustCompile(`^[|>][+-]?(?:[\s\v]+#.*)?$`)
)

// removeVolumeFields is removeComposeVolumeFieldsPreservingComments().
func removeVolumeFields(source string, cleaned any, fields []string) string {
	type level struct {
		indent int
		key    string
	}
	var context []level
	var result strings.Builder
	removeIndent, blockIndent := -1, -1
	for line := range strings.Lines(source) {
		content := strings.TrimRight(line, "\r\n")
		indent := len(content) - len(strings.TrimLeft(content, " "))
		empty := phpvalue.Trim(content) == ""
		if removeIndent >= 0 {
			if empty || indent > removeIndent {
				continue
			}
			removeIndent = -1
		}
		if blockIndent >= 0 {
			if empty || indent > blockIndent {
				result.WriteString(line)
				continue
			}
			blockIndent = -1
		}
		if empty || strings.HasPrefix(phpvalue.TrimLeft(content), "#") {
			result.WriteString(line)
			continue
		}
		for len(context) > 0 && context[len(context)-1].indent >= indent {
			context = context[:len(context)-1]
		}
		body := content[indent:]
		item := listItem.FindString(body)
		if item != "" {
			context = append(context, level{indent, "[]"})
			body = body[len(item):]
		}
		if match := yamlKeyLine.FindStringSubmatch(body); match != nil {
			key := strings.Trim(match[1], `"'`)
			if item == "" && len(context) == 4 && context[0].key == "services" && context[2].key == "volumes" &&
				context[3].key == "[]" && slices.Contains(fields, key) {
				removeIndent = indent
				continue
			}
			value := phpvalue.Trim(match[2])
			if value == "" || strings.HasPrefix(value, "#") {
				context = append(context, level{indent, key})
			} else if blockScalar.MatchString(value) {
				blockIndent = indent
			}
		}
		result.WriteString(line)
	}
	if candidate := result.String(); func() bool {
		document, err := ParseDocument(candidate)
		return err == nil && php.Identical(document, cleaned)
	}() {
		return result.String()
	}
	return dumpDocument(cleaned)
}
