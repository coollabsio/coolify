package workload

import (
	"errors"
	"slices"
	"strings"
	"unicode/utf8"
)

// errCommandLimit is for the user.
var errCommandLimit = errors.New("Use at most 64 arguments with at most 4096 characters each.")

// SplitCommand reads the arguments of a start command as str_getcsv() of PHP with a space between them: "" is a quote inside a quoted
// argument.
func SplitCommand(text string) (arguments []string, err error) {
	text = strings.TrimSpace(text)
	for text != "" {
		var argument strings.Builder
		if strings.HasPrefix(text, `"`) {
			text = text[1:]
			for {
				part, rest, closed := strings.Cut(text, `"`)
				argument.WriteString(part)
				text = rest
				if !closed || !strings.HasPrefix(text, `"`) {
					break
				}
				argument.WriteByte('"')
				text = text[1:]
			}
		}
		part, rest, _ := strings.Cut(text, " ")
		argument.WriteString(part)
		text = rest
		if argument.Len() > 0 {
			arguments = append(arguments, argument.String())
		}
	}
	if len(arguments) > 64 || slices.ContainsFunc(arguments, func(argument string) bool { return utf8.RuneCountInString(argument) > 4096 }) {
		return nil, errCommandLimit
	}
	return arguments, nil
}

// JoinCommand is the text that SplitCommand reads.
func JoinCommand(arguments []string) string {
	shown := make([]string, len(arguments))
	for i, argument := range arguments {
		if strings.ContainsAny(argument, "\" \t\r\n") {
			argument = `"` + strings.ReplaceAll(argument, `"`, `""`) + `"`
		}
		shown[i] = argument
	}
	return strings.Join(shown, " ")
}
