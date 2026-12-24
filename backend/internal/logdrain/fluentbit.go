package logdrain

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
)

var (
	configSections = []string{"SERVICE", "INPUT", "FILTER", "OUTPUT", "PARSER", "MULTILINE_PARSER"}
	parserSections = []string{"PARSER", "MULTILINE_PARSER"}
	pluginSections = []string{"INPUT", "FILTER", "OUTPUT"}
	// These plugins run code or write files in the log drain container.
	deniedPlugins = []string{"lua", "wasm", "exec", "exec_wasi", "file"}

	lineEnd       = regexp.MustCompile(`\r\n|\r|\n`)
	space         = regexp.MustCompile(`[\s\v]+`)
	sectionHeader = regexp.MustCompile(`^\[[\s\v]*([A-Za-z_]+)[\s\v]*\]$`)
	validKey      = regexp.MustCompile(`^[a-z_][a-z0-9_.\-]*$`)
	validPlugin   = regexp.MustCompile(`^[a-z0-9_]+$`)
)

// CheckFluentBit is ValidFluentBitConfig::check(). It returns why a
// configuration is not allowed, or an empty text when it is safe.
func CheckFluentBit(value any, parsersOnly bool) string {
	if apiwrite.Blank(value) {
		return ""
	}
	text, ok := value.(string)
	if !ok {
		return "it must be a string."
	}
	allowed := configSections
	if parsersOnly {
		allowed = parserSections
	}
	section, forward := "", false
	for i, line := range lineEnd.Split(text, -1) {
		line = strings.Trim(line, " \t\n\r\x00\v")
		number := i + 1
		if line == "" || line[0] == '#' {
			continue
		}
		switch line[0] {
		case '@':
			if directive := lower(space.Split(line, 2)[0]); parsersOnly || directive != "@set" {
				return fmt.Sprintf("line %d uses the %s directive.", number, directive)
			}
			continue
		case '[':
			match := sectionHeader.FindStringSubmatch(line)
			if match == nil {
				return fmt.Sprintf("line %d is not a valid section header.", number)
			}
			if section = strings.ToUpper(match[1]); !slices.Contains(allowed, section) {
				return fmt.Sprintf("line %d uses the [%s] section. Allowed sections: %s.", number, section, strings.Join(allowed, ", "))
			}
			continue
		}
		if section == "" {
			return fmt.Sprintf("line %d is outside a section.", number)
		}
		parts := append(space.Split(line, 2), "")
		key := lower(parts[0])
		switch {
		case !validKey.MatchString(key):
			return fmt.Sprintf("line %d has an invalid key.", number)
		case key == "plugins_file":
			return fmt.Sprintf("line %d uses the %s key.", number, key)
		case key == "name" && slices.Contains(pluginSections, section):
			plugin, _, _ := strings.Cut(strings.Trim(parts[1], " \t\n\r\x00\v"), "://")
			plugin = lower(plugin)
			if !validPlugin.MatchString(plugin) {
				return fmt.Sprintf("line %d must name a plugin literally.", number)
			}
			if slices.Contains(deniedPlugins, plugin) {
				return fmt.Sprintf("line %d uses the %s plugin.", number, plugin)
			}
			forward = forward || section == "INPUT" && plugin == "forward"
		}
	}
	if !parsersOnly && !forward {
		return `it has no [INPUT] section with "Name forward". Containers send their logs to this input on port 24224.`
	}
	return ""
}

// lower is strtolower(), which changes only ASCII letters.
func lower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}
