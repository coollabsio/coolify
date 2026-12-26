package gitevents

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
)

func skipMarker(message string) bool {
	lower := apiwrite.Lower(message)
	return strings.Contains(lower, "[skip cd]") || strings.Contains(lower, "[skip ci]")
}

func messages(values []any) []string {
	var out []string
	for _, value := range values {
		if s := Text(value); !apiwrite.Blank(s) {
			out = append(out, s)
		}
	}
	return out
}

// SkipsDeploy is shouldSkipDeploy(): every message has a skip marker.
func SkipsDeploy(values []any) bool {
	list := messages(values)
	return len(list) > 0 && !slices.ContainsFunc(list, func(m string) bool { return !skipMarker(m) })
}

// SkipsDeployAny is shouldSkipDeployAny(): one message has a skip marker.
func SkipsDeployAny(values ...any) bool { return slices.ContainsFunc(messages(values), skipMarker) }
