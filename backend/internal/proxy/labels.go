package proxy

import (
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
)

var legacyLabels = []string{
	"traefik.enable=true",
	"traefik.http.routers.traefik.entrypoints=http",
	"traefik.http.routers.traefik.service=api@internal",
	"traefik.http.services.traefik.loadbalancer.server.port=8080",
}

const lineEnd = `(?:\r\n|[\n\v\f\r]|\z)`

var (
	servicesLine = regexp.MustCompile(`(?m)^services:[ \t]*(?:#.*)?$`)
	firstService = regexp.MustCompile(`(?m)^([ \t]+)[^\s#]`)
	enableLabel  = labelLine(legacyLabels[0])
	otherLabels  = []*regexp.Regexp{labelLine(legacyLabels[1]), labelLine(legacyLabels[2]), labelLine(legacyLabels[3])}
)

// labelLine matches a list item with the label, also in quotes.
func labelLine(label string) *regexp.Regexp {
	label = regexp.QuoteMeta(label)
	return regexp.MustCompile(`(?m)^[ \t]*-[ \t]*(?:` + label + `|'` + label + `'|"` + label + `")[ \t]*` + lineEnd)
}

// removeDashboardLabels is removeLegacyTraefikDashboardExposure().
func (p *Proxy) removeDashboardLabels() (bool, error) {
	configuration, _ := p.get("last_saved_proxy_configuration").(string)
	if p.kind() != Traefik || apiwrite.Blank(configuration) {
		return false, nil
	}
	fixed := withoutDashboardLabels(configuration)
	if fixed == configuration {
		return false, nil
	}
	pairs := []any{"last_saved_proxy_configuration", fixed, "last_saved_settings", Hash(fixed)}
	if apiwrite.Blank(p.get("last_applied_settings")) {
		// The running proxy still uses the old file, so the UI must ask for a restart.
		pairs = append([]any{"last_applied_settings", Hash(configuration)}, pairs...)
	}
	return true, p.save(pairs...)
}

// withoutDashboardLabels is removeLegacyTraefikDashboardLabels(): it edits only the lines of these labels, and only
// when the user did not change them.
func withoutDashboardLabels(configuration string) string {
	parse := func(text string) (any, error) {
		document, err := yaml.ParseWith(text, yaml.ParseOptions{Tags: true})
		return yaml.WithoutTags(document), err
	}
	expected, err := parse(configuration)
	if err != nil {
		return configuration
	}
	changed := false
	for _, path := range [][]string{{"services", "traefik"}, {"services", "traefik", "deploy"}} {
		section, _ := get(expected, path...).(*php.Array)
		if section == nil {
			continue
		}
		if labels, found := withoutLegacy(section.Get("labels")); found {
			section.Set("labels", labels)
			changed = true
		}
	}
	start, end := traefikBlock(configuration)
	if !changed || start < 0 {
		return configuration
	}
	block := enableLabel.ReplaceAllStringFunc(configuration[start:end], func(line string) string {
		return strings.Replace(line, "traefik.enable=true", "traefik.enable=false", 1)
	})
	for _, label := range otherLabels {
		block = label.ReplaceAllString(block, "")
	}
	fixed := configuration[:start] + block + configuration[end:]
	if document, err := parse(fixed); err != nil || !php.Identical(document, expected) {
		return configuration
	}
	return fixed
}

func withoutLegacy(value any) (*php.Array, bool) {
	list, _ := value.(*php.Array)
	if list == nil || !list.IsList() {
		return nil, false
	}
	out, dashboard := php.NewArray(), false
	for _, item := range list.Values() {
		label, isText := item.(string)
		legacy := slices.Contains(legacyLabels, label)
		if !isText || strings.HasPrefix(label, "traefik.") && !legacy {
			return nil, false
		}
		dashboard = dashboard || label == legacyLabels[2]
		if label == legacyLabels[0] {
			out.Append("traefik.enable=false")
		} else if !legacy {
			out.Append(label)
		}
	}
	return out, dashboard
}

// traefikBlock is traefikServiceBlockRange(). start is -1 when the text has no such block.
func traefikBlock(text string) (start, end int) {
	services := servicesLine.FindStringIndex(text)
	if services == nil {
		return -1, 0
	}
	offset := services[1]
	first := firstService.FindStringSubmatch(text[offset:])
	if first == nil {
		return -1, 0
	}
	indent := regexp.QuoteMeta(first[1])
	key := regexp.MustCompile(`(?m)^` + indent + `(?:traefik|'traefik'|"traefik"):[ \t]*(?:#.*)?` + lineEnd).FindStringIndex(text[offset:])
	if key == nil {
		return -1, 0
	}
	start = offset + key[1]
	// The block ends at the next content line that is not indented deeper than the service key.
	for end = start; end < len(text); {
		line, _, _ := strings.Cut(text[end:], "\n")
		content := strings.TrimLeft(line, " \t")
		deeper, found := strings.CutPrefix(line, first[1])
		found = found && deeper != "" && (deeper[0] == ' ' || deeper[0] == '\t')
		if content != "" && !strings.ContainsRune("\r\v\f#", rune(content[0])) && !found {
			return start, end
		}
		end += len(line) + 1
	}
	return start, len(text)
}
