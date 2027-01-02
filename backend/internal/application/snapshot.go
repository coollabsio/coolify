package application

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/cryptreader"
	"app/internal/envvars"
	"app/internal/phpvalue"
	"app/internal/sqltext"
	"app/models"
)

const (
	forBuild    = "build"
	forRedeploy = "redeploy"
	diffLines   = "lines"
	// A longer value of one line is cut, and the diff can expand it.
	singleLineLimit = 40
)

// item is one entry of a configuration snapshot. full is the longer text, nil when display shows everything.
type item struct {
	key, label, impact string
	sensitive          bool
	diffMode           string
	compare            any
	display            string
	full               any
}

func (i item) entry() *apiwrite.Map {
	mode := i.diffMode
	if mode == "" {
		mode = "default"
	}
	return apiwrite.M("key", i.key, "label", i.label, "impact", i.impact, "sensitive", i.sensitive, "diff_mode", mode,
		"compare_value", i.compare, "display_value", i.display, "display_full", i.full)
}

func newItem(key, label string, value any, impact string) (item, error) {
	i := item{key: key, label: label, impact: impact, compare: normalized(value)}
	switch v := i.compare.(type) {
	case nil:
		i.display = "-"
	case bool:
		i.display = "Disabled"
		if v {
			i.display = "Enabled"
		}
	case []any, *apiwrite.Map:
		raw, err := apiwrite.Encode(v)
		if err != nil {
			return i, err
		}
		i.display, i.full = summary(string(raw)), expandable(string(raw))
	default:
		text := apiwrite.String(v)
		i.display, i.full = summary(text), expandable(text)
	}
	return i, nil
}

// shown gives the item another text than its value. "" keeps the long form of the value.
func (i item) shown(text, diffMode string) item {
	i.display, i.diffMode = summary(text), diffMode
	if text != "" {
		i.full = expandable(text)
	}
	return i
}

// secret hides the value. "-" stays, so a change shows whether a value was set.
func (i item) secret() (item, error) {
	hash, err := sensitiveHash(i.compare)
	i.sensitive, i.compare, i.full = true, hash, nil
	if i.display != "-" {
		i.display = "Hidden"
	}
	return i, err
}

func summary(text string) string {
	if php.Blank(text) {
		return "-"
	}
	text = phpvalue.Trim(text)
	limit, suffix := singleLineLimit, ""
	if lines := strings.Count(text, "\n") + 1; lines > 1 {
		limit, suffix = 80, " ("+strconv.Itoa(lines)+" lines)"
	}
	cut := phpvalue.Limit(text, limit)
	if cut != text {
		cut += "..."
	}
	return cut + suffix
}

func expandable(text string) any {
	if php.Blank(text) {
		return nil
	}
	text = phpvalue.Trim(text)
	if strings.Contains(text, "\n") || utf8.RuneCountInString(text) > singleLineLimit {
		return text
	}
	return nil
}

// snapshot is deploymentConfigurationSnapshot().
func (a *Application) snapshot() (*apiwrite.Map, error) {
	sections := apiwrite.M()
	add := func(name, label string, items []any, err error) error {
		if items == nil {
			items = []any{}
		}
		sections.Set(name, apiwrite.M("label", label, "items", items))
		return err
	}
	for _, s := range []struct {
		name, label, impact string
		fields              []field
	}{
		{"source", "Source", forBuild, sourceFields}, {"build", "Build", forBuild, buildFields},
		{"runtime", "Runtime", forRedeploy, runtimeFields}, {"domains", "Domains & Proxy", forRedeploy, domainFields},
	} {
		items, err := a.settingItems(s.fields, s.impact)
		if err := add(s.name, s.label, items, err); err != nil {
			return nil, err
		}
	}
	environment, shared, err := a.environmentItems()
	if err := add("environment", "Environment Variables", environment, err); err != nil {
		return nil, err
	}
	_ = add("shared_variables", "Shared Variables", shared, nil)
	storage, err := a.storageItems()
	if err := add("storage", "Storage", storage, err); err != nil {
		return nil, err
	}
	preview, err := a.previewBuildHash()
	return apiwrite.M("schema_version", 1, "resource_type", a.Model.Class, "resource_id", a.ID(), previewBuildKey, preview, "sections", sections), err
}

// previewBuildKey is not in a section, because a change of the preview variables is no pending change of the application.
const previewBuildKey = "preview_build_hash"

// previewBuildVariables are the preview variables that can have an effect on the server that builds.
func previewBuildVariables(u *apiwrite.Unit, app int64) ([]*models.EnvironmentVariable, error) {
	return models.List[models.EnvironmentVariable](u.Ctx, `key COLLATE "C",id`, `resourceable_type=$1 AND resourceable_id=$2 AND is_preview AND key<>ALL($3)
 AND (is_buildtime OR key LIKE 'NIXPACKS%' OR key LIKE 'RAILPACK%')`, apiwrite.ModelOf("application").Class, app, startVariables)
}

// previewBuildHash covers these variables with the resolved values of shared variables. PHP makes the same hash.
func (a *Application) previewBuildHash() (string, error) {
	owner, err := envvars.OwnerOf(a.unit, a.Record)
	if err != nil {
		return "", err
	}
	variables, err := previewBuildVariables(a.unit, a.ID())
	if err != nil {
		return "", err
	}
	entries := []any{}
	for _, variable := range variables {
		value, err := envvars.Value(a.unit, variable)
		if err != nil {
			return "", err
		}
		one, err := variableItem(variable, value)
		if err != nil {
			return "", err
		}
		resolved, err := owner.ResolvedWithServer(variable, nil)
		if err != nil {
			return "", err
		}
		entries = append(entries, []any{one.key, one.compare, resolved})
	}
	return sensitiveHash(entries)
}

func (a *Application) settingItems(fields []field, impact string) ([]any, error) {
	var out []any
	for _, f := range fields {
		key, ofSettings := strings.CutPrefix(f.key, "settings.")
		one, err := a.settingItem(key, f.label, impact, ofSettings)
		if err != nil {
			return nil, err
		}
		out = append(out, one.entry())
	}
	return out, nil
}

func (a *Application) settingItem(key, label, impact string, ofSettings bool) (item, error) {
	if ofSettings {
		return newItem(key, label, a.Settings.Get(key), impact)
	}
	value := a.Get(key)
	switch key {
	case "start_command":
		if a.generatedPlan() {
			impact = forBuild
		}
	case "custom_docker_run_options":
		return newItem(key, label, value, forRedeploy)
	case "dockerfile", "docker_compose_raw":
		i, err := newItem(key, label, value, impact)
		if key == "dockerfile" {
			return i.shown(a.Text(key), ""), err
		}
		return i.shown(a.Text(key), diffLines), err
	case "custom_network_aliases":
		value = shownAliases(a.Raw(key))
	case "stop_grace_period":
		if value = a.Settings.Get(key); value != nil && apiwrite.Int(value) == 30 {
			value = nil
		}
	case "domain_port_overrides":
		if overrides, _ := value.(*apiwrite.Map); overrides == nil {
			value = apiwrite.M()
		}
	case "noindex_domains":
		value = a.NoindexDomains()
	case "docker_compose_domains":
		value = a.composeDomains()
		i, err := newItem(key, label, value, impact)
		return i.shown(composeDomainsText(value), diffLines), err
	case "custom_labels":
		i, err := newItem(key, label, value, impact)
		return i.shown(decodedLabels(a.Text(key)), diffLines), err
	case "custom_nginx_configuration":
		value = decodedNginx(a.Raw(key))
		i, err := newItem(key, label, value, forBuild)
		return i.shown(apiwrite.String(value), ""), err
	case "http_basic_auth_password":
		i, err := newItem(key, label, value, impact)
		if err != nil {
			return i, err
		}
		return i.secret()
	case "load_balancer_strategy":
		value = nil
		if known, ok := strategies[a.Text(key)]; ok {
			value = known.label
		}
	}
	return newItem(key, label, value, impact)
}

func (a *Application) composeDomains() any {
	if text := a.Text("docker_compose_domains"); !apiwrite.Blank(text) {
		switch decoded, _ := apiwrite.Decode([]byte(text)); decoded.(type) {
		case *apiwrite.Map, []any:
			return decoded
		}
	}
	return nil
}

func composeDomainsText(domains any) string {
	var lines []string
	add := func(service string, value any) {
		domain := "-"
		if m, ok := value.(*apiwrite.Map); ok && !apiwrite.Blank(m.Get("domain")) {
			domain = apiwrite.String(m.Get("domain"))
		}
		lines = append(lines, service+": "+domain)
	}
	switch v := domains.(type) {
	case *apiwrite.Map:
		for _, service := range v.Keys() {
			add(service, v.Get(service))
		}
	case []any:
		for i, value := range v {
			add(strconv.Itoa(i), value)
		}
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

var labelSpace = strings.NewReplacer(" ", "", "\t", "", "\r", "", "\n", "")

// decodedLabels keeps text that is not base64. As base64_decode(), it skips white space and takes missing padding.
func decodedLabels(value string) string {
	if php.Blank(value) {
		return ""
	}
	bare := labelSpace.Replace(value)
	text := strings.TrimRight(bare, "=")
	if len(bare) != len(text) && len(bare)%4 != 0 {
		return value
	}
	decoded, err := base64.RawStdEncoding.DecodeString(text)
	if err != nil {
		return value
	}
	return string(decoded)
}

func (a *Application) generatedPlan() bool {
	return a.Text("build_pack") == "nixpacks" || a.Text("build_pack") == "railpack"
}

func (a *Application) environmentItems() (environment, shared []any, err error) {
	owner, err := envvars.OwnerOf(a.unit, a.Record)
	if err != nil {
		return nil, nil, err
	}
	variables, err := models.List[models.EnvironmentVariable](a.unit.Ctx, "id", "resourceable_type=$1 AND resourceable_id=$2 AND is_preview=false", a.Model.Class, a.ID())
	if err != nil {
		return nil, nil, err
	}
	slices.SortStableFunc(variables, func(x, y *models.EnvironmentVariable) int { return phpvalue.CompareNatural(x.Key, y.Key) })
	for _, variable := range variables {
		value, err := envvars.Value(a.unit, variable)
		if err != nil {
			return nil, nil, err
		}
		one, err := variableItem(variable, value)
		if err != nil {
			return nil, nil, err
		}
		if a.generatedPlan() && strings.HasPrefix(one.key, strings.ToUpper(a.Text("build_pack"))+"_") {
			one.impact = forBuild
		}
		entry := one.entry()
		entry.Set("variable_uuid", variable.UUID)
		environment = append(environment, entry)

		// A shared variable can change without a change of the variable that references it.
		if value == nil || !sharedReference.MatchString(*value) {
			continue
		}
		resolved, err := owner.ResolvedWithServer(variable, nil)
		if err != nil {
			return nil, nil, err
		}
		of, err := newItem("shared:"+one.key, one.key, resolved, one.impact)
		if err != nil {
			return nil, nil, err
		}
		if of, err = of.secret(); err != nil {
			return nil, nil, err
		}
		of.display = "Hidden"
		shared = append(shared, of.entry())
	}
	return environment, shared, nil
}

func variableItem(variable *models.EnvironmentVariable, value *string) (item, error) {
	key := variable.Key
	on := map[string]bool{"is_multiline": variable.IsMultiline, "is_literal": variable.IsLiteral, "is_buildtime": variable.IsBuildtime, "is_runtime": variable.IsRuntime}
	hash, err := sensitiveHash(phpvalue.Nullable(value))
	if err != nil {
		return item{}, err
	}
	compared := apiwrite.M("value_hash", hash)
	for _, name := range []string{"is_multiline", "is_literal", "is_buildtime", "is_runtime"} {
		compared.Set(name, on[name])
	}
	services := variable.ComposeServices.Decode()
	if services != nil {
		compared.Set("compose_services", services)
	}
	if hash, err = sensitiveHash(sortedDeep(compared)); err != nil {
		return item{}, err
	}
	i := item{key: key, label: key, impact: forRedeploy, compare: hash}
	if variable.IsBuildtime {
		i.impact = forBuild
	}
	if variable.IsShownOnce {
		var flags []string
		for _, flag := range [][2]string{{"is_buildtime", "build-time"}, {"is_runtime", "runtime"}, {"is_multiline", "multiline"}, {"is_literal", "literal"}} {
			if on[flag[0]] {
				flags = append(flags, flag[1])
			}
		}
		i.sensitive, i.display = true, "Hidden"
		if len(flags) > 0 {
			i.display += " (" + strings.Join(flags, ", ") + ")"
		}
		return i, nil
	}
	text := ""
	if value != nil {
		text = *value
	}
	var lines []string
	if !php.Blank(text) {
		lines = append(lines, text)
	}
	for _, flag := range [][2]string{{"is_buildtime", "Available at build: "}, {"is_runtime", "Available at runtime: "}, {"is_multiline", "Multiline: "}, {"is_literal", "Literal: "}} {
		state := "disabled"
		if on[flag[0]] {
			state = "enabled"
		}
		lines = append(lines, flag[1]+state)
	}
	if services != nil {
		var names []string
		switch v := services.(type) {
		case []any:
			for _, name := range v {
				names = append(names, apiwrite.String(name))
			}
		case *apiwrite.Map:
			for _, name := range v.Keys() {
				names = append(names, apiwrite.String(v.Get(name)))
			}
		}
		lines = append(lines, "Compose services: "+strings.Join(names, ", "))
	}
	i.display, i.full, i.diffMode = summary(text), expandable(strings.Join(lines, "\n")), diffLines
	return i, nil
}

func (a *Application) storageItems() ([]any, error) {
	var out []any
	add := func(key, label string, source, destination any) error {
		i, err := newItem(key, label, apiwrite.M("source", source, "destination", destination), forRedeploy)
		i.display = apiwrite.String(source) + " → " + apiwrite.String(destination)
		out = append(out, i.entry())
		return err
	}
	volumes, err := models.List[models.LocalPersistentVolume](a.unit.Ctx, "id", "resource_type=$1 AND resource_id=$2", a.Model.Class, a.ID())
	if err != nil {
		return nil, err
	}
	preview := previewVolume(a.UUID())
	for _, volume := range volumes {
		label, source := "Directory mount", phpvalue.Nullable(volume.HostPath)
		if apiwrite.Blank(source) {
			if label = "Volume mount"; preview.MatchString(volume.Name) {
				continue
			}
		}
		if !apiwrite.Bool(source) {
			source = volume.Name
		}
		if err := add("volume_"+strconv.FormatInt(volume.ID, 10), label, source, volume.MountPath); err != nil {
			return nil, err
		}
	}
	files, err := models.List[models.LocalFileVolume](a.unit.Ctx, "id", "resource_type=$1 AND resource_id=$2", a.Model.Class, a.ID())
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		label := "File mount"
		if file.IsDirectory {
			label = "Directory mount"
		}
		if err := add("file_"+strconv.FormatInt(file.ID, 10), label, file.FsPath, phpvalue.Nullable(file.MountPath)); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// previewVolume matches the volumes that the Compose parser makes for previews.
func previewVolume(uuid string) *regexp.Regexp {
	return regexp.MustCompile(`^` + regexp.QuoteMeta(uuid) + `[_-].+-pr-[0-9]+\n?$`)
}

// eachItem visits the items of a snapshot in their order.
func eachItem(snapshot *apiwrite.Map, visit func(name string, section, entry *apiwrite.Map)) {
	sections, _ := snapshot.Get("sections").(*apiwrite.Map)
	if sections == nil {
		return
	}
	for _, name := range sections.Keys() {
		section, _ := sections.Get(name).(*apiwrite.Map)
		if section == nil {
			continue
		}
		items, _ := section.Get("items").([]any)
		for _, value := range items {
			if entry, ok := value.(*apiwrite.Map); ok {
				visit(name, section, entry)
			}
		}
	}
}

// hashSnapshot compares only the values and what a change needs.
func hashSnapshot(snapshot *apiwrite.Map) (string, error) {
	sections := apiwrite.M()
	for _, name := range snapshot.Get("sections").(*apiwrite.Map).Keys() {
		sections.Set(name, apiwrite.M())
	}
	eachItem(snapshot, func(name string, _, entry *apiwrite.Map) {
		sections.Get(name).(*apiwrite.Map).Set(apiwrite.String(entry.Get("key")), apiwrite.M("compare_value", entry.Get("compare_value"), "impact", entry.Get("impact")))
	})
	for _, name := range sections.Keys() {
		items := sections.Get(name).(*apiwrite.Map)
		if items.Len() == 0 {
			sections.Set(name, []any{})
			continue
		}
		sections.Set(name, items.Sort())
	}
	text, err := apiwrite.Encode(apiwrite.M("schema_version", 1, "sections", sections.Sort()))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:]), nil
}

// ConfigurationHash is deploymentConfigurationHash(). It is equal while a new
// deployment would change nothing.
func (a *Application) ConfigurationHash() (string, error) {
	snapshot, err := a.snapshot()
	if err != nil {
		return "", err
	}
	return hashSnapshot(snapshot)
}

// BuildItems gives the compare values of the settings that need a build, by key. A key of a later section replaces
// the value of an earlier one.
func BuildItems(u *apiwrite.Unit, app *apiwrite.Record) (*php.Array, error) {
	opened, err := Open(u, app)
	if err != nil {
		return nil, err
	}
	snapshot, err := opened.snapshot()
	if err != nil {
		return nil, err
	}
	out := php.NewArray()
	eachItem(snapshot, func(_ string, _, entry *apiwrite.Map) {
		if entry.Get("impact") != forBuild || err != nil {
			return
		}
		value := entry.Get("compare_value")
		switch value.(type) {
		case []any, *apiwrite.Map:
			var raw []byte
			if raw, err = apiwrite.Encode(value); err == nil {
				value = php.DecodeJSON(string(raw))
			}
		case int64:
			value = int(value.(int64))
		}
		out.Set(apiwrite.String(entry.Get("key")), value)
	})
	return out, err
}

// StoredSnapshot is configuration_snapshot of a deployment, nil without one. An older one is not encrypted.
func StoredSnapshot(u *apiwrite.Unit, deployment *models.ApplicationDeploymentQueue) *apiwrite.Map {
	if deployment.ConfigurationSnapshot == nil || *deployment.ConfigurationSnapshot == "" {
		return nil
	}
	raw := string(*deployment.ConfigurationSnapshot)
	if text, err := cryptreader.String(u.Crypt, raw); err == nil {
		raw = text
	}
	value, _ := apiwrite.Decode([]byte(raw))
	if snapshot, ok := value.(*apiwrite.Map); ok && snapshot.Len() > 0 {
		return snapshot
	}
	return nil
}

func lastFinished(u *apiwrite.Unit, app, pullRequest int64, where sqltext.SQL, args ...any) (*models.ApplicationDeploymentQueue, error) {
	condition := "application_id=$1 AND status='finished' AND pull_request_id=$2" + where
	rows, err := models.Select[models.ApplicationDeploymentQueue](u.Ctx,
		"SELECT id,created_at,configuration_snapshot FROM application_deployment_queues WHERE ("+condition+") ORDER BY created_at DESC,id DESC LIMIT 1",
		append([]any{apiwrite.String(app), pullRequest}, args...)...)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

// PendingChange is pendingDeploymentConfigurationDiff().
func PendingChange(u *apiwrite.Unit, app *apiwrite.Record) (Change, error) {
	legacy := Change{unknown: true}
	last, err := lastFinished(u, app.ID(), 0, "")
	if err != nil || last == nil {
		return legacy, err
	}
	previous := StoredSnapshot(u, last)
	if previous == nil {
		return legacy, nil
	}
	opened, err := Open(u, app)
	if err != nil {
		return legacy, err
	}
	current, err := opened.snapshot()
	if err != nil {
		return legacy, err
	}
	return compareSnapshots(previous, current, app.UUID())
}

// OutdatedImageReason checks builds that can replace the tag of a successful deployment
// without changing the saved configuration of that deployment.
func OutdatedImageReason(u *apiwrite.Unit, app *apiwrite.Record, commit string, server int64) (string, error) {
	if app.Text("build_pack") == "dockercompose" {
		return "", nil
	}
	last, err := lastFinished(u, app.ID(), 0, "")
	if err != nil || last == nil {
		return "", err
	}
	const where = `application_id=$1 AND server_id=$2 AND pull_request_id=0 AND "commit"=$3`
	id := apiwrite.String(app.ID())
	replaced, err := models.Exists[models.ApplicationDeploymentQueue](u.Ctx, where+" AND id>$4 AND status IN ('failed','cancelled-by-user')", id, server, commit, last.ID)
	if err != nil {
		return "", err
	}
	if replaced {
		return "a later deployment of this commit did not finish", nil
	}

	// Older releases stored generated start commands and build pack variables as runtime settings.
	pack := app.Text("build_pack")
	if pack != "railpack" && pack != "nixpacks" {
		return "", nil
	}
	keys := map[string]bool{}
	eachItem(StoredSnapshot(u, last), func(section string, _, item *apiwrite.Map) {
		key := apiwrite.String(item.Get("key"))
		if item.Get("impact") == forRedeploy && (section == "runtime" && key == "start_command" || (section == "environment" || section == "shared_variables") && strings.HasPrefix(strings.TrimPrefix(key, "shared:"), strings.ToUpper(pack)+"_")) {
			keys[section+"."+key] = true
		}
	})
	if len(keys) == 0 {
		return "", nil
	}
	var after int64
	for {
		rows, err := models.List[models.ApplicationDeploymentQueue](u.Ctx, "id LIMIT 50", where+" AND id>$4 AND status='finished' AND configuration_diff IS NOT NULL", id, server, commit, after)
		if err != nil {
			return "", err
		}
		for _, row := range rows {
			after = row.ID
			raw, err := row.ConfigurationDiff.Open(u.Crypt)
			if err != nil {
				raw = string(*row.ConfigurationDiff)
			}
			value, _ := apiwrite.Decode([]byte(raw))
			diff, _ := value.(*apiwrite.Map)
			changes, _ := diff.Get("changes").([]any)
			for _, v := range changes {
				change, _ := v.(*apiwrite.Map)
				if change.Get("impact") == forRedeploy && keys[apiwrite.String(change.Get("key"))] {
					return "the image can have an outdated " + apiwrite.String(change.Get("label")), nil
				}
			}
		}
		if len(rows) < 50 {
			return "", nil
		}
	}
}

// startVariables are the variables that a deployment adds itself. Only the start command of the image reads them.
var startVariables = []string{"NIXPACKS_PHP_FALLBACK_PATH", "NIXPACKS_PHP_ROOT_DIR"}

// BuiltWithCurrentSettings tells whether the last successful deployment that used a build server had the build settings
// of current, the Snapshot of the application. It is false without such a deployment.
func BuiltWithCurrentSettings(u *apiwrite.Unit, app *models.Application, current *apiwrite.Map) (bool, error) {
	last, err := lastFinished(u, app.ID, 0, " AND build_server_id IS NOT NULL AND NOT rollback")
	if err != nil || last == nil {
		return false, err
	}
	built := StoredSnapshot(u, last)
	if built == nil {
		return false, nil
	}
	if same, err := HasBuildSettings(app, current, built); err != nil || !same {
		return false, err
	}
	changed, err := previewBuildChanged(u, app, last)
	return !changed, err
}

// HasBuildSettings tells whether current still has the build settings of an earlier snapshot, for previews too: a
// production deployment also approves the settings of the next preview. An older snapshot without the preview variables
// proves nothing.
func HasBuildSettings(app *models.Application, current, snapshot *apiwrite.Map) (bool, error) {
	change, err := compareSnapshots(snapshot, current, app.UUID)
	return !change.reachesBuild() && snapshot.Get(previewBuildKey) == current.Get(previewBuildKey), err
}

// previewBuildChanged compares by time. It finds a change while an earlier deployment waited in the queue. A push checks
// the preview variables too: its deployment would become the last one, and hide the change from the next preview.
func previewBuildChanged(u *apiwrite.Unit, app *models.Application, last *models.ApplicationDeploymentQueue) (bool, error) {
	var since any
	if last.CreatedAt != nil {
		since = last.CreatedAt.Format(time.DateTime)
	}
	variables, err := previewBuildVariables(u, app.ID)
	if err != nil || len(variables) == 0 {
		return false, err
	}
	shared := false
	for _, variable := range variables {
		if changed, err := models.Exists[models.EnvironmentVariable](u.Ctx, "id=$1 AND updated_at>=$2", variable.ID, since); err != nil || changed {
			return changed, err
		}
		value, err := envvars.Value(u, variable)
		if err != nil {
			return false, err
		}
		shared = shared || value != nil && sharedReference.MatchString(*value)
	}
	if !shared {
		return false, nil
	}
	// A member with access to a project or an environment can change its shared variables.
	return u.Exists(`shared_environment_variables v JOIN environments e ON e.id=$1 WHERE (v.project_id=e.project_id OR v.environment_id=e.id) AND v.updated_at>=$2`, app.EnvironmentID, since)
}

// Snapshot is the configuration of an application at the start of its deployment, for MarkDeploymentApplied.
func Snapshot(u *apiwrite.Unit, app *apiwrite.Record) (*apiwrite.Map, error) {
	opened, err := Open(u, app)
	if err != nil {
		return nil, err
	}
	return opened.snapshot()
}

// MarkDeploymentApplied is markDeploymentConfigurationApplied($deployment). The caller refreshed both. started is
// nil, or the configuration at the start: it is stored when a user changed the build settings during the deployment.
func MarkDeploymentApplied(u *apiwrite.Unit, app *apiwrite.Record, deployment *models.ApplicationDeploymentQueue, started *apiwrite.Map) error {
	opened, err := Open(u, app)
	if err != nil {
		return err
	}
	snapshot, err := opened.snapshot()
	if err != nil {
		return err
	}
	if started != nil {
		if change, err := compareSnapshots(started, snapshot, app.UUID()); err != nil {
			return err
		} else if change.reachesBuild() {
			snapshot = started
		}
		snapshot.Set(previewBuildKey, started.Get(previewBuildKey))
	}
	hash, err := hashSnapshot(snapshot)
	if err != nil {
		return err
	}
	last, err := lastFinished(u, app.ID(), deployment.PullRequestID, " AND id<>$3 AND configuration_snapshot IS NOT NULL", deployment.ID)
	if err != nil {
		return err
	}
	var diff any
	if last != nil {
		if previous := StoredSnapshot(u, last); previous != nil {
			change, err := compareSnapshots(previous, snapshot, app.UUID())
			if err != nil {
				return err
			}
			diff = change.toArray()
		}
	}
	if err := models.Update(u.Ctx, deployment, apiwrite.M("configuration_hash", hash, "configuration_snapshot", snapshot, "configuration_diff", diff)); err != nil {
		return err
	}
	if err := app.Set("config_hash", hash); err != nil {
		return err
	}
	return u.Save(app)
}
