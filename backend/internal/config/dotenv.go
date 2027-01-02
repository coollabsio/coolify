package config

import (
	"errors"
	"regexp"
	"strings"

	"app/internal/phpvalue"
)

// These patterns and states are the parser of vlucas/phpdotenv, which reads .env for Laravel.
var (
	lineBreak = regexp.MustCompile(`\r\n|\n|\r`)
	validName = regexp.MustCompile(`^[\p{Ll}\p{Lu}\p{M}\p{N}_.]+$`)
	reference = regexp.MustCompile(`^\$\{([a-zA-Z0-9_.]+)\}`)
)

// load adds the variables of a .env file. The variables of the container win.
func (e environment) load(content string) error {
	loaded := map[string]bool{}
	for _, entry := range entries(strings.TrimPrefix(content, "\xEF\xBB\xBF")) {
		name, value, found := strings.Cut(entry, "=")
		if found {
			name = phpvalue.Trim(name)
		}
		if rest, export := strings.CutPrefix(name, "export"); export && rest != "" && strings.ContainsRune(" \t\n\r\v\f", rune(rest[0])) && len(name) > 6 {
			name = strings.TrimLeft(rest, " \t\n\r\v\f")
		}
		if len(name) > 2 && (name[0] == '"' || name[0] == '\'') && name[len(name)-1] == name[0] {
			name = name[1 : len(name)-1]
		}
		if !validName.MatchString(name) {
			return errors.New("the environment file has a line without a valid name")
		}
		text, references, ok := parseValue(phpvalue.Trim(value))
		if !ok {
			return errors.New("the environment file has an invalid value for " + name)
		}
		if _, taken := e[name]; taken && !loaded[name] {
			continue
		}
		if !found {
			delete(e, name)
			continue
		}
		e[name], loaded[name] = e.resolve(text, references), true
	}
	return nil
}

// entries returns the lines without comments. A value in double quotes can have more than one line.
func entries(content string) []string {
	var result, open []string
	for _, line := range lineBreak.Split(content, -1) {
		if len(open) > 0 {
			open = append(open, line)
			if quotes(line) == 0 {
				continue
			}
			line, open = strings.Join(open, "\n"), nil
		} else if start := strings.Index(line, `="`); start >= 0 && !strings.Contains(line[:start], "#") && quotes(line) < 2 {
			open = []string{line}
			continue
		}
		if text := phpvalue.Trim(line); text != "" && text[0] != '#' {
			result = append(result, line)
		}
	}
	if len(open) > 0 {
		result = append(result, strings.Join(open, "\n"))
	}
	return result
}

// quotes counts the double quotes that have no backslash.
func quotes(line string) int {
	line = strings.ReplaceAll(line, `\\`, "")
	return strings.Count(line, `"`) - strings.Count(line, `\"`)
}

// parseValue also returns the offsets of the "$" that can start a reference.
func parseValue(value string) (text string, references []int, ok bool) {
	const (
		initial = iota
		unquoted
		single
		double
		escape
		space
		comment
	)
	var out strings.Builder
	state := initial
	for i := 0; i < len(value); i++ {
		c := value[i]
		blank := strings.IndexByte(" \t\n\r\v\f", c) >= 0
		switch state {
		case initial, unquoted:
			switch {
			case state == initial && c == '\'':
				state = single
			case state == initial && c == '"':
				state = double
			case c == '#':
				state = comment
			case state == unquoted && blank:
				state = space
			default:
				if c == '$' {
					references = append(references, out.Len())
				}
				out.WriteByte(c)
				state = unquoted
			}
		case single:
			if c == '\'' {
				state = space
			} else {
				out.WriteByte(c)
			}
		case double:
			switch c {
			case '"':
				state = space
			case '\\':
				state = escape
			default:
				if c == '$' {
					references = append(references, out.Len())
				}
				out.WriteByte(c)
			}
		case escape:
			switch c {
			case '"', '\\', '$':
				out.WriteByte(c)
			default:
				at := strings.IndexByte("fnrtv", c)
				if at < 0 {
					return "", nil, false
				}
				out.WriteByte("\f\n\r\t\v"[at])
			}
			state = double
		case space:
			if c == '#' {
				state = comment
			} else if !blank {
				return "", nil, false
			}
		}
	}
	return out.String(), references, state != single && state != double && state != escape
}

// resolve replaces ${NAME} from right to left, so a reference can end in the text of the reference behind it. A name
// without a variable stays as it is.
func (e environment) resolve(text string, references []int) string {
	for i := len(references) - 1; i >= 0; i-- {
		head, tail := text[:references[i]], text[references[i]:]
		if match := reference.FindStringSubmatch(tail); match != nil {
			if value, found := e[match[1]]; found {
				tail = value + tail[len(match[0]):]
			}
		}
		text = head + tail
	}
	return text
}
