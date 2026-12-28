package servertransfer

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/notify"
	"app/internal/sshkeys"
	"app/models"
)

// deployment is what a server moves with it: the resources, and the records that they need.
type exporter struct {
	*apiwrite.Unit
	server       *apiwrite.Record
	settings     *apiwrite.Record
	team         int64
	destinations map[string]string // Class|id => uuid.
	applications []*apiwrite.Record
	databases    []*apiwrite.Record
	services     []*apiwrite.Record
	runner       *apiwrite.Record

	keys, githubApps, gitlabApps, giteaApps, storages, tokens []*apiwrite.Record
	warnings                                                  []any
	leftOutLinks                                              int
}

// Export is ServerTransferExporter::export(): the server with every record that
// moves with it, and all secrets as plain text. The caller must have checked
// that the user may read the secrets of the team.
func Export(u *apiwrite.Unit, server *apiwrite.Record, version string) (bundle *apiwrite.Map, err error) {
	defer caught(&err)
	if server.ID() == 0 {
		return nil, Problem("The Coolify host (localhost) cannot be transferred between instances.")
	}
	e := &exporter{Unit: u, server: server, team: apiwrite.Int(server.Raw("team_id")), destinations: map[string]string{}, warnings: []any{}}
	key := e.find("private_key", server.Raw("private_key_id"))
	if key == nil {
		return nil, Problem("Server has no private key to export.")
	}
	if apiwrite.Int(key.Raw("team_id")) != e.team {
		return nil, Problem("The server private key does not belong to the server team. Select a private key of this team first.")
	}
	if e.settings = first(e.list("server_setting", "id", "server_id=$1", server.ID())); e.settings == nil {
		return nil, Problem("Server has no settings to export.")
	}
	e.loadResources()
	// A bundle is for one server, and an additional destination can be on another host.
	if must(u.Exists("additional_destinations WHERE server_id=$1 OR application_id=ANY($2)", server.ID(), ids(e.applications))) {
		return nil, Problem("This server cannot be transferred because one or more applications use additional destinations (multi-server / multi-destination deploy). Remove all additional destinations from those applications, then retry the export.")
	}
	projects := e.projects()
	e.loadDependencies(key)
	dns := e.dnsRecords()
	integrations := e.integrationTokens(dns)

	serverVariables := e.sharedVariables("type='server' AND server_id=$1", server.ID())
	dnsWarnings := e.warnings
	e.warnings = []any{}
	projectPayloads := []any{}
	for _, project := range projects {
		projectPayloads = append(projectPayloads, e.project(project))
	}
	projectWarnings := e.warnings
	warnings := slices.Concat(e.resourceWarnings(), dnsWarnings, projectWarnings)
	if must(models.ExistsOwned[models.ImageScanIgnore](u.Ctx, e.team, "resource_type IS NULL")) {
		warnings = append(warnings, "Team-wide vulnerability ignores stay on this instance.")
	}
	if must(models.Exists[models.ProxyConfigurationVersion](u.Ctx, "server_id=$1", server.ID())) {
		warnings = append(warnings, "The proxy configuration history stays on this instance. The current proxy configuration is transferred.")
	}
	if e.leftOutLinks > 0 {
		noun, verb := "links", "are"
		if e.leftOutLinks == 1 {
			noun, verb = "link", "is"
		}
		warnings = append(warnings, fmt.Sprintf("%d %s between resources on the environment canvas %s not transferred, because one of the linked resources stays on this instance.", e.leftOutLinks, noun, verb))
	}

	var runner any
	if e.runner != nil {
		runner = e.runnerConfig()
	}
	return wrap(u, version, apiwrite.M(
		"source_instance", apiwrite.M("url", instanceURL(u), "name", notify.AppName()),
		"warnings", warnings,
		"post_transfer_checklist", e.checklist(),
		"private_key", e.privateKey(key),
		"private_keys", each(e.keys, e.privateKey),
		"github_apps", each(e.githubApps, e.githubApp),
		"gitlab_apps", each(e.gitlabApps, e.gitlabApp),
		"gitea_apps", each(e.giteaApps, e.giteaApp),
		"s3_storages", each(e.storages, e.storage),
		"cloud_provider_tokens", each(e.tokens, func(token *apiwrite.Record) *apiwrite.Map {
			return e.fields(token, "uuid", "provider", "token", "name", "description")
		}),
		"integration_tokens", each(integrations, func(token *apiwrite.Record) *apiwrite.Map {
			return e.fields(token, "uuid", "provider", "name", "token", "capabilities", "metadata")
		}),
		"dns_zones", each(dns.zones(), e.dnsZone),
		"managed_dns_records", each(dns.records, dns.record),
		"ssl_certificates", e.certificates(),
		"image_scan_policies", e.scanPolicies(),
		"image_scan_ignores", e.scanIgnores(),
		"volume_backups", e.volumeBackups(),
		"server", e.serverPayload(),
		"destinations", e.destinationPayloads(),
		"github_runner_config", runner,
		"shared_environment_variables", apiwrite.M("server", serverVariables, "team", e.teamVariables(serverVariables, projectPayloads)),
		"projects", projectPayloads,
	)), nil
}

func instanceURL(u *apiwrite.Unit) string {
	if settings := must(models.Find[models.InstanceSettings](u.Ctx, 0)); settings != nil && settings.FQDN != nil && apiwrite.Bool(*settings.FQDN) {
		return strings.TrimRight(*settings.FQDN, "/")
	}
	return strings.TrimRight(notify.AppURL(), "/")
}

func (e *exporter) list(kind, order, where string, args ...any) []*apiwrite.Record {
	return must(e.List(kind, order, where, args...))
}

// find is Model::find().
func (e *exporter) find(kind string, id any) *apiwrite.Record {
	if id == nil {
		return nil
	}
	return first(e.list(kind, "id", "id=$1", id))
}

// owned loads a credential that must belong to the team of the server. A record
// of another team is never exported, so a broken reference stops the export
// instead of leaking its secrets.
func (e *exporter) owned(kind, label string, id any) *apiwrite.Record {
	record := first(e.list(kind, "id", "id=$1 AND team_id=$2", id, e.team))
	if record == nil {
		panic(stop{Problem(fmt.Sprintf("A %[1]s used on this server does not belong to the server team. Select a %[1]s of this team first.", label))})
	}
	return record
}

func first(records []*apiwrite.Record) *apiwrite.Record {
	if len(records) == 0 {
		return nil
	}
	return records[0]
}

func each(records []*apiwrite.Record, payload func(*apiwrite.Record) *apiwrite.Map) []any {
	list := []any{}
	for _, record := range records {
		list = append(list, payload(record))
	}
	return list
}

func (e *exporter) attribute(record *apiwrite.Record, field string) any {
	value, err := e.Attribute(record, field)
	if err != nil {
		panic(stop{Problem(fmt.Sprintf("Cannot decrypt %s of %s %s. This instance APP_KEY does not match the key that encrypted the data. Restore the original APP_KEY or save the value again.",
			field, strings.ReplaceAll(record.Model.Type, "_", " "), record.UUID()))})
	}
	return value
}

// fields reads the columns that the bundle has under their own name.
func (e *exporter) fields(record *apiwrite.Record, names ...string) *apiwrite.Map {
	out := apiwrite.M()
	for _, name := range names {
		out.Set(name, e.attribute(record, name))
	}
	return out
}

// flags are fields that the bundle has as true or false. A missing value is false.
func flags(out *apiwrite.Map, record *apiwrite.Record, names ...string) {
	for _, name := range names {
		out.Set(name, apiwrite.Bool(record.Get(name)))
	}
}

func isoOf(value any) any {
	if value == nil {
		return nil
	}
	return must(parseTimestamp(value)).Format(isoTime)
}

func (e *exporter) loadResources() {
	for _, kind := range []string{"standalone_docker", "swarm_docker"} {
		for _, destination := range e.list(kind, "id", "server_id=$1", e.server.ID()) {
			e.destinations[destination.Model.Class+"|"+fmt.Sprint(destination.ID())] = destination.UUID()
		}
	}
	const placed = `(destination_type='App\Models\StandaloneDocker' AND destination_id IN (SELECT id FROM standalone_dockers WHERE server_id=$1)
 OR destination_type='App\Models\SwarmDocker' AND destination_id IN (SELECT id FROM swarm_dockers WHERE server_id=$1))`
	e.applications = e.list("application", "id", placed, e.server.ID())
	for _, kind := range apiwrite.Databases {
		condition := placed
		if kind == "standalone_postgresql" {
			condition += " AND id<>0"
		}
		e.databases = append(e.databases, e.list(kind, "id", condition, e.server.ID())...)
	}
	e.services = e.list("service", "id", "server_id=$1", e.server.ID())
	e.runner = first(e.list("github_runner_config", "id", "server_id=$1", e.server.ID()))
}

func (e *exporter) resources() []*apiwrite.Record {
	return slices.Concat(e.applications, e.databases, e.services)
}

func ids(records []*apiwrite.Record) []int64 {
	list := []int64{}
	for _, record := range records {
		list = append(list, record.ID())
	}
	return list
}

func (e *exporter) environmentIDs() []int64 {
	list := []int64{}
	for _, resource := range e.resources() {
		if id := resource.Raw("environment_id"); id != nil && !slices.Contains(list, apiwrite.Int(id)) {
			list = append(list, apiwrite.Int(id))
		}
	}
	return list
}

func (e *exporter) projects() []*apiwrite.Record {
	const used = "id IN (SELECT project_id FROM environments WHERE id=ANY($1))"
	projects := e.list("project", "name", used, e.environmentIDs())
	if slices.ContainsFunc(projects, func(p *apiwrite.Record) bool { return apiwrite.Int(p.Raw("team_id")) != e.team }) {
		panic(stop{Problem("Some resources on this server belong to a project of another team. Move them to a project of this team first.")})
	}
	return projects
}

// loadDependencies collects the credentials that the resources use.
func (e *exporter) loadDependencies(key *apiwrite.Record) {
	e.keys = []*apiwrite.Record{key}
	addKey := func(id any) {
		if apiwrite.Bool(id) {
			e.keys = append(e.keys, e.owned("private_key", "private key", id))
		}
	}
	// System-wide sources belong to the instance, so they are not copied. The application still records the
	// uuid, and the import links it to a system-wide source of the target.
	addSource := func(kind string, list *[]*apiwrite.Record, id any) {
		source := e.find(kind, id)
		if source == nil || apiwrite.Bool(source.Get("is_system_wide")) {
			return
		}
		if apiwrite.Int(source.Raw("team_id")) != e.team {
			panic(stop{Problem("A git source used on this server does not belong to the server team. Select a git source of this team first.")})
		}
		*list = append(*list, source)
		addKey(source.Raw("private_key_id"))
	}
	if e.runner != nil {
		addSource("github_app", &e.githubApps, e.runner.Raw("github_app_id"))
	}
	for _, application := range e.applications {
		addKey(application.Raw("private_key_id"))
		switch application.Text("source_type") {
		case `App\Models\GithubApp`:
			addSource("github_app", &e.githubApps, application.Raw("source_id"))
		case `App\Models\GitlabApp`:
			addSource("gitlab_app", &e.gitlabApps, application.Raw("source_id"))
		case `App\Models\GiteaApp`:
			addSource("gitea_app", &e.giteaApps, application.Raw("source_id"))
		}
	}

	storages := []int64{}
	add := func(kind string, schedules []*apiwrite.Record) {
		for _, schedule := range schedules {
			if id := schedule.Raw("s3_storage_id"); apiwrite.Bool(id) {
				storages = append(storages, apiwrite.Int(id))
			}
			storages = append(storages, e.selectedIDs(kind, schedule)...)
		}
	}
	for _, database := range e.allDatabases() {
		add("database", e.databaseBackups(database))
	}
	for _, volume := range e.volumes() {
		add("volume", e.volumeSchedules(volume))
	}
	slices.Sort(storages)
	storages = slices.Compact(storages)
	e.storages = must(models.ListOwnedRecords[models.S3Storage](e.Unit, e.team, "id", "id=ANY($2)", storages))
	if len(e.storages) != len(storages) {
		panic(stop{Problem("An S3 storage used by a backup on this server does not belong to the server team. Select an S3 storage of this team first.")})
	}
	for _, storage := range e.storages {
		addKey(storage.Raw("private_key_id")) // An SFTP storage can log in with a key.
	}
	if id := e.server.Raw("cloud_provider_token_id"); apiwrite.Bool(id) {
		e.tokens = []*apiwrite.Record{e.owned("cloud_provider_token", "cloud provider token", id)}
	}
	e.keys, e.githubApps, e.gitlabApps, e.giteaApps = unique(e.keys), unique(e.githubApps), unique(e.gitlabApps), unique(e.giteaApps)
}

// allDatabases are the standalone databases, and the databases of Compose applications and services.
func (e *exporter) allDatabases() []*apiwrite.Record {
	list := slices.Clone(e.databases)
	for _, application := range e.applications {
		list = append(list, e.parts("service_database", application)...)
	}
	for _, service := range e.services {
		list = append(list, e.parts("service_database", service)...)
	}
	return list
}

// parts are the containers of a service, or the databases of a Compose application.
func (e *exporter) parts(kind string, parent *apiwrite.Record) []*apiwrite.Record {
	return e.list(kind, "id", parent.Model.Type+"_id=$1", parent.ID())
}

func (e *exporter) previews(application *apiwrite.Record) []*apiwrite.Record {
	return e.list("application_preview", "pull_request_id DESC", "application_id=$1", application.ID())
}

func (e *exporter) morph(kind, relation, order string, of *apiwrite.Record) []*apiwrite.Record {
	return e.list(kind, order, relation+"_type=$1 AND "+relation+"_id=$2", of.Model.Class, of.ID())
}

func (e *exporter) databaseBackups(database *apiwrite.Record) []*apiwrite.Record {
	return e.morph("scheduled_database_backup", "database", "id", database)
}

func (e *exporter) volumeSchedules(volume *apiwrite.Record) []*apiwrite.Record {
	return e.morph("scheduled_volume_backup", "backupable", "id", volume)
}

// volumes are the volumes, and then the files, of every resource whose volume backups move.
func (e *exporter) volumes() []*apiwrite.Record {
	owners := []*apiwrite.Record{}
	for _, application := range e.applications {
		owners = append(append(append(owners, application), e.parts("service_database", application)...), e.previews(application)...)
	}
	owners = append(owners, e.databases...)
	for _, service := range e.services {
		owners = append(append(owners, e.parts("service_application", service)...), e.parts("service_database", service)...)
	}
	list := []*apiwrite.Record{}
	for _, owner := range owners {
		list = append(list, e.morph("local_persistent_volume", "resource", "id", owner)...)
		if owner.Model.Type != "application_preview" {
			list = append(list, e.morph("local_file_volume", "resource", "id", owner)...)
		}
	}
	return list
}

func (e *exporter) selectedIDs(kind string, schedule *apiwrite.Record) []int64 {
	rows := must(e.Tx.QueryContext(e.Ctx, fmt.Sprintf("SELECT s3_storage_id FROM scheduled_%[1]s_backup_s3_storage WHERE scheduled_%[1]s_backup_id=$1", kind), schedule.ID()))
	defer rows.Close()
	list := []int64{}
	for rows.Next() {
		var id int64
		check1(rows.Scan(&id))
		list = append(list, id)
	}
	check1(rows.Err())
	return list
}

func (e *exporter) resourceWarnings() []any {
	warnings := []any{}
	for _, key := range e.keys {
		if message := sshkeys.ValidationError(key.Text("private_key")); message != "" {
			warnings = append(warnings, "SSH key "+key.Text("name")+": "+message+" The key moves unchanged. Rotate it to an Ed25519 key after the transfer.")
		}
	}
	for _, source := range [][3]string{{"github_app", "GitHub"}, {"gitlab_app", "GitLab"}, {"gitea_app", "Gitea"}} {
		class := apiwrite.ModelOf(source[0]).Class
		if must(e.Exists("applications WHERE id=ANY($1) AND source_type=$2 AND source_id IN (SELECT id FROM "+source[0]+"s WHERE is_system_wide)", ids(e.applications), class)) {
			warnings = append(warnings, fmt.Sprintf("Some applications use a system-wide %[1]s App, which is not exported. On import, Coolify will re-link to a matching system-wide %[1]s App on the target instance (by UUID) if one exists.", source[1]))
		}
	}
	if must(e.Exists(`application_deployment_queues WHERE application_id=ANY($1) AND pull_request_id<>0 AND github_deployment_id IS NOT NULL
 AND (github_deployment_state IS NULL OR github_deployment_state<>'inactive')`, texts(ids(e.applications)))) {
		warnings = append(warnings, "Deployment history is not transferred, so the target instance cannot mark the GitHub Deployments of current preview deployments as inactive when their pull requests close. Mark them as inactive on GitHub, or redeploy the previews on the target instance.")
	}
	if len(e.storages) > 0 {
		warnings = append(warnings, "S3 storage credentials were exported. Confirm endpoint access from the target instance and that bucket policies still apply.")
	}
	return warnings
}

func texts(ids []int64) []string {
	list := []string{}
	for _, id := range ids {
		list = append(list, fmt.Sprint(id))
	}
	return list
}

// checklist are the manual steps after the transfer. {target_url} stands for the URL of the target.
func (e *exporter) checklist() []any {
	steps := []any{}
	if slices.ContainsFunc(e.resources(), func(r *apiwrite.Record) bool { return filled(r.Get("config_key")) }) {
		steps = append(steps, "Some resources were managed by coolify.json. Link their environments again on {target_url}: the link does not move with the server.")
	}
	manual := []string{}
	for _, application := range e.applications {
		if application.Raw("build_pack") == "dockerimage" || !filled(application.Get("git_repository")) {
			continue
		}
		if source := e.source(application); source == nil || apiwrite.Bool(source.Get("is_public")) {
			manual = append(manual, application.Text("name"))
		}
	}
	if len(manual) > 0 {
		steps = append(steps, "If a repository of these applications has a manual webhook to Coolify, change its URL to the target: "+strings.Join(manual, ", ")+
			". Use {target_url}/webhooks/source/github/events/manual, {target_url}/webhooks/source/gitlab/events/manual, {target_url}/webhooks/source/bitbucket/events/manual, or {target_url}/webhooks/source/gitea/events/manual.")
	}
	for _, app := range e.githubApps {
		steps = append(steps, "On GitHub, open the settings of GitHub App "+app.Text("name")+". Set the Webhook URL to {target_url}/webhooks/source/github/events, the Setup URL to {target_url}/webhooks/source/github/install, and the Callback URL to {target_url}/login/github/app.")
	}
	for _, app := range e.gitlabApps {
		steps = append(steps, "In GitLab, open Settings > Webhooks of every project that uses GitLab App "+app.Text("name")+", and set the webhook URL to {target_url}/webhooks/source/gitlab/events.")
	}
	for _, app := range e.giteaApps {
		steps = append(steps, "In Gitea, open the OAuth2 application of Gitea App "+app.Text("name")+" and set the redirect URI to {target_url}/webhooks/source/gitea/redirect. Then set the webhook URL of every repository that uses it to {target_url}/webhooks/source/gitea/events.")
	}
	if e.runner != nil {
		steps = append(steps, "After the GitHub App sends webhooks to {target_url}, open this server there, check the runner requirements, and enable GitHub runners. Enabling them stops runners that another Coolify instance started on this server.")
	}
	return append(steps, "This instance keeps a copy of the SSH key of the server. On {target_url}, open the SSH key of the server in Security > Private Keys and use Rotate key. It moves the server to a new key and removes the old public key from ~/.ssh/authorized_keys on the server.")
}

var sourceKinds = map[string]string{`App\Models\GithubApp`: "github_app", `App\Models\GitlabApp`: "gitlab_app", `App\Models\GiteaApp`: "gitea_app"}

func (e *exporter) source(application *apiwrite.Record) *apiwrite.Record {
	if kind := sourceKinds[application.Text("source_type")]; kind != "" {
		return e.find(kind, application.Raw("source_id"))
	}
	return nil
}

// reference is one pattern of a team variable in a value.
var teamReference = regexp.MustCompile(`{{\s*team\.(.+?)\s*}}`)

// teamVariables are the shared variables of the team that an exported variable names as {{team.KEY}}.
func (e *exporter) teamVariables(server, projects []any) []any {
	keys := []string{}
	add := func(variables any) {
		for _, variable := range objects(variables) {
			value, _ := variable.Get("value").(string)
			for _, match := range teamReference.FindAllStringSubmatch(value, -1) {
				keys = append(keys, match[1])
			}
		}
	}
	add(server)
	for _, project := range objects(projects) {
		add(project.Get("shared_environment_variables"))
		for _, environment := range objects(project.Get("environments")) {
			add(environment.Get("shared_environment_variables"))
			for _, kind := range []string{"applications", "databases", "services"} {
				for _, resource := range objects(environment.Get(kind)) {
					add(resource.Get("environment_variables"))
					add(resource.Get("environment_variables_preview"))
					if kind == "services" {
						for _, part := range objects(resource.Get("applications")) {
							add(part.Get("environment_variables"))
						}
					}
				}
			}
		}
	}
	if len(keys) == 0 {
		return []any{}
	}
	return e.sharedVariables("type='team' AND team_id=$1 AND key=ANY($2)", e.team, keys)
}
