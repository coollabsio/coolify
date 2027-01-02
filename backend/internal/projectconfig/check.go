package projectconfig

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/composestore"
	"app/internal/domains"
	"app/internal/envvars"
	"app/internal/export"
	"app/internal/phpvalue"
	"app/internal/secretmanager"
	"app/internal/sqltext"
	"app/internal/storages"
	"app/models"
)

// check adds the problems of one resource: its server, the rights of the actor, and the rules of its type.
func (c *Context) check(d Desired, current *export.Stored, p *Plan) error {
	servers, err := c.serversNamed(d.Entry.Get("server"))
	if err != nil {
		return err
	}
	base := "resources." + d.Key
	if name, _ := d.Entry.Get("server").(string); name == "" {
		p.Errors.add(base+".server", "Add the name of the server, or choose a server for the link.")
	} else if len(servers) == 0 {
		p.Errors.add(base+".server", `No server is named "%s" in this team.`, name)
	} else if len(servers) > 1 {
		p.Errors.add(base+".server", `More than one server is named "%s". Rename one of them.`, name)
	} else if servers[0].IsTransferredAway() {
		p.Errors.add(base+".server", `Server "%s" was transferred to another Coolify instance.`, name)
	}
	if err := c.rights(base, d, p); err != nil {
		return err
	}
	v := &checker{Context: c, Desired: d, base: base, current: current, errs: &p.Errors}
	if len(servers) == 1 {
		v.server = servers[0]
	}
	switch d.kind() {
	case "application":
		return v.application()
	case "service":
		return v.service()
	}
	return v.database()
}

func (c *Context) serversNamed(name any) ([]*models.Server, error) {
	wanted, ok := name.(string)
	if !ok {
		return nil, nil
	}
	return models.ListOwned[models.Server](c.Ctx, c.Link.Team, "id", "name=$2", wanted)
}

// rights checks that the actor can place resources on each server and use the credentials of the team.
func (c *Context) rights(base string, d Desired, p *Plan) error {
	if !c.Actor {
		return nil
	}
	type place struct {
		path string
		name any
	}
	places := []place{{"server", d.Entry.Get("server")}}
	for i, e := range cast(d.Entry.Get("additional_servers")) {
		name := e.value
		if isArray(name) {
			name = get(name, "server")
		}
		places = append(places, place{fmt.Sprintf("additional_servers.%d.server", i), name})
	}
	for _, one := range places {
		servers, err := c.serversNamed(one.name)
		if err != nil {
			return err
		}
		if len(servers) == 0 {
			continue
		}
		server, err := models.Record(c.Ctx, servers[0])
		if err != nil {
			return err
		}
		if err := c.Authorize("placeResource", &apiwrite.Resource{Record: server}); apiwrite.IsDenied(err) {
			p.Errors.add(base+"."+one.path, "You cannot place resources on this server.")
		} else if err != nil {
			return err
		}
	}
	if c.P.CanUseTeamCredentials() {
		return nil
	}
	for _, path := range credentialPaths(d.Entry) {
		p.Errors.add(base+"."+path, "Using team credentials needs write access to the whole team.")
	}
	return nil
}

// sharedReferences checks that the actor can read each shared variable that the file adds to a resource. The jobs that
// apply the plan have no user to check. The references in the saved values of the resource stay allowed. The export reads
// a value that the file does not manage yet as "required", so the check needs the saved values.
func (c *Context) sharedReferences(d Desired, current *export.Stored, p *Plan) error {
	if !c.Actor {
		return nil
	}
	project, err := models.Value[models.Project, string](c.Ctx, "uuid", "id=$1", c.Link.Environment.ProjectID)
	if err != nil {
		return err
	}
	owner := envvars.PlaceOf(c.Unit, c.Link.Team, project, c.Link.Environment.UUID)
	add := func(path string, err error) error {
		refused, ok := errors.AsType[*apiwrite.ValidationError](err)
		if !ok {
			return err
		}
		p.Errors.add("resources."+d.Key+"."+path, "%s", refused.Message)
		return nil
	}
	for _, e := range cast(d.Entry.Get("env")) {
		production, preview, err := c.savedValues(current, e.key)
		if err != nil {
			return err
		}
		if err := add("env."+e.key, owner.AuthorizeReferences(production, writtenValue(e.value), "value", envvars.AllowWithoutUser)); err != nil {
			return err
		}
		if err := add("env."+e.key+".preview", owner.AuthorizeReferences(preview, writtenValue(get(e.value, "preview")), "value", envvars.AllowWithoutUser)); err != nil {
			return err
		}
	}
	if source, ok := d.Entry.Get("compose").(string); ok {
		before := ""
		if current != nil && current.Type() == "service" {
			before = current.Column("docker_compose_raw")
		}
		return add("compose", owner.AuthorizeComposeReferences(before, source, envvars.AllowWithoutUser))
	}
	return nil
}

// savedValues are the production and the preview value of a variable of the resource. Without a saved preview, the preview
// follows production.
func (c *Context) savedValues(current *export.Stored, key string) (production, preview string, err error) {
	if current == nil {
		return "", "", nil
	}
	rows, err := models.List[models.EnvironmentVariable](c.Ctx, "is_preview", "resourceable_type=$1 AND resourceable_id=$2 AND key=$3", current.Class(), current.ID(), key)
	if err != nil {
		return "", "", err
	}
	for _, row := range rows {
		value, err := envvars.Value(c.Unit, row)
		if err != nil {
			return "", "", err
		}
		preview = phpvalue.OrEmpty(value)
		if !row.IsPreview {
			production = preview
		}
	}
	return production, preview, nil
}

// writtenValue is the value that a variable of the file gets.
func writtenValue(variable any) string {
	if ref, ok := get(variable, "ref").(string); ok {
		return "{{" + ref + "}}"
	}
	if value, ok := variable.(string); ok {
		return value
	}
	return apiwrite.String(get(variable, "value"))
}

func credentialPaths(entry *apiwrite.Map) []string {
	var paths []string
	for _, kind := range credentialKinds {
		if get(entry, "source", kind) != nil {
			paths = append(paths, "source."+kind)
		}
	}
	if sources := entry.Get("secret_manager"); isArray(sources) && !isList(sources) {
		if get(sources, "token") != nil {
			paths = append(paths, "secret_manager.token")
		}
	} else {
		for _, e := range entries(sources) {
			if get(e.value, "token") != nil {
				paths = append(paths, "secret_manager."+e.key+".token")
			}
		}
	}
	for i, e := range cast(entry.Get("backups")) {
		if get(e.value, "s3_storage") != nil {
			paths = append(paths, fmt.Sprintf("backups.%d.s3_storage", i))
		}
	}
	for _, e := range cast(entry.Get("storage_backups")) {
		if get(e.value, "s3_storage") != nil {
			paths = append(paths, "storage_backups."+e.key+".s3_storage")
		}
	}
	return paths
}

// checker is the validate() of the adapters.
type checker struct {
	*Context
	Desired
	base    string
	current *export.Stored
	server  *models.Server // nil without exactly one server of the name.
	errs    *Problems
}

func (v *checker) add(path, message string, args ...any) {
	v.errs.add(v.base+"."+path, message, args...)
}

// place finds the destination that the entry names, and explains when there is none.
func (v *checker) place() (*apiwrite.Record, error) {
	if v.server == nil {
		return nil, nil
	}
	all, err := v.destinations(v.server)
	if err != nil {
		return nil, err
	}
	network := v.Entry.Get("destination")
	if network == nil && len(all) == 1 {
		return all[0], nil
	}
	var networks []string
	for _, one := range all {
		if network != nil && one.Text("network") == apiwrite.String(network) {
			return one, nil
		}
		networks = append(networks, one.Text("network"))
	}
	name, list := v.server.Name, strings.Join(sortTexts(networks), ", ")
	switch {
	case list == "":
		v.add("destination", `Server "%s" has no Docker destination. Add one in Coolify first.`, name)
	case network == nil:
		v.add("destination", `Server "%s" has more than one destination. Add "destination" with one of: %s.`, name, list)
	default:
		v.add("destination", `Server "%s" has no destination with network "%s". Use one of: %s.`, name, apiwrite.String(network), list)
	}
	return nil, nil
}

func (c *Context) destinations(server *models.Server) ([]*apiwrite.Record, error) {
	all, err := c.List("standalone_docker", "id", "server_id=$1", server.ID)
	if err != nil {
		return nil, err
	}
	swarm, err := c.List("swarm_docker", "id", "server_id=$1", server.ID)
	return append(all, swarm...), err
}

var credentialLabels = map[string]string{
	"github_app": "GitHub app", "gitlab_app": "GitLab app", "gitea_app": "Gitea app", "deploy_key": "private key", "s3_storage": "S3 storage", "integration_token": "integration token",
}

// credential is NamedCredentials: the one credential with a name, or the reason why there is none.
func (c *Context) credential(kind, name string) (*apiwrite.Record, string, error) {
	model, where := kind, sqltext.SQL("name=$1 AND team_id=$2")
	switch kind {
	case "deploy_key":
		model = "private_key"
	case "github_app", "gitea_app":
		where = "name=$1 AND (team_id=$2 OR is_system_wide)"
	case "gitlab_app":
		where = "name=$1 AND (team_id=$2 OR is_system_wide) AND NOT is_public"
	}
	found, err := c.List(model, "id", where, name, c.Link.Team)
	if err != nil {
		return nil, "", err
	}
	// A credential of the team wins over a system-wide app with the same name.
	own := slices.DeleteFunc(slices.Clone(found), func(r *apiwrite.Record) bool { return apiwrite.Int(r.Raw("team_id")) != c.Link.Team })
	if len(own) > 0 {
		found = own
	}
	switch label := credentialLabels[kind]; len(found) {
	case 1:
		return found[0], "", nil
	case 0:
		return nil, fmt.Sprintf(`No %s named "%s" is available to this team.`, label, name), nil
	default:
		return nil, fmt.Sprintf(`%d %ss are named "%s". Give one of them another name in Coolify.`, len(found), label, name), nil
	}
}

func (v *checker) application() error {
	pack := get(v.Entry, "build", "pack")
	if pack == nil {
		v.add("build.pack", "Add the build pack.")
	} else if pack == "dockerimage" && !apiwrite.Filled(get(v.Entry, "image", "name")) {
		v.add("image.name", "Add the image name of the Docker image application.")
	}
	destination, err := v.place()
	if err != nil {
		return err
	}
	if err := v.gitSource(); err != nil {
		return err
	}
	if err := v.sources(); err != nil {
		return err
	}
	var volumes []string
	if pack != "dockercompose" {
		v.containers(nil, false)
		volumes = []string{}
		for _, e := range cast(v.Entry.Get("storages")) {
			volumes = append(volumes, e.key)
		}
	} else {
		for _, key := range []string{"storages", "files"} {
			if apiwrite.Filled(v.Entry.Get(key)) && !isEmpty(v.Entry.Get(key)) {
				v.add(key, "Declare the volumes and file mounts of a Docker Compose application in its Compose file.")
			}
		}
	}
	if err := v.volumeBackups(volumes); err != nil {
		return err
	}
	for i, e := range cast(v.Entry.Get("additional_servers")) {
		name := e.value
		if isArray(name) {
			name = get(name, "server")
		}
		servers, err := v.serversNamed(name)
		if err != nil {
			return err
		}
		if len(servers) != 1 {
			v.add(fmt.Sprintf("additional_servers.%d.server", i), "Use the name of exactly one server of this team.")
		}
	}
	for _, e := range cast(v.Entry.Get("files")) {
		if _, err := storages.MountPath(e.key, "file mount path"); err != nil {
			v.errs.add(v.base+".files."+e.key, "%s", err.Error())
		}
	}
	return v.columns(destination)
}

var secretRules = []string{"manual_webhook_secret_github", "manual_webhook_secret_gitlab", "manual_webhook_secret_bitbucket", "manual_webhook_secret_gitea"}

// columns applies the rules of the API to the columns that the file gives.
func (v *checker) columns(destination *apiwrite.Record) error {
	fields := export.Fields("application")
	values, settings, app := apiwrite.M(), v.New("application_setting"), v.New("application")
	paths := map[string]string{"domains": "domains"}
	for _, f := range fields {
		value, found := find(v.Entry, f.Path)
		if !found {
			value = f.Default
		}
		if value = toStored(f, castTo(f.Type, value)); value != nil {
			values.Set(f.Column, value)
		}
		record := app
		if f.Table == "application_settings" {
			record = settings
		}
		record.SetRaw(f.Column, value)
		paths[f.Column] = f.Path
	}
	values.Delete("docker_compose_domains")
	if list := get(v.Entry, "compose", "domains"); list != nil {
		values.Set("docker_compose_domains", list)
		for _, e := range entries(list) {
			value := get(e.value, "domain")
			if apiwrite.Blank(value) {
				continue
			}
			path := "compose.domains." + e.key + ".domain"
			domain, ok := value.(string)
			if !ok {
				v.add(path, "The domains field must be a string.")
				continue
			}
			for _, message := range compose.DomainErrors(domain) {
				v.add(path, "%s", message)
			}
		}
	}
	wanted := texts(cast(v.Entry.Get("domains")))
	if len(wanted) > 0 {
		values.Set("domains", strings.Join(wanted, ","))
	}
	var rules []apiwrite.FieldRules
	for _, rule := range application.SharedRules() {
		if !values.Has(rule.Name) || slices.Contains(secretRules, rule.Name) {
			continue
		}
		if rule.Name == "build_pack" {
			rule = apiwrite.F("build_pack", "in:nixpacks,railpack,static,dockerfile,dockercompose,dockerimage")
		}
		rules = append(rules, rule)
	}
	errs := apiwrite.Input{Map: values}.Validate(nil, rules...)
	for _, column := range errs.Fields() {
		path := column
		if known := paths[column]; known != "" {
			path = known
		}
		v.errs.add(v.base+"."+path, "%s", errs.FirstOf(column))
	}
	if !errs.Any() {
		if err := v.scaling(app, settings, destination); err != nil {
			return err
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	except := ""
	if v.current != nil {
		except = v.current.UUID()
	} else if existing, err := models.Load[models.Application](v.Ctx, "environment_id=$1 AND config_key=$2", v.Link.Environment.ID, v.Key); err != nil {
		return err
	} else if existing != nil {
		except = existing.UUID
	}
	return v.conflicts("domains", wanted, except)
}

func (v *checker) conflicts(path string, wanted []string, except string) error {
	for i := range wanted {
		wanted[i] = export.NormalizeDomain(wanted[i])
	}
	conflicts, err := domains.Conflicts(v.Call, wanted, except)
	for _, conflict := range conflicts {
		v.errs.add(v.base+"."+path, "%s", apiwrite.String(get(conflict, "message")))
	}
	return err
}

// toStored is FieldValues::toStored().
func toStored(f export.Field, value any) any {
	if value == nil {
		return nil
	}
	switch f.Format {
	case "base64":
		return phpvalue.Base64(apiwrite.String(value))
	case "lines":
		return strings.Join(texts(cast(value)), "\n")
	case "json_text":
		raw, _ := apiwrite.Encode(value)
		return string(raw)
	}
	return value
}

func (v *checker) scaling(app, settings, destination *apiwrite.Record) error {
	server := &application.Server{Server: &compose.Server{}}
	if destination != nil {
		var err error
		if server, err = application.LoadServer(v.Unit, v.server.ID); err != nil {
			return err
		}
	}
	candidate := application.Join(v.Unit, app, settings, destination, server)
	if apiwrite.Int(app.Raw("replicas")) > 1 {
		reason := "Replicas run on one server. Remove the additional servers to use replicas."
		if extra := v.Entry.Get("additional_servers"); !apiwrite.Filled(extra) || isEmpty(extra) {
			var err error
			if reason, err = candidate.ReplicasUnavailable(); err != nil {
				return err
			}
		}
		if reason != "" {
			v.add("scaling.replicas", "%s", reason)
		}
	}
	strategy := apiwrite.String(app.Raw("load_balancer_strategy"))
	if strategy == "" || v.current != nil && v.current.Column("load_balancer_strategy") == strategy {
		return nil
	}
	if reason := candidate.StrategyUnavailable(strategy); reason != "" {
		v.add("scaling.load_balancer.strategy", "%s", reason)
	}
	return nil
}

func (v *checker) gitSource() error {
	source := v.Entry.Get("source")
	var used []string
	for _, kind := range credentialKinds {
		if has(source, kind) {
			used = append(used, kind)
		}
	}
	if len(used) > 1 {
		v.add("source", "Use one of github_app, gitlab_app, gitea_app, or deploy_key.")
	}
	if len(used) != 1 {
		return nil
	}
	_, message, err := v.credential(used[0], apiwrite.String(get(source, used[0])))
	if message != "" {
		v.add("source."+used[0], "%s", message)
	}
	return err
}

const unavailableToken = "This token is unavailable in this environment."

func (c *Context) tokenAllowed(id int64, environment any) (bool, error) {
	return c.Exists(`integration_tokens t WHERE t.id=$1 AND t.team_id=$2 AND
 (NOT t.restrict_to_environments OR EXISTS (SELECT 1 FROM environment_integration_token g
 WHERE g.integration_token_id=t.id AND g.environment_id=$3))`, id, c.Link.Team, environment)
}

// sources checks the secret managers and the variables that read them.
func (v *checker) sources() error {
	value := v.Entry.Get("secret_manager")
	if isArray(value) {
		list, single := entries(value), !isList(value)
		if single {
			list = []entry{{"", value}}
		}
		names := map[string]bool{}
		for _, e := range list {
			path := "secret_manager." + e.key
			if single {
				path = "secret_manager"
			}
			if err := v.source(path, e.value, single, names); err != nil {
				return err
			}
		}
	}
	linked := sourcesOf(value)
	for _, e := range cast(v.Entry.Get("env")) {
		if !isArray(e.value) {
			continue
		}
		v.vaultReferences("env."+e.key, e.value, linked)
		if preview := get(e.value, "preview"); isArray(preview) {
			v.vaultReferences("env."+e.key+".preview", preview, linked)
		}
	}
	return nil
}

func (v *checker) source(path string, value any, single bool, names map[string]bool) error {
	if !isArray(value) {
		v.add(path, "Use an object with a token.")
		return nil
	}
	if !single {
		if name := get(value, "name"); !secretmanager.ValidSource(name) {
			v.add(path+".name", "Use a name of lowercase letters, digits, - and _ (up to 63 characters), starting with a letter or digit.")
		} else if names[apiwrite.String(name)] {
			v.add(path+".name", `The source name "%s" is used twice.`, apiwrite.String(name))
		} else {
			names[apiwrite.String(name)] = true
		}
	}
	name, ok := get(value, "token").(string)
	if !ok {
		v.add(path+".token", "Name an integration token of this team.")
		return nil
	}
	token, message, err := v.credential("integration_token", name)
	if err != nil {
		return err
	}
	if message != "" {
		v.add(path+".token", "%s", message)
		return nil
	}
	allowed, err := v.tokenAllowed(token.ID(), v.Link.Environment.ID)
	if err != nil {
		return err
	}
	if !allowed {
		v.add(path+".token", unavailableToken)
		return nil
	}
	settings := get(value, "settings")
	if settings == nil {
		settings = []any{}
	}
	if !isObject(settings) {
		v.add(path+".settings", "Use an object of provider settings.")
		return nil
	}
	rules := secretmanager.SettingRules(token.Text("provider"), token.Text("token"))
	var known []string
	for _, rule := range rules {
		known = append(known, strings.TrimPrefix(rule.Name, "settings."))
	}
	for _, e := range entries(settings) {
		if slices.Contains(settingKeys, e.key) && !slices.Contains(known, e.key) {
			hint := "This token takes no settings."
			if len(known) > 0 {
				hint = "Use one of: " + strings.Join(known, ", ") + "."
			}
			v.add(path+".settings."+e.key, "Unknown %s setting. %s", token.Text("provider"), hint)
		}
	}
	errs := apiwrite.Input{Map: apiwrite.M("settings", asMap(settings))}.Validate(nil, rules...)
	for _, field := range errs.Fields() {
		v.add(path+"."+field, "%s", errs.FirstOf(field))
	}
	return nil
}

var settingKeys = []string{"project", "config", "project_id", "environment", "secret_path", "mount", "path"}

func (v *checker) vaultReferences(path string, variable any, linked []source) {
	check := func(field, written string) {
		for _, malformed := range secretmanager.Malformed(written) {
			v.add(path+"."+field, `"%s" is not a vault reference. Use {{vault.KEY}} or {{vault.<source>.KEY}} with a lowercase source name.`, malformed)
		}
		for _, name := range secretmanager.Sources(written) {
			if name == secretmanager.Default && len(linked) == 0 {
				continue
			}
			if !slices.ContainsFunc(linked, func(s source) bool { return s.name == name }) {
				v.add(path+"."+field, `The secret_manager of this resource has no source named "%s".`, name)
			}
		}
	}
	if value, ok := get(variable, "value").(string); ok {
		check("value", value)
	}
	if ref, ok := get(variable, "ref").(string); ok {
		check("ref", "{{"+ref+"}}")
	}
}

type containerList struct {
	path  string
	names []string
}

func containerLists(entry *apiwrite.Map) []containerList {
	var lists []containerList
	add := func(path string, variable any) {
		if containers := get(variable, "containers"); isArray(containers) && !isEmpty(containers) {
			lists = append(lists, containerList{path + ".containers", texts(entries(containers))})
		}
	}
	for _, e := range cast(entry.Get("env")) {
		add("env."+e.key, e.value)
		add("env."+e.key+".preview", get(e.value, "preview"))
	}
	return lists
}

func (v *checker) containers(services []string, isCompose bool) {
	for _, list := range containerLists(v.Entry) {
		if !isCompose {
			v.add(list.path, "Only Docker Compose applications and services can limit a variable to Compose services.")
			continue
		}
		unknown := slices.DeleteFunc(slices.Clone(list.names), func(name string) bool { return slices.Contains(services, name) })
		if len(unknown) > 0 {
			available := strings.Join(services, ", ")
			if available == "" {
				available = "none"
			}
			v.add(list.path, "Unknown Compose services: %s. Available services: %s.", strings.Join(unknown, ", "), available)
		}
	}
}

var ranges = []struct {
	key           string
	least, most   int64
	acceptsFloats bool
}{
	{"retention_local_amount", 0, 10000, false},
	{"retention_local_days", 0, 2147483647, false},
	{"retention_local_max_storage", 0, 9999999999, true},
	{"retention_s3_amount", 0, 10000, false},
	{"retention_s3_days", 0, 2147483647, false},
	{"retention_s3_max_storage", 0, 9999999999, true},
	{"timeout", 60, 36000, false},
	{"missing_backup_notification_days", 0, 365, false},
}

// volumeBackups checks "storage_backups". volumes is nil when only a deployment knows them.
func (v *checker) volumeBackups(volumes []string) error {
	for _, e := range cast(v.Entry.Get("storage_backups")) {
		path := "storage_backups." + e.key
		if volumes != nil && !slices.Contains(volumes, e.key) {
			v.add(path, "The resource has no volume with this name.")
		}
		if !apiwrite.ValidateCron(apiwrite.String(get(e.value, "frequency"))) {
			v.add(path+".frequency", "Use a valid cron or human expression.")
		}
		remote := truthy(get(e.value, "save_s3"))
		if truthy(get(e.value, "disable_local_backup")) && !remote {
			v.add(path+".disable_local_backup", "Local backups can only be disabled when S3 backups are enabled.")
		}
		storages := texts(cast(get(e.value, "s3_storage")))
		if remote && len(storages) == 0 {
			v.add(path+".s3_storage", "Name an S3 storage when save_s3 is true.")
		}
		for _, name := range storages {
			storage, message, err := v.credential("s3_storage", name)
			if err != nil {
				return err
			}
			if message == "" && !apiwrite.Bool(storage.Get("is_usable")) {
				message = `The S3 storage "` + name + `" is not usable. Test its connection in Coolify.`
			}
			if message != "" {
				v.add(path+".s3_storage", "%s", message)
			}
		}
		for _, r := range ranges {
			if !has(e.value, r.key) {
				continue
			}
			value := get(e.value, r.key)
			_, isInt := value.(int64)
			_, isFloat := value.(float64)
			if number := toFloat(value); !isInt && !(isFloat && r.acceptsFloats) || number < float64(r.least) || number > float64(r.most) {
				v.add(path+"."+r.key, "Use a number from %d to %d.", r.least, r.most)
			}
		}
	}
	return nil
}

func (v *checker) service() error {
	// A wrong Compose file is the only problem that the plan then lists.
	mark := len(*v.errs)
	only := func(path, message string) error {
		*v.errs = (*v.errs)[:mark]
		v.add(path, "%s", message)
		return nil
	}
	if err := v.sources(); err != nil {
		return err
	}
	template, source := v.Entry.Get("template"), v.Entry.Get("compose")
	if (template == nil) == (source == nil) {
		return only("template", `Use exactly one of "template" and "compose".`)
	}
	raw := apiwrite.String(source)
	if template != nil {
		found, err := v.template(apiwrite.String(template))
		if err != nil {
			return err
		}
		if found == "" {
			return only("template", `No one-click template is named "`+apiwrite.String(template)+`".`)
		}
		raw = found
	}
	if err := compose.Validate(raw); err != nil {
		return only("compose", err.Error())
	}
	volumes, err := v.volumeKeys(raw)
	if err != nil {
		return err
	}
	if err := v.volumeBackups(volumes); err != nil {
		return err
	}
	names := serviceNames(raw)
	v.containers(names, true)
	for _, e := range cast(v.Entry.Get("services")) {
		if !slices.Contains(names, e.key) {
			v.add("services."+e.key, "The Compose file has no service with this name.")
		}
	}
	if _, err := v.place(); err != nil {
		return err
	}
	for _, e := range cast(v.Entry.Get("services")) {
		wanted := texts(cast(get(e.value, "domains")))
		if len(wanted) == 0 {
			continue
		}
		path := "services." + e.key + ".domains"
		if messages := compose.DomainErrors(strings.Join(wanted, ",")); len(messages) > 0 {
			for _, message := range messages {
				v.add(path, "%s", message)
			}
			continue
		}
		except := ""
		if v.current != nil && v.current.Type() == "service" {
			part, err := models.Load[models.ServiceApplication](v.Ctx, "service_id=$1 AND name=$2", v.current.ID(), e.key)
			if err != nil {
				return err
			}
			if part != nil {
				except = part.UUID
			}
		}
		if err := v.conflicts(path, wanted, except); err != nil {
			return err
		}
	}
	return nil
}

// template is CreateServiceFromCompose::templateCompose(), "" without a template.
func (c *Context) template(name string) (string, error) {
	all, err := composestore.Templates(c.Unit)
	if err != nil || all[name] == nil {
		return "", err
	}
	return all[name].Compose, nil
}

// section is a section of a Compose file, by its names. A file that is not valid has none.
func section(raw, name string) *php.Array {
	document, err := yaml.Parse(raw, 1<<30)
	if err != nil {
		return php.NewArray()
	}
	root, _ := document.(*php.Array)
	if root == nil {
		return php.NewArray()
	}
	switch found := root.Get(name).(type) {
	case nil:
		return php.NewArray()
	case *php.Array:
		return found
	default:
		return php.List(found)
	}
}

func serviceNames(raw string) []string { return section(raw, "services").StringKeys() }

// volumeKeys are the volumes that a backup of a service can use: those of the Compose file and the existing ones.
func (v *checker) volumeKeys(raw string) ([]string, error) {
	keys := []string{}
	for _, name := range compose.ExternalVolumeNames(raw) {
		if apiwrite.PatternOf("VOLUME_NAME_PATTERN").Match(name) {
			keys = append(keys, name)
		}
	}
	volumes := section(raw, "volumes")
	for _, key := range volumes.Keys() {
		declaration := volumes.Get(key)
		if compose.IsExternalVolume(declaration) {
			continue
		}
		if fields, ok := declaration.(*php.Array); ok {
			if options := fields.Array("driver_opts"); options != nil && (options.Get("type") == "cifs" || options.Get("type") == "nfs") {
				continue
			}
		}
		keys = append(keys, php.Slug(php.String(key)))
	}
	if v.current == nil || v.current.Type() != "service" {
		return keys, nil
	}
	existing, err := v.storedVolumes(v.current)
	return append(keys, existing...), err
}

// storedVolumes are the keys of the volumes of a resource, for a service those of its parts.
func (c *Context) storedVolumes(s *export.Stored) ([]string, error) {
	where, args := sqltext.SQL("resource_type=$1 AND resource_id=$2"), []any{s.Class(), s.ID()}
	if s.Type() == "service" {
		where = `resource_type='App\Models\ServiceApplication' AND resource_id IN (SELECT id FROM service_applications WHERE service_id=$1 AND deleted_at IS NULL)
 OR resource_type='App\Models\ServiceDatabase' AND resource_id IN (SELECT id FROM service_databases WHERE service_id=$1 AND deleted_at IS NULL)`
		args = args[1:]
	}
	rows, err := models.List[models.LocalPersistentVolume](c.Ctx, "id", where, args...)
	if err != nil {
		return nil, err
	}
	keys := []string{}
	for _, row := range rows {
		keys = append(keys, export.VolumeKey(s.UUID(), row.Name))
	}
	return keys, nil
}

// pending are the warnings of a Compose application whose volumes and services only a deployment knows.
func (c *Context) pending(d Desired, current *export.Stored) ([]string, error) {
	if d.kind() != "application" || get(d.Entry, "build", "pack") != "dockercompose" {
		return nil, nil
	}
	var warnings, volumes, services []string
	if current != nil {
		var err error
		if volumes, err = c.storedVolumes(current); err != nil {
			return nil, err
		}
		if raw := current.Column("docker_compose_raw"); current.Type() == "application" && current.Column("build_pack") == "dockercompose" && apiwrite.Filled(raw) {
			if document, err := compose.ParseDocument(raw); err == nil {
				if fields, ok := document.(*php.Array); ok {
					if found := fields.Array("services"); found != nil {
						services = found.StringKeys()
					}
				}
			}
		}
	}
	for _, e := range cast(d.Entry.Get("storage_backups")) {
		if !slices.Contains(volumes, e.key) {
			warnings = append(warnings, fmt.Sprintf("resources.%s.storage_backups.%s: the application has no volume with this name yet. Coolify adds the schedule at the first apply after a deployment creates the volume.", d.Key, e.key))
		}
	}
	if len(services) == 0 {
		return warnings, nil
	}
	for _, list := range containerLists(d.Entry) {
		for _, name := range list.names {
			if !slices.Contains(services, name) {
				warnings = append(warnings, fmt.Sprintf(`resources.%s.%s: the loaded Compose file has no service "%s". If the file in the repository does not add it, no container gets the variable.`, d.Key, list.path, name))
			}
		}
	}
	return warnings, nil
}

func (v *checker) database() error {
	if err := v.sources(); err != nil {
		return err
	}
	v.containers(nil, false)
	if _, err := v.place(); err != nil {
		return err
	}
	errs := apiwrite.Input{Map: v.Entry}.Validate(nil,
		apiwrite.F("image", "nullable", "string", apiwrite.RuleFunc(apiwrite.DockerImageFormat)),
		apiwrite.F("public.port", "nullable|integer|min:1|max:65535"),
		apiwrite.F("public.enabled", "boolean"),
		apiwrite.F("limits.memory_swappiness", "nullable|integer|min:0|max:100"))
	for _, field := range errs.Fields() {
		v.add(field, "%s", errs.FirstOf(field))
	}
	volumes := slices.Clone(export.Volumes(v.kind()))
	for _, e := range cast(v.Entry.Get("storages")) {
		volumes = append(volumes, e.key)
	}
	if err := v.volumeBackups(volumes); err != nil {
		return err
	}
	for i, e := range cast(v.Entry.Get("backups")) {
		name := get(e.value, "s3_storage")
		if name == nil {
			continue
		}
		_, message, err := v.credential("s3_storage", apiwrite.String(name))
		if err != nil {
			return err
		}
		if message != "" {
			v.add(fmt.Sprintf("backups.%d.s3_storage", i), "%s", message)
		}
	}
	return nil
}

// losesData is destructiveFieldChange().
func (c *Context) losesData(kind string, d difference) (bool, error) {
	switch {
	case kind == "application":
		return false, nil
	case kind == "service":
		if strings.HasPrefix(d.path, "services.") {
			return d.to == nil, nil
		}
		before, after := apiwrite.String(d.from), apiwrite.String(d.to)
		switch d.path {
		case "compose":
		case "template":
			var err error
			if before, err = c.template(before); err == nil {
				after, err = c.template(after)
			}
			if err != nil {
				return false, err
			}
		default:
			return false, nil
		}
		names := serviceNames(after)
		return slices.ContainsFunc(serviceNames(before), func(name string) bool { return !slices.Contains(names, name) }), nil
	case strings.HasPrefix(d.path, "credentials."):
		return true, nil
	case d.path != "image":
		return false, nil
	}
	image := func(value any) string {
		if value == nil {
			value = defaultImage(kind)
		}
		return apiwrite.String(value)
	}
	return !sameMajor(image(d.from), image(d.to)), nil
}

func defaultImage(kind string) any {
	for _, f := range export.Fields(kind) {
		if f.Column == "image" {
			return f.Default
		}
	}
	return nil
}
