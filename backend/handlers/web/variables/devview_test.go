package variables

import (
	"testing"

	"app/internal/envvars"
	"app/models"
)

func TestDevViewRequiredValue(t *testing.T) {
	stored := []*models.EnvironmentVariable{{Key: "TOKEN", IsRequired: true}, {Key: "OPTIONAL"}, {Key: "LOCKED", IsRequired: true, IsShownOnce: true}}
	for _, tc := range []struct {
		text    string
		invalid bool
	}{
		{"TOKEN=", true},
		{"TOKEN=0\nOPTIONAL=\nLOCKED=", false},
	} {
		lines, err := envvars.ParseDevView(tc.text, false)
		if err != nil {
			t.Fatal(err)
		}
		if err := validateDevLines(lines, stored, nil); (err != nil) != tc.invalid {
			t.Errorf("%q: %v", tc.text, err)
		}
	}
}
