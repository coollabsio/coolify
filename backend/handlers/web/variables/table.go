package variables

import (
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/envvars"
	"app/internal/redaction"
	"app/internal/webresource"
)

var (
	envFilters     = []string{"managed", "user", "buildtime", "runtime", "multiline", "literal"}
	envFlagFilters = envFilters[2:]
	envScopes      = []string{"all", "production", "preview"}
	envSorts       = []string{"default", "name_asc", "name_desc"}
	endpointKeys   = []string{"SERVICE_FQDN_", "SERVICE_URL_", "SERVICE_NAME_"}
	magicKeys      = []string{"SERVICE_FQDN", "SERVICE_URL", "SERVICE_NAME"}
)

func hasPrefix(text string, prefixes []string) bool {
	return slices.ContainsFunc(prefixes, func(prefix string) bool { return strings.HasPrefix(text, prefix) })
}

// envTable is ResourceEnvironmentVariableTable: the variables of a resource for the current query string.
type envTable struct {
	*webresource.Page
	owner              *envvars.Owner
	settings           *apiwrite.Record // Only an application has settings.
	search, scope      string
	sort               string
	filters, services  []string
	page, perPage      int
	composeSource      string
	assignments        []compose.Assignment
	endpoints          []string
	canView, canUpdate bool
	hardcodedCache     map[bool][]compose.Assignment
}

// queryList is (array) $request->query($name).
func queryList(p *webresource.Page, name string) []string {
	values := p.R.URL.Query()
	list := slices.Clone(values[name+"[]"])
	keys := []string{}
	for key := range values {
		if strings.HasPrefix(key, name+"[") && key != name+"[]" && strings.HasSuffix(key, "]") {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		list = append(list, values.Get(key))
	}
	if text := values.Get(name); text != "" && len(list) == 0 {
		list = []string{text}
	}
	return list
}

func queryInt(values url.Values, name string, fallback int) int {
	if !values.Has(name) {
		return fallback
	}
	return php.Int(php.StrTrim(values.Get(name)))
}

func only(allowed, given []string) []string {
	list := []string{}
	for _, value := range allowed {
		if slices.Contains(given, value) {
			list = append(list, value)
		}
	}
	return list
}

// openEnvTable is EnvironmentVariablesSection::table().
func openEnvTable(p *webresource.Page) (*envTable, error) {
	query := p.R.URL.Query()
	t := &envTable{Page: p, search: php.StrTrim(query.Get("env_search")), scope: query.Get("env_scope"), sort: query.Get("env_sort"), filters: only(envFilters, queryList(p, "env_filters")),
		page: max(1, queryInt(query, "env_page", 1)), perPage: max(1, min(100, queryInt(query, "env_per_page", 10))), hardcodedCache: map[bool][]compose.Assignment{}, canUpdate: p.CanIgnoringFile()}
	if slices.Contains(t.filters, "managed") {
		t.filters = slices.DeleteFunc(t.filters, func(filter string) bool { return filter == "user" })
	}
	if !slices.Contains(envScopes, t.scope) {
		t.scope = "all"
	}
	if !slices.Contains(envSorts, t.sort) {
		t.sort = "default"
	}
	var err error
	if t.owner, err = envvars.OwnerOf(p.Unit, p.Record); err != nil {
		return nil, err
	}
	if p.Type == "application" {
		list, err := p.Unit.List("application_setting", "id", "application_id=$1", p.Record.ID())
		if err != nil {
			return nil, err
		}
		if len(list) > 0 {
			t.settings = list[0]
		}
	}
	if t.canView, err = p.Can("viewSensitive"); err != nil {
		return nil, err
	}
	if err := t.readCompose(); err != nil {
		return nil, err
	}
	t.services = only(t.serviceOptions(), queryList(p, "env_services"))
	return t, nil
}

func (t *envTable) readCompose() error {
	if t.Type == "database" {
		return nil
	}
	t.composeSource = t.Record.Text("docker_compose_raw")
	if php.Blank(t.composeSource) {
		resource, err := redaction.Load(t.Unit.Ctx, t.Unit.Tx, map[string]string{"application": "Application", "service": "Service"}[t.Type], t.Record.ID())
		if err != nil {
			return err
		}
		generated := t.Record.Text("docker_compose")
		redacted, err := resource.Compose(*t.Unit.Principal(), &generated)
		if err != nil {
			return err
		}
		t.composeSource = *redacted
	}
	var err error
	if t.assignments, err = compose.Assignments(t.composeSource); err != nil {
		return err
	}
	if t.Type == "service" {
		t.endpoints, err = endpointVariables(t.Unit, t.Record)
	}
	return err
}

// endpointVariables is Service::endpointVariableKeys().
func endpointVariables(u *apiwrite.Unit, service *apiwrite.Record) ([]string, error) {
	parsed, err := composestore.LoadService(u, service)
	if err != nil {
		return nil, err
	}
	return compose.EndpointVariables(parsed.State)
}

func (t *envTable) showPreview() bool {
	return t.Type == "application" && !php.Blank(t.Record.Raw("git_repository")) && php.Blank(t.Record.Raw("dockerfile"))
}

func (t *envTable) setting(field string) bool {
	return t.settings != nil && apiwrite.Bool(t.settings.Raw(field))
}

func (t *envTable) sorted() bool { return t.setting("is_env_sorting_enabled") }

// leavesPreviewEmpty is canLeavePreviewValueEmpty(): one new variable can leave its preview value empty.
func (t *envTable) leavesPreviewEmpty() bool {
	if !t.showPreview() {
		return false
	}
	return t.settings == nil || t.settings.Raw("use_production_values_in_previews") == nil || t.setting("use_production_values_in_previews")
}

func (t *envTable) showsHardcoded() bool {
	return t.Type == "service" || t.Type == "application" && t.Record.Text("build_pack") == "dockercompose"
}

func (t *envTable) serviceOptions() []string {
	names := []string{}
	for _, a := range t.assignments {
		if php.Truthy(a.Service) && !slices.Contains(names, a.Service) {
			names = append(names, a.Service)
		}
	}
	slices.SortStableFunc(names, func(a, b string) int { return php.Compare(a, b) })
	return names
}

// selfReferencing tells that the .env file gives the value: "KEY", "KEY=$KEY" or "KEY=${KEY:-default}".
func selfReferencing(a compose.Assignment) bool {
	value, _ := a.Value.(string)
	return a.IsPassthrough || compose.DirectReference(value) == a.Key && a.Key != ""
}

// hardcodedKeys are the variables that the Compose file sets, so the page shows no editable row for them.
func (t *envTable) hardcodedKeys() []string {
	if !t.showsHardcoded() {
		return nil
	}
	var editable, keys []string
	for _, a := range t.assignments {
		if selfReferencing(a) {
			editable = append(editable, a.Key)
		}
	}
	for _, a := range t.assignments {
		if !slices.Contains(editable, a.Key) && !hasPrefix(a.Key, endpointKeys) && !slices.Contains(t.endpoints, a.Key) && !slices.Contains(keys, a.Key) {
			keys = append(keys, a.Key)
		}
	}
	return keys
}

// allHardcoded has the variables of the Compose file without the filters of the page.
func (t *envTable) allHardcoded(preview bool) []compose.Assignment {
	if preview && !t.showPreview() || !t.showsHardcoded() {
		return nil
	}
	var list []compose.Assignment
	for _, a := range t.assignments {
		if !selfReferencing(a) && !hasPrefix(a.Key, endpointKeys) && !slices.Contains(t.endpoints, a.Key) {
			if !t.canView {
				a.Value = nil
			}
			list = append(list, a)
		}
	}
	return list
}

func (t *envTable) hardcoded(preview bool) []compose.Assignment {
	if list, ok := t.hardcodedCache[preview]; ok {
		return list
	}
	list := slices.DeleteFunc(t.allHardcoded(preview), func(a compose.Assignment) bool {
		return t.search != "" && !strings.Contains(strings.ToLower(a.Key), strings.ToLower(t.search)) || len(t.services) > 0 && !slices.Contains(t.services, a.Service)
	})
	if t.sorted() {
		slices.SortStableFunc(list, func(a, b compose.Assignment) int { return php.Compare(a.Key, b.Key) })
	}
	t.hardcodedCache[preview] = list
	return list
}

// managed gives the condition and the order of the rows in the database.
func (t *envTable) managed(preview bool) (where, order string, args []any, err error) {
	add := func(condition string, value any) {
		args = append(args, value)
		where += " AND " + fmt.Sprintf(condition, len(args))
	}
	where = "true"
	add("resourceable_type=$%d", t.Record.Model.Class)
	add("resourceable_id=$%d", t.Record.ID())
	add("is_preview=$%d", preview)
	required, err := t.Unit.List("environment_variable", "id", where+" AND is_required", args...)
	if err != nil {
		return "", "", nil, err
	}
	missing := []string{}
	for _, variable := range required {
		if empty, err := t.reallyRequired(variable); err != nil {
			return "", "", nil, err
		} else if empty {
			missing = append(missing, strconv.FormatInt(variable.ID(), 10))
		}
	}
	if keys := append(t.hardcodedKeys(), t.endpoints...); len(keys) > 0 {
		add("key<>ALL($%d)", keys)
	}
	if len(t.services) > 0 {
		where += " AND false"
	}
	if t.search != "" {
		add(`lower(key) LIKE $%d ESCAPE '\'`, "%"+strings.NewReplacer(`%`, `\%`, `_`, `\_`, `\`, `\\`).Replace(strings.ToLower(t.search))+"%")
	}
	const magic = "(key LIKE 'SERVICE_FQDN%' OR key LIKE 'SERVICE_URL%' OR key LIKE 'SERVICE_NAME%')"
	if slices.Contains(t.filters, "managed") {
		where += " AND " + magic
	} else if slices.Contains(t.filters, "user") {
		where += " AND NOT " + magic
	}
	for _, filter := range envFlagFilters {
		if slices.Contains(t.filters, filter) {
			where += " AND is_" + filter
		}
	}
	if len(missing) > 0 {
		order = "CASE WHEN id IN (" + strings.Join(missing, ",") + ") THEN 0 ELSE 1 END, "
	}
	order += "CASE WHEN " + magic + " THEN 0 ELSE 1 END, "
	switch {
	case t.sort == "name_desc":
		order += "key DESC"
	case t.sort == "name_asc" || t.sorted():
		order += "key"
	default:
		order += `"order", id`
	}
	return where, order, args, nil
}

// reallyRequired is $variable->is_really_required.
func (t *envTable) reallyRequired(variable *apiwrite.Record) (bool, error) {
	if !apiwrite.Bool(variable.Raw("is_required")) {
		return false, nil
	}
	value, err := t.owner.RealValue(variable, envvars.Everything)
	return value == nil || *value == "", err
}

// envSegment is one part of the list. The page shows the parts one after the other.
type envSegment struct {
	hardcoded, preview bool
	count              int
}

func (t *envTable) segments() ([]envSegment, error) {
	var segments []envSegment
	for _, preview := range []bool{false, true} {
		if preview && (!t.showPreview() || t.scope == "production") || !preview && t.scope == "preview" {
			continue
		}
		where, _, args, err := t.managed(preview)
		if err != nil {
			return nil, err
		}
		segment := envSegment{preview: preview}
		if err := t.Unit.Tx.QueryRowContext(t.Unit.Ctx, "SELECT count(*) FROM environment_variables WHERE "+where, args...).Scan(&segment.count); err != nil {
			return nil, err
		}
		segments = append(segments, segment)
		if t.showsHardcoded() && !slices.ContainsFunc(t.filters, func(filter string) bool { return filter != "managed" }) {
			segments = append(segments, envSegment{hardcoded: true, preview: preview, count: len(t.hardcoded(preview))})
		}
	}
	return segments, nil
}

// envRow has a variable of the database or of the Compose file.
type envRow struct {
	variable  *apiwrite.Record
	hardcoded compose.Assignment
	preview   bool
	index     int
}

// rows gives the rows of the current page.
func (t *envTable) rows(segments []envSegment, page int) ([]envRow, error) {
	offset, remaining := (page-1)*t.perPage, t.perPage
	var rows []envRow
	for _, segment := range segments {
		if offset >= segment.count {
			offset -= segment.count
			continue
		}
		take := min(remaining, segment.count-offset)
		if segment.hardcoded {
			for i, a := range t.hardcoded(segment.preview)[offset : offset+take] {
				rows = append(rows, envRow{hardcoded: a, preview: segment.preview, index: offset + i})
			}
		} else {
			where, order, args, err := t.managed(segment.preview)
			if err != nil {
				return nil, err
			}
			list, err := t.Unit.List("environment_variable", fmt.Sprintf("%s LIMIT %d OFFSET %d", order, take, offset), where, args...)
			if err != nil {
				return nil, err
			}
			for _, variable := range list {
				rows = append(rows, envRow{variable: variable, preview: segment.preview})
			}
		}
		if remaining -= take; remaining <= 0 {
			break
		}
		offset = 0
	}
	return rows, nil
}

// composeInfo is composeInfoFor(): the default only for users who can update the resource.
func (t *envTable) composeInfo(key string) (*compose.VariableInfo, error) {
	info, err := compose.VariableInfoOf(t.composeSource, key)
	if info != nil && !t.canUpdate {
		info.Default = nil
	}
	return info, err
}

// sameAsProduction tells whether a preview variable has the production value.
func (t *envTable) sameAsProduction(variable *apiwrite.Record) (bool, error) {
	if !t.showPreview() || !apiwrite.Bool(variable.Raw("is_preview")) {
		return false, nil
	}
	value, err := envvars.Value(t.Unit, variable)
	if err != nil || value == nil || php.Blank(*value) {
		return false, err
	}
	if apiwrite.Bool(variable.Raw("is_production_value_copy")) {
		return true, nil
	}
	list, err := t.owner.List(false)
	if err != nil {
		return false, err
	}
	var production *apiwrite.Record
	for _, other := range list {
		if other.Text("key") != variable.Text("key") {
			continue
		}
		if value, err := envvars.Value(t.Unit, other); err != nil {
			return false, err
		} else if value != nil && !php.Blank(*value) {
			production = other
		}
	}
	if production == nil {
		return false, nil
	}
	return t.owner.HasSameValue(variable, production)
}

// devText is devViewText(): the variables as a .env text.
func (t *envTable) devText(preview bool) (string, error) {
	list, err := t.owner.List(preview)
	if err != nil {
		return "", err
	}
	missing := func(variable *apiwrite.Record) int {
		if apiwrite.Bool(variable.Raw("is_required")) && apiwrite.String(variable.Raw("value")) == "" {
			return 0
		}
		return 1
	}
	order := map[int64]int{}
	if t.sorted() {
		// The collation of the database decides.
		rows, err := t.Unit.List("environment_variable", "key", "resourceable_type=$1 AND resourceable_id=$2", t.Record.Model.Class, t.Record.ID())
		if err != nil {
			return "", err
		}
		for i, row := range rows {
			order[row.ID()] = i
		}
	}
	slices.SortStableFunc(list, func(a, b *apiwrite.Record) int {
		if by := missing(a) - missing(b); by != 0 {
			return by
		}
		if t.sorted() {
			return order[a.ID()] - order[b.ID()]
		}
		return orderOf(a) - orderOf(b)
	})
	withContainers := len(containerNames(t.Page)) > 0
	var lines []string
	for _, variable := range list {
		key := variable.Text("key")
		if hasPrefix(key, endpointKeys) || slices.Contains(t.endpoints, key) {
			continue
		}
		line, err := envvars.DevViewLine(t.Unit, variable, t.canView, withContainers)
		if err != nil {
			return "", err
		}
		hint, err := t.defaultHint(variable)
		if err != nil {
			return "", err
		}
		lines = append(lines, hint+line)
	}
	return strings.Join(lines, "\n"), nil
}

// orderOf sorts a variable without an order last, as PostgreSQL does.
func orderOf(variable *apiwrite.Record) int {
	if variable.Raw("order") == nil {
		return 1 << 40
	}
	return php.Int(apiwrite.String(variable.Raw("order")))
}

// defaultHint is composeDefaultHint(). A hidden or locked value counts as empty.
func (t *envTable) defaultHint(variable *apiwrite.Record) (string, error) {
	if t.canView && !apiwrite.Bool(variable.Raw("is_shown_once")) {
		value, err := envvars.Value(t.Unit, variable)
		if err != nil || value != nil && !php.Blank(*value) {
			return "", err
		}
	}
	if !t.showsHardcoded() {
		return "", nil
	}
	info, err := t.composeInfo(variable.Text("key"))
	if err != nil || info == nil || info.Default == nil || php.Blank(*info.Default) || strings.Contains(*info.Default, "\n") {
		return "", err
	}
	return "# Compose default: " + *info.Default + "\n", nil
}

// containerNames is composeServiceNamesForEnvironmentScope().
func containerNames(p *webresource.Page) []string {
	if p.Type != "service" && !(p.Type == "application" && p.Record.Text("build_pack") == "dockercompose") || php.Blank(p.Record.Raw("docker_compose_raw")) {
		return []string{}
	}
	return append([]string{}, compose.ServiceNames(p.Record.Text("docker_compose_raw"))...)
}
