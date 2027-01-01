package nodestack

import (
	"regexp"
	"slices"
	"strings"

	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/nodenetwork"
)

// DomainBase is the end of the generated domains, for example "1.2.3.4.sslip.io" with "https".
type DomainBase struct{ Scheme, Host string }

// Variables are the values that Coolify makes for the stack: SERVICE_NAME_*, a URL and FQDN for each domain, and each other SERVICE_*
// value that the file uses. An existing value stays, so each one is made only once.
func (f *File) Variables(existing map[string]string, stackUUID string, base DomainBase) map[string]string {
	values := map[string]string{}
	for key, value := range existing {
		values[key] = value
	}
	keep := func(key, value string) {
		if _, ok := values[key]; !ok {
			values[key] = value
		}
	}
	setURL := func(name, path string) {
		host := strings.ReplaceAll(strings.ToLower(name), "_", "-") + "-" + strings.ToLower(stackUUID) + "." + base.Host + path
		keep("SERVICE_FQDN_"+name, host)
		keep("SERVICE_URL_"+name, base.Scheme+"://"+host)
	}
	for _, service := range f.services {
		keep(compose.NameVariable(service.name), service.name)
	}
	for _, service := range f.services {
		environment := pairs(service.Get("environment"))
		for _, key := range environment.StringKeys() {
			name, port, ok := compose.ServiceURLKey(key)
			if !ok {
				continue
			}
			path, _ := environment.Get(key).(string)
			if !strings.HasPrefix(path, "/") || path == "/" {
				path = ""
			}
			setURL(name, path)
			if port != "" { // It is the port of the container, and not a part of the public URL.
				values["SERVICE_FQDN_"+name+"_"+port] = values["SERVICE_FQDN_"+name]
				values["SERVICE_URL_"+name+"_"+port] = values["SERVICE_URL_"+name]
			}
		}
	}
	for _, key := range f.references() {
		if _, ok := values[key]; ok || strings.HasPrefix(key, "SERVICE_NAME_") {
			continue
		}
		command := compose.MagicCommand(key)
		if command == "FQDN" || command == "URL" {
			setURL(strings.TrimPrefix(key, "SERVICE_"+command+"_"), "")
		} else if value := compose.GenerateSecret(command); value != "" {
			values[key] = value
		}
	}
	return values
}

// UsesDomains tells whether the file needs a domain base.
func (f *File) UsesDomains() bool {
	for _, service := range f.services {
		if len(domainKeys(service)) > 0 {
			return true
		}
	}
	return slices.ContainsFunc(f.references(), func(key string) bool {
		return strings.HasPrefix(key, "SERVICE_URL_") || strings.HasPrefix(key, "SERVICE_FQDN_")
	})
}

type domainKey struct{ name, port, path string }

// domainKeys are the SERVICE_URL_<NAME>[_<PORT>] and SERVICE_FQDN_<NAME>[_<PORT>] keys of the service.
func domainKeys(service definition) []domainKey {
	var keys []domainKey
	environment := pairs(service.Get("environment"))
	for _, key := range environment.StringKeys() {
		if name, port, ok := compose.ServiceURLKey(key); ok {
			path, _ := environment.Get(key).(string)
			if !strings.HasPrefix(path, "/") || path == "/" {
				path = ""
			}
			keys = append(keys, domainKey{name, port, strings.TrimRight(path, "/")})
		}
	}
	return keys
}

func hostOf(fqdn string) string {
	host, _, _ := strings.Cut(fqdn, "/")
	return host
}

// routes gives one domain for each domain key. A key without a port uses port 80.
func routes(service definition, variables map[string]string) []nodenetwork.Route {
	list := []nodenetwork.Route{}
	for _, key := range domainKeys(service) {
		host := hostOf(variables["SERVICE_FQDN_"+key.name])
		if host == "" {
			continue
		}
		scheme, _, _ := strings.Cut(variables["SERVICE_URL_"+key.name], "://")
		route := nodenetwork.Route{Scheme: scheme, Host: host, Port: 80, Path: key.path}
		if key.port != "" {
			route.Port = int64(php.Int(key.port))
		}
		if at := routeAt(list, route.Host, route.Path); at >= 0 {
			list[at] = route
		} else {
			list = append(list, route)
		}
	}
	return list
}

func routeAt(list []nodenetwork.Route, host, path string) int {
	return slices.IndexFunc(list, func(r nodenetwork.Route) bool { return r.Host == host && r.Path == path })
}

// VariablesForRoutes changes the URL and the FQDN of each name of the service after a user changed its domains. A name follows the route
// with its host and path, or else the route at the same position when the number of routes is the same.
func (f *File) VariablesForRoutes(name string, variables map[string]string, previous, current []nodenetwork.Route) {
	service, _ := f.service(name)
	for _, key := range domainKeys(service) {
		host := hostOf(variables["SERVICE_FQDN_"+key.name])
		position := routeAt(previous, host, key.path)
		if host == "" || position < 0 {
			continue
		}
		at := routeAt(current, host, key.path)
		if at < 0 && len(current) == len(previous) {
			at = position
		}
		if at < 0 {
			continue
		}
		suffixes := []string{key.name}
		if key.port != "" {
			suffixes = append(suffixes, key.name+"_"+key.port)
		}
		for _, suffix := range suffixes {
			variables["SERVICE_FQDN_"+suffix] = current[at].Host + current[at].Path
			variables["SERVICE_URL_"+suffix] = current[at].URL()
		}
	}
}

// walk calls visit for each scalar of the services, but not for the content of a file mount.
func (f *File) walk(visit func(key, value any)) {
	var down func(array *php.Array)
	down = func(array *php.Array) {
		for _, key := range array.Keys() {
			if nested, ok := array.Get(key).(*php.Array); ok {
				down(nested)
			} else {
				visit(key, array.Get(key))
			}
		}
	}
	for _, service := range f.services {
		copied := php.CloneValue(service.Array).(*php.Array)
		if volumes, ok := copied.Get("volumes").(*php.Array); ok {
			for _, volume := range volumes.Values() {
				if volume, ok := volume.(*php.Array); ok {
					volume.Delete("content")
				}
			}
		}
		down(copied)
	}
}

var (
	defaultValue    = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*):?-([^${}]*)\}`)
	magicReference  = regexp.MustCompile(`\$\{?(SERVICE_[A-Za-z0-9_]+)`)
	variableName    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*`)
	expression      = regexp.MustCompile(`(?s)^([A-Za-z_][A-Za-z0-9_]*)(?:(:?[-+?])(.*))?$`)
	secretReference = regexp.MustCompile(`SERVICE_(?:PASSWORD|BASE64|REALBASE64|HEX|USER)`)
)

// defaults are the values of "${NAME:-value}" and "${NAME-value}". The first one in the file is the value of the name in every service,
// because Docker Compose has one .env file. A default with a variable in it does not count.
func (f *File) defaults() map[string]string {
	defaults := map[string]string{}
	f.walk(func(_, value any) {
		text, ok := value.(string)
		if !ok {
			return
		}
		for _, at := range defaultValue.FindAllStringSubmatchIndex(text, -1) {
			name := text[at[2]:at[3]]
			if at[0] > 0 && text[at[0]-1] == '$' || strings.HasPrefix(name, "SERVICE_") {
				continue
			}
			if _, exists := defaults[name]; !exists {
				defaults[name] = text[at[4]:at[5]]
			}
		}
	})
	return defaults
}

// references are the SERVICE_* names in the keys and values of the services, in order.
func (f *File) references() []string {
	var names []string
	f.walk(func(key, value any) {
		text, _ := value.(string)
		for _, text := range []string{php.String(key), text} {
			for _, match := range magicReference.FindAllStringSubmatch(strings.ReplaceAll(text, "$$", ""), -1) {
				if !slices.Contains(names, match[1]) {
					names = append(names, match[1])
				}
			}
		}
	})
	return names
}

// interpolate resolves variables as Docker Compose does: "$$" is "$", and the forms are $NAME, ${NAME}, ${NAME:-default},
// ${NAME-default}, ${NAME:+other}, ${NAME+other} and ${NAME:?error}.
func interpolate(value string, variables map[string]string) string {
	var out strings.Builder
	for i := 0; i < len(value); i++ {
		if value[i] != '$' || i+1 == len(value) {
			out.WriteByte(value[i])
			continue
		}
		rest := value[i+1:]
		if rest[0] == '$' {
			out.WriteByte('$')
			i++
		} else if rest[0] == '{' {
			end := closingBrace(rest)
			if end < 0 {
				out.WriteString(value[i:])
				break
			}
			out.WriteString(expand(rest[1:end], variables))
			i += end + 1
		} else if name := variableName.FindString(rest); name != "" {
			out.WriteString(variables[name])
			i += len(name)
		} else {
			out.WriteByte('$')
		}
	}
	return out.String()
}

// closingBrace finds the end of the brace that text starts with, or -1.
func closingBrace(text string) int {
	depth := 0
	for i := range len(text) {
		switch text[i] {
		case '{':
			depth++
		case '}':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}

func expand(text string, variables map[string]string) string {
	match := expression.FindStringSubmatch(text)
	if match == nil {
		return ""
	}
	value, set := variables[match[1]]
	switch match[2] {
	case ":-":
		if value == "" {
			return interpolate(match[3], variables)
		}
	case "-":
		if !set {
			return interpolate(match[3], variables)
		}
	case ":+", "+":
		if !set || value == "" && match[2] == ":+" {
			return ""
		}
		return interpolate(match[3], variables)
	}
	return value
}

// resolve interpolates a text and trims it. Another value stays as it is.
func resolve(value any, variables map[string]string) any {
	if text, ok := value.(string); ok {
		return strings.TrimSpace(interpolate(text, variables))
	}
	return value
}

// pairs reads an environment or build args as a map, or as a list of "KEY=value". A key without a value is nil: it takes the value of the
// variable with its name.
func pairs(raw any) *php.Array {
	result := php.NewArray()
	array, _ := raw.(*php.Array)
	for _, key := range array.Keys() {
		name, value := php.String(key), array.Get(key)
		if _, isIndex := key.(int); isIndex {
			assignment := php.String(value)
			text, assigned, ok := strings.Cut(assignment, "=")
			name, value = text, nil
			if ok {
				value = assigned
			}
		}
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		switch typed := value.(type) {
		case nil:
		case bool:
			value = "false"
			if typed {
				value = "true"
			}
		default:
			value = php.String(value)
		}
		result.Set(name, value)
	}
	return result
}

func resolvePairs(raw any, variables map[string]string) map[string]string {
	array, resolved := pairs(raw), map[string]string{}
	for _, key := range array.StringKeys() {
		if value, ok := array.Get(key).(string); ok {
			resolved[key] = interpolate(value, variables)
		} else {
			resolved[key] = variables[key]
		}
	}
	return resolved
}

// secretArgs are the build args whose value is a generated secret. The build gets them as BuildKit secrets, so they are not in the
// history of the image.
func (d definition) secretArgs() []string {
	build, _ := d.Get("build").(*php.Array)
	args := pairs(build.Get("args"))
	return slices.DeleteFunc(args.StringKeys(), func(key string) bool {
		value, ok := args.Get(key).(string)
		if !ok {
			value = key
		}
		return !secretReference.MatchString(value)
	})
}
