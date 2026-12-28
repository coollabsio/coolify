package compose

import (
	"regexp"
	"slices"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// parser is the state of one parse. Exactly one of service and application is set.
type parser struct {
	*Resource
	service     *Service
	application *Application

	pullRequest     int  // 0 for the resource itself
	keepsRows       bool // the parse of a pull request file changes no row of the application
	isPublicPreview bool // the preview gets no production values

	magic             *php.Array // the SERVICE_ variables that the Compose file reads
	comments          map[string]string
	loaded            []Variable // the environment_variables relation that Eloquent keeps in memory
	targetValues      map[string]string
	mounted           []*File
	ownPreviewVolumes []string
	composeForgotten  bool

	savingPart  *Part // the part whose new image is not in the database yet
	storedImage *string
}

// readServices returns the services of the document. ok is false when PHP parses nothing.
func (p *parser) readServices() (document any, services *php.Array, ok bool) {
	p.Warnings = nil
	if !php.Truthy(p.ComposeRaw) {
		return nil, nil, false
	}
	document, err := ParseDocument(p.ComposeRaw)
	if err != nil {
		return nil, nil, false
	}
	section, exists := lookup(document, "services")
	if !exists {
		section = php.NewArray()
	}
	services, ok = section.(*php.Array)
	return document, services, ok
}

func checkServiceSection(service any) {
	if service != nil && !php.IsArray(service) {
		failAs("TypeError", "isDatabaseImage(): Argument #2 ($serviceConfig) must be of type ?array, "+kindOf(service)+" given")
	}
}

// kindOf is the name of a scalar type in the messages of PHP.
func kindOf(value any) string {
	switch value := value.(type) {
	case bool:
		return php.EncodeJSON(value)
	case int:
		return "int"
	case float64:
		return "float"
	}
	return "string"
}

// declareNetworkVariables is ensureComposeNetworkNameVariables().
func (p *parser) declareNetworkVariables(networks *php.Array) {
	for _, network := range networks.Values() {
		name, _ := get(network, "name").(string)
		match := onlyNetworkVariable.FindStringSubmatch(name)
		if match == nil || isCoolifyVariable(match[1]) || (match[2] == "-" && !dockerName.MatchString(match[3])) {
			continue
		}
		value := ""
		if match[2] == "-" {
			value = match[3]
		}
		p.firstOrAdd(match[1], newVariable{value: &value})
	}
}

// serviceNames is generateDockerComposeServiceName(): SERVICE_NAME_<service>=<service>.
func serviceNames(services *php.Array, pullRequest int) *php.Array {
	names := php.NewArray()
	for _, name := range services.StringKeys() {
		names.Set("SERVICE_NAME_"+strings.ToUpper(normalizeServiceName(name)), previewName(name, pullRequest))
	}
	return names
}

// composeService is the parse of one Compose service.
type composeService struct {
	name        string
	section     any // the service in the Compose file
	image       string
	networkMode bool
	labels      *php.Array
	environment *php.Array
	provided    *php.Array // the COOLIFY_ variables
	volumes     *php.Array
	networks    *php.Array
	logging     any
}

func (p *parser) readService(name string, section any) *composeService {
	return &composeService{
		name: name, section: section, image: getText(section, "image"),
		networkMode: !isNull(section, "network_mode"),
		labels:      labelList(collect(get(section, "labels"))),
		environment: environmentOf(section),
		provided:    php.NewArray(),
		logging:     get(section, "logging"),
	}
}

// labelList turns the mapping syntax into "key=value" items.
func labelList(labels *php.Array) *php.Array {
	if !isAssociative(labels) {
		return labels
	}
	list := php.NewArray()
	for _, key := range labels.Keys() {
		list.Append(php.String(key) + "=" + text(labels.Get(key)))
	}
	return list
}

// joinNetworks builds the networks of the service. aliases is null for a network without aliases.
func (s *composeService) joinNetworks(top *topLevel, network string, aliases any) {
	s.networks = php.NewArray()
	if s.networkMode {
		return
	}
	section := collect(get(s.section, "networks"))
	for _, key := range section.Keys() {
		switch value := section.Get(key).(type) {
		case string:
			s.networks.Set(value, nil)
		case nil, *php.Array:
			s.networks.Set(key, value)
		case int, float64: // PHP compares the value with a Collection
			failAs("ErrorException", `Object of class Illuminate\Support\Collection could not be converted to `+kindOf(value))
		}
	}
	s.networks.Set(network, aliases)
	top.networks.Set(network, php.Map("name", network, "external", true))
}

// declareVariables adds the variables that the environment of the service reads.
func (p *parser) declareVariables(s *composeService) {
	section := collect(get(s.section, "environment"))
	var passthrough []string
	for _, key := range section.Keys() {
		value := section.Get(key)
		if item, ok := value.(string); ok && php.IsNumeric(key) && !strings.Contains(item, "=") {
			passthrough = append(passthrough, item)
		} else if value == nil && !php.IsNumeric(key) {
			passthrough = append(passthrough, php.String(key))
		}
	}
	normal := s.environment.Filter(func(key, value any) bool {
		return !p.magic.Has(key) && !strings.HasPrefix(text(value), "SERVICE_")
	})
	for _, key := range normal.StringKeys() {
		p.declareVariable(s, key, text(normal.Get(key)), slices.Contains(passthrough, key))
	}
}

// declare is firstOrCreate(). The parse of a pull request file only reads the rows.
func (p *parser) declare(key string, attributes newVariable) *Variable {
	if p.keepsRows {
		return p.variable(key, false)
	}
	return p.firstOrAdd(key, attributes)
}

func (p *parser) comment(key string) *string {
	if comment, ok := p.comments[key]; ok {
		return &comment
	}
	return nil
}

func (p *parser) isPreviewMagic(name string) bool { return p.pullRequest != 0 && p.magic.Has(name) }

func (p *parser) declareVariable(s *composeService, key, value string, isPassthrough bool) {
	comment := p.comment(key)
	if value == "" && isPassthrough && !isCoolifyVariable(key) {
		p.declare(key, newVariable{comment: comment})
		return
	}
	reference, hasBraces := balancedBraces(value, 0)
	split, hasOperator := splitOperator(reference.content)
	isRequired := strings.Contains(split.operator, "?")
	for _, name := range referencedVariables(value) {
		if strings.HasPrefix(name, "SERVICE_") || isCoolifyVariable(name) ||
			(p.service != nil && strings.HasPrefix(value, "$") && isRequired && name == split.variable) {
			continue
		}
		if variable := p.declare(name, newVariable{}); !p.keepsRows {
			p.setRequired(variable, isRequiredIn(&p.ComposeRaw, name))
		}
	}
	switch {
	case p.service != nil && strings.HasPrefix(variableName(value), "SERVICE_"):
		p.setVariable(key, newVariable{value: &value, comment: comment})
	case p.application != nil && strings.HasPrefix(value, "$SERVICE_"):
		p.declare(key, newVariable{value: &value})
	case !strings.HasPrefix(value, "$") || readsCoolifyVariable(value):
	case key == variableName(value):
		p.declare(key, newVariable{comment: comment})
	case !hasBraces:
		p.declareBareReference(s, value, comment)
	case !hasOperator:
		if !p.isPreviewMagic(reference.content) {
			p.declare(reference.content, newVariable{comment: comment})
		}
	default:
		if !p.isPreviewMagic(split.variable) {
			attributes := newVariable{comment: comment, required: isRequired}
			// A service gets the default later, in fillBareDefaults.
			if (p.service != nil && isRequired) || (p.application != nil && strings.Contains(split.operator, "-")) {
				attributes.value = &split.operand
			}
			p.declare(split.variable, attributes)
		}
		p.declareNested(split.operand)
	}
}

// declareNested adds the variables in the default of another variable, for example "${A:-${B:-c}}".
func (p *parser) declareNested(operand string) {
	if !strings.Contains(operand, "${") {
		return
	}
	for position := 0; position < len(operand); {
		reference, ok := balancedBraces(operand, position)
		if !ok {
			return
		}
		position = reference.end + 1
		name := reference.content
		var attributes newVariable
		if split, ok := splitOperator(name); ok {
			name = split.variable
			if strings.Contains(split.operator, "-") {
				attributes.value = &split.operand
			}
		}
		if !isServiceURLKey(name) && !p.isPreviewMagic(name) {
			p.declare(name, attributes)
		}
	}
}

// declareBareReference handles "$NAME" and a reference without its closing brace.
func (p *parser) declareBareReference(s *composeService, value string, comment *string) {
	content := variableName(value)
	for _, syntax := range []struct {
		operator, separator string
		required            bool
	}{{":-", ":", false}, {"-", "-", false}, {":?", ":", true}, {"?", "?", true}} {
		if strings.Contains(value, syntax.operator) {
			operand := after(content, syntax.operator)
			p.declare(before(content, syntax.separator), newVariable{value: &operand, required: syntax.required, comment: comment})
			return
		}
	}
	variable := p.declare(content, newVariable{comment: comment})
	if !p.isPublicPreview {
		var stored any
		if variable != nil {
			stored = phpvalue.Nullable(variable.Value)
		}
		s.environment.Set(content, stored)
	}
}

// provide adds a COOLIFY_ variable that the user did not define.
func (p *parser) provide(s *composeService, key, value string) {
	if !p.hasLoadedVariable(key) {
		s.provided.Set(key, value)
	}
}

// provideDefaults is coolifyDefaultEnvironmentVariables().
func (p *parser) provideDefaults(s *composeService) {
	if !p.IncludeDefaults {
		return
	}
	for _, variable := range p.defaultVariables() {
		if !p.hasLoadedVariable(variable[0]) && !s.environment.Has(variable[0]) {
			s.provided.Set(variable[0], escapeDollar(variable[1]))
		}
	}
}

func (r *Resource) defaultVariables() [][2]string {
	return [][2]string{
		{"COOLIFY_APP_NAME", r.Name}, {"COOLIFY_PROJECT_NAME", r.Project},
		{"COOLIFY_ENVIRONMENT_NAME", r.Environment}, {"COOLIFY_SERVER_IP", r.Server.IP},
	}
}

// provideDomains adds a variable with one value for each domain.
func (s *composeService) provideDomains(key string, domains []string, value func(string) string) {
	var values []string
	for _, domain := range domains {
		values = append(values, value(domain))
	}
	s.provided.Set(key, strings.Join(values, ","))
}

func hasDomain(domains []string) bool { return strings.Join(domains, "") != "" }

// fillEnvironment gives the empty variables their stored value and resolves shared variables.
func (p *parser) fillEnvironment(s *composeService) {
	filled := php.NewArray()
	for _, key := range s.environment.Keys() {
		name, value := php.String(key), s.environment.Get(key)
		if strings.HasPrefix(name, "SERVICE_FQDN_") {
			continue
		}
		isStored := false
		if value == "" && (p.pullRequest == 0 || !strings.HasPrefix(name, "SERVICE_URL_")) {
			variable := p.variable(name, p.pullRequest != 0)
			if variable != nil && p.isPublicPreview && p.hasSameValue(variable, p.variable(name, false)) {
				variable = nil
			}
			if variable != nil && phpvalue.OrEmpty(variable.Value) != "" {
				value, isStored = *variable.Value, true
			}
		}
		if assigned, ok := value.(string); ok && strings.Contains(assigned, "{{") && (isStored || !p.isPublicPreview) {
			value = p.resolveShared(phpvalue.Trim(assigned))
		}
		filled.Set(key, value)
	}
	s.environment = filled
}

// hasSameValue is EnvironmentVariable::hasSameValueAs().
func (p *parser) hasSameValue(variable, other *Variable) bool {
	if other == nil {
		return false
	}
	resolve := func(value *string) *string {
		if phpvalue.OrEmpty(value) == "" {
			return value
		}
		return ptr(p.resolveShared(WithoutEdgeLineBreaks(*value)))
	}
	return sameText(variable.Value, other.Value) || sameText(resolve(variable.Value), resolve(other.Value))
}

// document builds the service for the generated Compose file.
func (s *composeService) document(containerName string) *php.Array {
	service := collect(s.section)
	service.Delete("exclude_from_hc")
	restart := getText(s.section, "restart")
	if isNull(s.section, "restart") {
		restart = "unless-stopped"
	}
	service.Set("container_name", containerName)
	service.Set("restart", restart)
	service.Set("labels", s.labels)
	return service
}

func setIfFilled(service *php.Array, key string, value *php.Array) {
	if value.Len() > 0 {
		service.Set(key, value)
	}
}

// setOrRemove sets a list of the service, or removes it when it is empty.
func setOrRemove(service *php.Array, key string, value *php.Array) {
	if value.Len() > 0 {
		service.Set(key, value)
	} else {
		service.Delete(key)
	}
}

var (
	coolifyFile    = regexp.MustCompile(`^(?:(?:\./)?\.coolify\.[A-Za-z0-9._-]+\.env\n?|(?:\./)?\.env)$`)
	unsafeFileName = regexp.MustCompile(`[^A-Za-z0-9._-]`)
)

// environmentFiles is composeEnvFilesWithServiceEnvironmentFile().
func environmentFiles(entries any, service string) *php.Array {
	files := php.NewArray()
	for _, entry := range collect(entries).Values() {
		path := entry
		if long, ok := entry.(*php.Array); ok {
			path = long.Get("path")
		}
		isKnown := slices.ContainsFunc(files.Values(), func(other any) bool { return looseEqual(entry, other) })
		if !isKnown && !coolifyFile.MatchString(text(path)) {
			files.Append(entry)
		}
	}
	files.Append(EnvironmentFile(service))
	return files
}

// EnvironmentFile is the name of the file with the variables of one Compose service.
func EnvironmentFile(service string) string {
	return ".coolify." + unsafeFileName.ReplaceAllString(service, "_") + ".env"
}

// finish writes the generated Compose file, and drops the given volume fields from the source, which is written only when it has one.
func (p *parser) finish(document *php.Array, source string, fields []string) {
	generated, saved := dumpDocument(document), p.ComposeRaw
	if p.composeForgotten && phpvalue.OrEmpty(p.Compose) == generated {
		// Eloquent sees no change, so the column stays empty until the next parse.
		p.Compose = nil
	} else {
		p.Compose = &generated
	}
	p.composeForgotten = false
	if cleaned, ok := withoutVolumeFields(source, fields); ok {
		p.ComposeRaw = cleaned
	}
	columns := Columns{{"docker_compose", &generated}}
	if p.ComposeRaw != saved {
		columns = append(columns, Column{"docker_compose_raw", ptr(p.ComposeRaw)})
	}
	p.record(Updated, columns)
}

// addSections adds the parsed networks, ports, volumes, environment and logging.
func (s *composeService) addSections(service, ports, names *php.Array, legacyNulls []Variable) {
	if !s.networkMode {
		service.Set("networks", s.networks)
	}
	setOrRemove(service, "ports", ports)
	setOrRemove(service, "volumes", s.volumes)
	if s.environment.Len() > 0 || s.provided.Len() > 0 {
		preserveLegacyNulls(s.environment, legacyNulls)
		service.Set("environment", s.environment.Merge(s.provided, names))
	}
	if php.Truthy(s.logging) {
		service.Set("logging", s.logging)
	}
}

func (p *parser) withManagedLabels(labels, managed *php.Array) *php.Array {
	labels = labels.Merge(managed)
	if p.EscapeLabels {
		for _, key := range labels.Keys() {
			labels.Set(key, escapeDollar(labels.Get(key)))
		}
	}
	return labels
}

func (s *Server) resolver(own *string) string {
	resolver := s.CertificateResolver
	if !blank(own) {
		resolver = *own
	}
	if resolver == "none" {
		return ""
	}
	return resolver
}
