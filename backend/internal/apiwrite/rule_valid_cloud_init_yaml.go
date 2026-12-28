package apiwrite

import (
	"regexp"
	"strings"

	"app/internal/compose/yaml"
	"app/internal/phpvalue"
)

var cloudConfigHeader = regexp.MustCompile(`^#cloud-config[\s\v]*`)

// ValidCloudInitYaml is App\Rules\ValidCloudInitYaml: a script that starts with
// "#!", or YAML.
func ValidCloudInitYaml(_ *Validation, _ string, value any) []string {
	if !Bool(value) {
		return nil
	}
	switch value.(type) {
	case []any, *Map:
		panic("trim() of an array") // PHP replies 500 too.
	}
	script := phpvalue.Trim(String(value))
	if strings.HasPrefix(script, "#!") {
		return nil
	}
	text := cloudConfigHeader.ReplaceAllString(script, "")
	_, err := yaml.Parse(text, yaml.DefaultMaxAliases)
	switch {
	case err == nil:
		return nil
	case strings.HasPrefix(script, "#cloud-config"):
		return []string{"The :attribute must be valid YAML format. Error: " + err.Error()}
	}
	return []string{"The :attribute must be either a valid bash script (starting with #!) or valid cloud-config YAML. YAML parse error: " + err.Error()}
}
