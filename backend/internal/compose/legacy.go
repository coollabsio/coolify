package compose

import (
	"regexp"
	"slices"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// The legacy parser is parseDockerComposeFile(), for resources with
// compose_parsing_version 1 and 2. Coolify never gives such a resource a newer
// version, because the names of its containers and volumes would change. This
// file has what its two branches share. It keeps the output of PHP, also where
// that output is odd.

// legacyDocument has every section, also an empty one.
func (t *topLevel) legacyDocument() *php.Array {
	return php.Map("services", t.services, "volumes", t.volumes, "networks", t.networks, "configs", t.configs, "secrets", t.secrets)
}

func dropNullVolumes(volumes *php.Array) *php.Array {
	return volumes.Filter(func(_, volume any) bool { return volume != nil })
}

// legacyLabels moves the labels that are no "key=value" text to the end.
func legacyLabels(section any) *php.Array {
	labels := collect(get(section, "labels"))
	isText := func(_, label any) bool { return !php.IsArray(label) && strings.Contains(php.String(label), "=") }
	kept := labels.Filter(isText)
	for _, key := range labels.Keys() {
		label := labels.Get(key)
		if isText(key, label) {
			continue
		}
		if array, ok := label.(*php.Array); ok {
			label = nil
			if array.Len() > 0 {
				label = array.Values()[0]
			}
		}
		kept.Append(php.String(key) + "=" + text(label))
	}
	return kept
}

// legacyNetworks builds the networks of a service.
func legacyNetworks(section any, network string) *php.Array {
	networks, written := php.NewArray(), collect(section)
	for _, key := range written.Keys() {
		switch value := written.Get(key).(type) {
		case string:
			networks.Set(value, nil)
		case *php.Array:
			networks.Set(key, value)
		}
	}
	networks.Set(network, nil)
	return networks
}

// declareLegacyNetworks adds the networks that a service only names to the top level.
func declareLegacyNetworks(top *topLevel, section any) {
	networks := collect(section)
	for _, name := range networks.Keys() {
		details := networks.Get(name)
		if name == "default" || php.Truthy(get(details, "aliases")) {
			continue
		}
		if slices.ContainsFunc(top.networks.Keys(), func(key any) bool {
			return looseEqual(top.networks.Get(key), name) || looseEqual(key, name)
		}) {
			continue
		}
		if php.IsString(details) || php.IsInt(details) {
			top.networks.Set(details, nil)
		}
	}
}

func declareLegacyNetwork(top *topLevel, network string) {
	top.networks.Set(network, php.Map("name", network, "external", true))
}

// legacyVariable reads one entry of the environment. value is nil for "- NAME".
func legacyVariable(key, entry any) (name string, value *string) {
	if !php.IsNumeric(key) {
		return php.String(key), ptr(text(entry))
	}
	if pair, ok := entry.(*php.Array); ok {
		if pair.Len() == 0 {
			return "", ptr("")
		}
		return php.String(pair.Keys()[0]), ptr(text(pair.Values()[0]))
	}
	name, assigned, ok := strings.Cut(php.String(entry), "=")
	if !ok {
		return name, nil
	}
	return name, &assigned
}

// legacyDefault splits "NAME:-default" at the first operator, also inside a nested reference.
func legacyDefault(value string) (name string, fallback *string) {
	for _, syntax := range [][2]string{{":-", ":"}, {"-", "-"}, {":?", ":"}, {"?", "?"}} {
		if strings.Contains(value, syntax[0]) {
			return before(value, syntax[1]), ptr(after(value, syntax[0]))
		}
	}
	return value, nil
}

var integer = regexp.MustCompile(`^[+-]?(?:0|[1-9][0-9]*)$`)

// legacyMagic is parseEnvVariable(). ok is false for a name that the parser ignores.
func legacyMagic(name string) (command, service, port string, ok bool) {
	command = magicCommand(name)
	switch strings.Count(name, "_") {
	case 2:
		return command, phpvalue.ASCIILower(afterLast(name, "_")), "", true
	case 3:
		if port = afterLast(name, "_"); !integer.MatchString(port) {
			port = ""
		}
		return command, phpvalue.ASCIILower(before(after(after(name, "SERVICE_"), "_"), "_")), port, true
	}
	return "", "", "", false
}

// legacyHost is the host of a SERVICE_FQDN_ or SERVICE_URL_ variable that the file reads.
func (p *parser) legacyHost(prefix, port string) string {
	host := p.Server.generateHost(prefix)
	if port != "" {
		host += ":" + port
	}
	return host
}

// legacySection sets what both branches write at the end of a service.
func (p *parser) legacySection(service *php.Array, labels *php.Array, containerName string, environment *php.Array) {
	if p.EscapeLabels {
		for _, key := range labels.Keys() {
			labels.Set(key, escapeDollar(labels.Get(key)))
		}
	}
	service.Set("labels", labels)
	if !php.Truthy(service.Get("restart")) {
		service.Set("restart", "unless-stopped")
	}
	service.Set("container_name", containerName)
	if volumes := service.Array("volumes"); volumes != nil {
		for _, volume := range volumes.Values() {
			forgetContentFields(volume)
		}
	}
	service.Delete("exclude_from_hc")
	service.Set("environment", environment)
}
