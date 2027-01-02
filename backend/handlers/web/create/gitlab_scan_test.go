package create

import (
	"testing"

	"app/internal/apiwrite"
)

func TestGitlabImportValidatesOnlyConfirmedVariables(t *testing.T) {
	for _, confirmed := range []bool{false, true} {
		form := applicationForm{in: apiwrite.Input{Map: apiwrite.M("flow", "private-gitlab-app", "envImported", confirmed,
			"envExampleVars", apiwrite.M("APP_MODE", []any{"invalid"}))}}
		err := form.importVariables(nil)
		if (err != nil) != confirmed {
			t.Errorf("confirmed=%v: expected validation error only for a confirmed invalid variable, got %v", confirmed, err)
		}
	}
}
