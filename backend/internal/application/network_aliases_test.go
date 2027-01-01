package application

import "testing"

func TestNetworkAliasesRoundTrip(t *testing.T) {
	for input, want := range map[string]string{
		"2024":              "2024",
		"0":                 "0",
		"2024,api":          "2024,api",
		"0,00,0, api name ": "0,00,api-name",
		"1e3":               "1e3",
		"true":              "true",
		"null":              "null",
		`["0","api"]`:       "0,api",
	} {
		if got := shownAliases(networkAliases(input)); got != want {
			t.Errorf("%q: got %v, want %q", input, got, want)
		}
	}
}
