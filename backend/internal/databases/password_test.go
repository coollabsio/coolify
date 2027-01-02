package databases

import "testing"

func TestConfigurationSetsRequirePass(t *testing.T) {
	for config, want := range map[string]bool{
		"port 6380\n  requirepass\tsecret\r\n": true,
		"# requirepass secret":                 false,
		"rename-command requirepass hidden":    false,
		"requirepass   \nport 6380":            false,
		"requirepass":                          false,
	} {
		if RequirePass.MatchString(config) != want {
			t.Errorf("configuration %q: want requirepass %t", config, want)
		}
	}
}
