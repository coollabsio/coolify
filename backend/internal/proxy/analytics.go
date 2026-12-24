package proxy

import (
	"errors"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
)

var composeFlags = yaml.ParseOptions{Tags: true, EmptyMaps: true}

// SaveAnalytics turns the access log of the proxy on or off in its saved Compose file: the first part of
// ConfigureTrafficAnalytics. The caller saves the setting after it. A failure leaves the saved file as it was.
func (p *Proxy) SaveAnalytics(enabled bool) error {
	before := apiwrite.ServerProxy(p.Server)
	err := p.saveAnalytics(enabled)
	if err == nil || p.U.Ctx.Err() != nil {
		return err
	}
	if p.U.Tx == nil {
		return err // The outcome of a commit is unknown.
	}
	if failed := p.U.Restart(); failed != nil {
		return errors.Join(err, failed)
	}
	if failed := p.U.Refresh(p.Server); failed != nil {
		return errors.Join(err, failed)
	}
	if failed := p.Server.Set("proxy", before); failed != nil {
		return errors.Join(err, failed)
	}
	if failed := errors.Join(p.U.Save(p.Server), p.U.Commit()); failed != nil {
		return errors.Join(err, failed)
	}
	return err
}

func (p *Proxy) saveAnalytics(enabled bool) error {
	configuration, err := p.Configuration()
	if err != nil {
		return err
	}
	if err := CheckPorts(configuration); err != nil {
		return err
	}
	if configuration, err = p.withAnalytics(configuration, enabled); err != nil {
		return err
	}
	return p.Save(configuration, "system")
}

// withAnalytics is applyTrafficAnalyticsToProxyConfiguration().
func (p *Proxy) withAnalytics(configuration string, enabled bool) (string, error) {
	document, err := yaml.ParseWith(configuration, composeFlags)
	if err != nil {
		return "", err
	}
	config, ok := document.(*php.Array)
	if !ok {
		return "", Refusal("Proxy configuration must be a YAML mapping.")
	}
	switch p.kind() {
	case Traefik:
		err = changeList(config, "traefik", "command", "Traefik commands must be a YAML list.", func(commands []any) ([]any, error) { return p.accessLog(commands, enabled) })
		if err != nil {
			return "", err
		}
		services := config.Array("services")
		services.Delete("traefik-logrotate")
		if enabled && !p.State.IsSwarm() {
			services.Set("traefik-logrotate", logRotation(p.path()))
		}
	case Caddy:
		err = changeList(config, "caddy", "volumes", "Caddy volumes must be a YAML list.", func(volumes []any) ([]any, error) {
			// Coolify owns /traffic, so an older mount with another source goes away.
			volumes = slices.DeleteFunc(slices.Clone(volumes), isTrafficVolume)
			if enabled {
				volumes = append(volumes, strings.TrimRight(p.path(), "/")+":/traffic")
			}
			return volumes, nil
		})
		if err != nil {
			return "", err
		}
	}
	return yaml.Dump(config, yaml.Options{Inline: 12, Indent: 2, EmptyList: true}), nil
}

// changeList changes a list of a service that can have a merge tag of Docker Compose. The tag stays when the list is
// unchanged or the tag is !override. Other tags such as !reset make Compose ignore the value, so a changed list has none.
func changeList(config *php.Array, service, field, problem string, change func([]any) ([]any, error)) error {
	services := nested(config, "services")
	parent := nested(services, service)
	value := parent.Get(field)
	tagged, isTagged := value.(yaml.Tagged)
	if isTagged {
		value = tagged.Value
	}
	var list *php.Array
	switch old := value.(type) {
	case nil:
		if parent.Has(field) || isTagged {
			return Refusal(problem)
		}
		list = php.NewArray()
	case yaml.EmptyMap:
		list = php.NewArray()
	case *php.Array:
		list = old
	default:
		return Refusal(problem)
	}
	changed, err := change(list.Values())
	if err != nil {
		return err
	}
	updated := php.List(changed...)
	switch {
	case isTagged && php.Identical(updated, list):
		return nil
	case isTagged && tagged.Tag == "override":
		parent.Set(field, yaml.Tagged{Tag: tagged.Tag, Value: updated})
	default:
		parent.Set(field, updated)
	}
	return nil
}

// nested gives the array at a key and makes it when there is none, as data_set() does.
func nested(array *php.Array, key string) *php.Array {
	if child := array.Array(key); child != nil {
		return child
	}
	child := php.NewArray()
	array.Set(key, child)
	return child
}

// isTrafficVolume is isCaddyTrafficVolume(), for the short and the long syntax.
func isTrafficVolume(volume any) bool {
	target := ""
	switch v := volume.(type) {
	case *php.Array:
		target = php.String(v.Get("target"))
	case string:
		if parts := strings.Split(v, ":"); len(parts) > 1 {
			target = parts[1]
		}
	}
	return strings.TrimRight(target, "/") == "/traffic"
}

func isAccessLogFlag(command any) bool {
	text, _ := command.(string)
	flag, _, _ := strings.Cut(strings.ToLower(text), "=")
	return flag == "--accesslog" || strings.HasPrefix(flag, "--accesslog.")
}

// accessLog is applyTraefikAccessLogCommands(). It replaces the access log flags of the user while traffic analytics is
// on, remembers them, and gives them back when it is off.
func (p *Proxy) accessLog(commands []any, enabled bool) ([]any, error) {
	managed := php.Strings(accessLogCommands...).Values()
	stored, isStored := []any(nil), true
	switch list := p.get(userLogs).(type) {
	case []any:
		stored = list
	case *apiwrite.Map:
		for _, key := range list.Keys() {
			stored = append(stored, list.Get(key))
		}
	default:
		isStored = false
	}
	isManaged := func(command any) bool { return slices.Contains(managed, command) }
	// The managed flags are from Coolify when it remembered the flags of the user, or when all of them are present.
	// Otherwise a flag such as --accesslog=true belongs to the user.
	if isStored || !slices.ContainsFunc(managed, func(flag any) bool { return !slices.Contains(commands, flag) }) {
		commands = slices.DeleteFunc(slices.Clone(commands), isManaged)
	}
	if enabled {
		user := slices.Clone(stored)
		for _, command := range commands {
			if isAccessLogFlag(command) && !slices.Contains(user, command) {
				user = append(user, command)
			}
		}
		commands = append(slices.DeleteFunc(slices.Clone(commands), isAccessLogFlag), managed...)
		if _, isList := p.get(userLogs).([]any); isList && len(user) == len(stored) {
			return commands, nil
		}
		return commands, p.save(userLogs, append([]any{}, user...))
	}
	if !isStored {
		return commands, nil
	}
	for _, command := range stored {
		if !slices.Contains(commands, command) {
			commands = append(commands, command)
		}
	}
	attributes := apiwrite.ServerProxy(p.Server)
	attributes.Delete(userLogs)
	if err := p.Server.Set("proxy", attributes); err != nil {
		return nil, err
	}
	return commands, p.U.Save(p.Server)
}

// logRotation is the container that rotates the access log of Traefik.
func logRotation(path string) *php.Array {
	return php.Map(
		"container_name", rotationContainer, "image", "alpine:3.24", "restart", restartMode, "network_mode", "none",
		"volumes", php.Strings(path+":/traefik"), "labels", php.Strings("coolify.managed=true"),
		// Docker Compose interpolates `$VAR`, so every `$` is escaped as `$$`.
		"entrypoint", php.Strings("/bin/sh", "-c", strings.ReplaceAll(rotationScript, "$", "$$")),
	)
}
