package variables

import (
	"testing"

	"app/internal/compose"
)

func TestDisplayValues(t *testing.T) {
	for _, tc := range []struct {
		stored                    string
		legacy, literal, database bool
		want                      string
	}{
		{"\n spaces \r\n", false, false, false, " spaces "},
		{"first\nsecond\n", false, false, false, "first\nsecond\n"},
		{"it's", true, true, false, "it's"},
		{"abc", true, true, true, "'abc'"},
		{" hello", true, true, true, " hello"},
		{"[1,2]", true, true, false, "[1,2]"},
		{"a\\b", true, false, true, "a\\\\b"},
	} {
		got := displayValue(compose.WithoutEdgeLineBreaks(tc.stored), compose.WithoutEdgeLineBreaks(tc.stored), tc.legacy, tc.literal, tc.database)
		if got != tc.want {
			t.Errorf("display %q: got %q", tc.stored, got)
		}
	}
}
