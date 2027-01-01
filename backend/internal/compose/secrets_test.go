package compose

import (
	"regexp"
	"testing"
)

func TestRandomGenerator(t *testing.T) {
	for command, pattern := range map[string]string{
		"PASSWORD":               `^[A-Za-z0-9]{32}$`,
		"PASSWORD_64":            `^[A-Za-z0-9]{64}$`,
		"PASSWORDWITHSYMBOLS":    `^[ -~]{32}$`,
		"PASSWORDWITHSYMBOLS_64": `^[ -~]{64}$`,
		"BASE64":                 `^[A-Za-z0-9]{32}$`,
		"BASE64_128":             `^[A-Za-z0-9]{128}$`,
		"REALBASE64":             `^[A-Za-z0-9+/]{43}=$`,
		"REALBASE64_64":          `^[A-Za-z0-9+/]{86}==$`,
		"HEX_32":                 `^[0-9a-f]{32}$`,
		"HEX_128":                `^[0-9a-f]{128}$`,
		"USER":                   `^[A-Za-z0-9]{16}$`,
		"LOWERCASEUSER":          `^[a-z0-9]{16}$`,
	} {
		first, second := RandomGenerator{}.Secret("", command), RandomGenerator{}.Secret("", command)
		if !regexp.MustCompile(pattern).MatchString(first) {
			t.Errorf("%s: %q does not match %s", command, first, pattern)
		}
		if first == second {
			t.Errorf("%s gives the same value twice", command)
		}
	}
	if id := (RandomGenerator{}).PublicID(""); !regexp.MustCompile(`^[a-z0-9]{24}$`).MatchString(id) {
		t.Errorf("public id %q", id)
	}
}
