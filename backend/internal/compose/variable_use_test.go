package compose

import "testing"

func TestVariableUseMatchesCompleteReferences(t *testing.T) {
	for input, want := range map[string]bool{"$NAME": true, "${NAME:-default}": true, "$$NAME": false, "$NAME_SUFFIX": false} {
		if UsesVariable("services:\n  web:\n    environment:\n      VALUE: "+input, "NAME") != want {
			t.Errorf("reference %q: want %v", input, want)
		}
	}
}
