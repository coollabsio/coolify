package composestore

import (
	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/envvars"
	"app/internal/phpvalue"
	"app/internal/sqltext"
	"app/models"
)

func newStore(u *apiwrite.Unit, resource *apiwrite.Record) (store, error) {
	owner, err := envvars.OwnerOf(u, resource)
	return store{unit: u, owner: owner, rows: map[any]*apiwrite.Record{}, owners: map[any]*apiwrite.Record{}}, err
}

// LoadService reads the state of a service that the caller locked.
func LoadService(u *apiwrite.Unit, service *apiwrite.Record) (*Service, error) {
	base, err := newStore(u, service)
	if err != nil {
		return nil, err
	}
	s := &Service{store: base, Record: service}
	resource, err := s.resource()
	if err != nil {
		return nil, err
	}
	resource.EscapeLabels = flagOr(service, "is_container_label_escape_enabled", true)
	resource.IncludeDefaults = flagOr(service, "include_coolify_default_variables", true)
	s.State = &compose.Service{Resource: *resource, Type: apiwrite.String(service.Raw("service_type"))}
	template, err := FindTemplate(u, s.State.Type)
	if err != nil {
		return nil, err
	}
	if template != nil && template.Port != 0 {
		s.State.TemplatePort = &template.Port
	}
	for _, kind := range []string{"service_application", "service_database"} {
		rows, err := u.List(kind, "id", "service_id=$1", service.ID())
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			part, err := s.part(row)
			if err != nil {
				return nil, err
			}
			s.State.Parts = append(s.State.Parts, part)
		}
	}
	return s, nil
}

// LoadApplication reads the state of a Compose application that the caller locked.
func LoadApplication(u *apiwrite.Unit, application *apiwrite.Record) (*Application, error) {
	base, err := newStore(u, application)
	if err != nil {
		return nil, err
	}
	a := &Application{store: base, Record: application}
	resource, err := a.resource()
	if err != nil {
		return nil, err
	}
	settings := &models.ApplicationSetting{IncludeCoolifyDefaultVariables: true, UseProductionValuesInPreviews: true}
	if rows, err := models.List[models.ApplicationSetting](u.Ctx, "id", "application_id=$1", application.ID()); err != nil {
		return nil, err
	} else if len(rows) > 0 {
		settings = rows[0]
	}
	resource.EscapeLabels = settings.IsContainerLabelEscapeEnabled
	resource.IncludeDefaults = settings.IncludeCoolifyDefaultVariables
	a.State = &compose.Application{
		Resource: *resource, BuildPack: application.Text("build_pack"), FQDN: text(application, "fqdn"),
		DomainPortOverrides: array(application, "domain_port_overrides"), NoindexDomains: list(application, "noindex_domains"),
		ComposeDomains: text(application, "docker_compose_domains"), ImageOverrides: array(application, "docker_compose_image_overrides"),
		GitBranch: application.Text("git_branch"), PreviewURLTemplate: application.Text("preview_url_template"),
		Settings: compose.ApplicationSettings{
			ForceHTTPS: settings.IsForceHTTPSEnabled, PermanentRedirect: settings.IsPermanentRedirectEnabled,
			Gzip: settings.IsGzipEnabled, StripPrefix: settings.IsStripprefixEnabled,
			LogDrain: settings.IsLogDrainEnabled, ConnectToDockerNetwork: settings.ConnectToDockerNetwork,
			ConsistentContainerName: settings.IsConsistentContainerNameEnabled,
			CustomInternalName:      phpvalue.OrEmpty(settings.CustomInternalName), CustomContainerNamePrefix: phpvalue.OrEmpty(settings.CustomContainerNamePrefix),
			ProductionValuesInPreviews: settings.UseProductionValuesInPreviews,
			PublicPreviews:             settings.IsPreviewDeploymentsEnabled && settings.IsPrDeploymentsPublicEnabled,
			RawComposeDeployment:       settings.IsRawComposeDeploymentEnabled,
			CertificateResolver:        settings.TraefikCertificateResolver,
		},
	}
	a.State.BasicAuth, a.State.IPAllowlist = BasicAuth(application, resource.Server), application.Text("ip_allowlist")
	if a.State.Storages, err = a.storages(application); err != nil {
		return nil, err
	}
	previews, err := u.List("application_preview", "id", "application_id=$1", application.ID())
	if err != nil {
		return nil, err
	}
	for _, row := range previews {
		preview := &compose.Preview{
			ID: number(row.ID()), PullRequestID: number(apiwrite.Int(row.Raw("pull_request_id"))), FQDN: text(row, "fqdn"),
			DomainPortOverrides: array(row, "domain_port_overrides"), ComposeDomains: text(row, "docker_compose_domains"),
			KeepsProductionValue: flag(row, "keeps_production_values"),
		}
		a.rows[preview] = row
		a.State.Previews = append(a.State.Previews, preview)
	}
	databases, err := u.List("service_database", "id", "application_id=$1", application.ID())
	if err != nil {
		return nil, err
	}
	for _, row := range databases {
		database := &compose.Database{
			ID: number(row.ID()), Name: row.Text("name"), Image: rawText(row, "image"), CustomType: text(row, "custom_type"),
			IsRemoved: flag(row, "is_removed_from_compose"),
		}
		a.rows[database] = row
		a.State.Databases = append(a.State.Databases, database)
	}
	return a, nil
}

// BasicAuth reads the HTTP basic authentication settings of an application, and nil when it is off.
func BasicAuth(app *apiwrite.Record, server *compose.Server) *compose.BasicAuthSettings {
	username, password := app.Get("http_basic_auth_username"), app.Get("http_basic_auth_password")
	if !apiwrite.Bool(app.Get("is_http_basic_auth_enabled")) || username == nil || password == nil {
		return nil
	}
	cost := 10
	if value := app.Get("http_basic_auth_bcrypt_cost"); value != nil {
		cost = number(apiwrite.Int(value))
	}
	return &compose.BasicAuthSettings{
		Username: apiwrite.String(username), Password: apiwrite.String(password), BcryptCost: cost, Directive: server.CaddyLogAppend,
		Argon2id:     app.Text("http_basic_auth_hash_algorithm") == "argon2id" && server.CaddyArgon2id,
		Argon2Memory: uint32(apiwrite.Int(app.Get("http_basic_auth_argon2id_memory_cost"))), Argon2Time: uint32(apiwrite.Int(app.Get("http_basic_auth_argon2id_time_cost"))),
	}
}

// resource reads what a service and an application share.
func (s *store) resource() (*compose.Resource, error) {
	u, rec := s.unit, s.owner.Record
	version, err := release()
	if err != nil {
		return nil, err
	}
	r := &compose.Resource{
		UUID: rec.UUID(), Name: rec.Text("name"), ParsingVersion: ParsingVersion(rec.Text("compose_parsing_version")), ComposeRaw: rec.Text("docker_compose_raw"), Compose: text(rec, "docker_compose"),
		Version: version, Now: u.Now(), Generator: compose.RandomGenerator{}, RotatesKey: len(u.Crypt.Keys()) > 1,
	}
	if err := u.Tx.QueryRowContext(u.Ctx, "SELECT p.name,e.name FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1", s.owner.Environment).Scan(&r.Project, &r.Environment); err != nil {
		return nil, err
	}
	if err := u.Tx.QueryRowContext(u.Ctx, "SELECT network FROM "+sqltext.Name(apiwrite.Destination(rec.Text("destination_type")).Table)+" WHERE id=$1", rec.Raw("destination_id")).Scan(&r.Network); err != nil {
		return nil, err
	}
	if s.owner.Server == nil {
		return nil, errNoServer
	}
	if r.Server, err = LoadServer(u, *s.owner.Server); err != nil {
		return nil, err
	}
	variables, err := u.List("environment_variable", "id", "resourceable_type=$1 AND resourceable_id=$2", rec.Model.Class, rec.ID())
	if err != nil {
		return nil, err
	}
	for _, row := range variables {
		value, err := envvars.RecordValue(u, row)
		if err != nil {
			return nil, err
		}
		variable := &compose.Variable{
			ID: number(row.ID()), Key: row.Text("key"), Value: value, Comment: text(row, "comment"),
			IsPreview: flag(row, "is_preview"), IsRequired: flag(row, "is_required"), IsShared: flag(row, "is_shared"),
			IsShownOnce: flag(row, "is_shown_once"), IsLiteral: flag(row, "is_literal"), IsMultiline: flag(row, "is_multiline"),
			IsRuntime: flag(row, "is_runtime"), IsBuildtime: flag(row, "is_buildtime"), IsProductionCopy: flag(row, "is_production_value_copy"),
			PreserveNull: flag(row, "preserve_compose_null"), UsesLegacyEscaping: flag(row, "uses_legacy_escaping"),
			Services: list(row, "compose_services"),
		}
		s.rows[variable] = row
		r.Variables = append(r.Variables, variable)
	}
	for _, scope := range []struct {
		kind string
		id   int64
	}{{"team", s.owner.Team}, {"project", s.owner.Project}, {"environment", s.owner.Environment}, {"server", *s.owner.Server}} {
		shared, err := models.ListOwned[models.SharedEnvironmentVariable](u.Ctx, s.owner.Team, "id", "type=$2 AND "+sqltext.Name(scope.kind)+"_id=$3", scope.kind, scope.id)
		if err != nil {
			return nil, err
		}
		for _, row := range shared {
			r.Shared = append(r.Shared, compose.SharedVariable{Type: scope.kind, Key: row.Key, Value: row.Value.Text(u.Crypt)})
		}
	}
	return r, nil
}

func (s *store) part(row *apiwrite.Record) (*compose.Part, error) {
	storages, err := s.storages(row)
	if err != nil {
		return nil, err
	}
	part := &compose.Part{
		Storages: storages, ID: number(row.ID()), UUID: row.UUID(), Name: row.Text("name"), HumanName: text(row, "human_name"),
		IsDatabase: row.Model.Type == "service_database", Image: rawText(row, "image"), IsMigrated: flag(row, "is_migrated"),
		IsRemoved: flag(row, "is_removed_from_compose"), ExcludeFromStatus: flag(row, "exclude_from_status"),
		LogDrain: flag(row, "is_log_drain_enabled"), Ports: text(row, "ports"), FQDN: text(row, "fqdn"),
		DomainPortOverrides: array(row, "domain_port_overrides"), DomainEndpoints: array(row, "domain_endpoints"),
		NoindexDomains: list(row, "noindex_domains"), DomainDNSStatuses: array(row, "domain_dns_statuses"),
		IsDomainRemoved: flag(row, "is_domain_removed"), Redirect: text(row, "redirect"),
		ForceHTTPS: flagOr(row, "is_force_https_enabled", true), PermanentRedirect: flag(row, "is_permanent_redirect_enabled"),
		Gzip: flagOr(row, "is_gzip_enabled", true), StripPrefix: flagOr(row, "is_stripprefix_enabled", true),
		CertificateResolver: text(row, "traefik_certificate_resolver"),
	}
	s.rows[part] = row
	return part, nil
}

func (s *store) storages(owner *apiwrite.Record) (out compose.Storages, err error) {
	const where = "resource_type=$1 AND resource_id=$2"
	volumes, err := s.unit.List("local_persistent_volume", "id", where, owner.Model.Class, owner.ID())
	if err != nil {
		return out, err
	}
	for _, row := range volumes {
		volume := &compose.Volume{
			ID: number(row.ID()), Name: row.Text("name"), MountPath: row.Text("mount_path"), HostPath: text(row, "host_path"),
			IsExternal: flag(row, "is_external"), PreviewSuffix: flag(row, "is_preview_suffix_enabled"),
			IgnoreDriverOptions: flag(row, "ignores_compose_driver_options"),
		}
		s.rows[volume], s.owners[volume] = row, owner
		out.Volumes = append(out.Volumes, volume)
	}
	files, err := s.unit.List("local_file_volume", "id", where, owner.Model.Class, owner.ID())
	if err != nil {
		return out, err
	}
	for _, row := range files {
		backups, err := models.Exists[models.ScheduledVolumeBackup](s.unit.Ctx, `backupable_type='App\Models\LocalFileVolume' AND backupable_id=$1`, row.ID())
		if err != nil {
			return out, err
		}
		file := &compose.File{
			ID: number(row.ID()), FsPath: row.Text("fs_path"), MountPath: row.Text("mount_path"), VariableFsPath: text(row, "variable_fs_path"),
			Content: text(row, "content"), IsDirectory: flag(row, "is_directory"), IsHostFile: flag(row, "is_host_file"),
			PreviewSuffix: flag(row, "is_preview_suffix_enabled"), ComposeStatus: text(row, "compose_status"),
			Pending: flag(row, "pending_initialization"), HasBackups: backups,
		}
		s.rows[file], s.owners[file] = row, owner
		out.Files = append(out.Files, file)
	}
	return out, nil
}

// rawText is getRawOriginal(): the column without its accessor.
func rawText(rec *apiwrite.Record, field string) *string {
	raw := rec.Raw(field)
	if raw == nil {
		return nil
	}
	return new(php.String(raw))
}
