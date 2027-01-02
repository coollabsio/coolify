package servertransfer

import (
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/handoff"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/pictures"
	"app/internal/remote"
	"app/internal/servers"
	"app/models"
)

// Options are the choices of an import. Preserve keeps the uuids of the bundle, and Adopt keeps the running containers.
type Options struct {
	Team                    int64
	DryRun, Preserve, Adopt bool
	// SafeURL is App\Rules\SafeWebhookUrl for the endpoint of a storage: Call.SafeWebhookURL.
	SafeURL func(outbound.Rule) apiwrite.RuleFunc
	Version string
}

// Invalid is a ValidationException: the messages of a bundle that this instance cannot import.
type Invalid struct{ *apiwrite.Errors }

func (i Invalid) Error() string { return i.Summary() }

func invalid(field string, messages ...string) error {
	errs := apiwrite.NewErrors()
	for _, message := range messages {
		errs.Add(field, message)
	}
	return Invalid{errs}
}

// importer writes the records of one bundle. made has each imported record under the uuid that it has in the bundle.
type importer struct {
	*apiwrite.Unit
	Options
	server               *models.Server
	destinations         []destination
	made                 map[string]map[string]*apiwrite.Record
	grants               map[string][]tokenGrant // By the source environment UUID.
	existingEnvironments map[int64]bool
	zones                map[string]*models.DnsProviderZone // By the uuid in the bundle.
	created              *apiwrite.Map
	warnings             []any
	sent                 int // The number of warnings that came with the bundle.
	// gitSources are the applications whose Git source needs a check: a system-wide one of the source instance, or one
	// that this instance does not have.
	gitSources []any
	sqlite     []sqliteLink
	adoptions  []adoption
	icons      []projectIcon
}

type destination struct {
	uuid   string
	record *apiwrite.Record
}

// sqliteLink is a volume that mounts a SQLite database, which the import may create later.
type sqliteLink struct {
	volume   *apiwrite.Record
	database string
}

// adoption is a DNS record that still has the ownership comment of the source instance at the provider.
type adoption struct {
	record  *models.ManagedDnsRecord
	comment string
}

type projectIcon struct {
	project *models.Project
	icon    *apiwrite.Map
}

var createdKinds = []string{"projects", "environments", "applications", "databases", "services", "destinations", "private_keys", "github_apps", "gitlab_apps",
	"gitea_apps", "s3_storages", "cloud_provider_tokens", "integration_tokens", "managed_dns_records", "ssl_certificates", "image_scan_policies",
	"image_scan_ignores", "volume_backups", "previews"}

func (i *importer) count(kind string, n int) {
	i.created.Set(kind, apiwrite.Int(i.created.Get(kind))+int64(n))
}

func (i *importer) warn(format string, args ...any) {
	i.warnings = append(i.warnings, fmt.Sprintf(format, args...))
}

// Import is ServerTransferImporter::import(): it writes the server of the bundle with all its records, and then claims
// the server. Every row before the claim is written in one transaction. A Response is the 429 of too many validations.
func Import(u *apiwrite.Unit, bundle *apiwrite.Map, options Options) (result *apiwrite.Map, reply *apiwrite.Response, err error) {
	defer caught(&err)
	problems, notes := validate(u, options.SafeURL, options.Version, bundle)
	if len(problems) > 0 {
		return nil, nil, invalid("bundle", problems...)
	}
	payload := asMap(bundle.Get("server"))
	if errs := validateServer(payload); errs.Any() {
		return nil, nil, Invalid{errs}
	}
	if options.Adopt && !options.Preserve {
		return nil, nil, invalid("preserve_uuids", "Adopt mode keeps the running containers, so it needs the original UUIDs. Import with preserve_uuids=true.")
	}
	i := &importer{Unit: u, Options: options, made: map[string]map[string]*apiwrite.Record{}, zones: map[string]*models.DnsProviderZone{}, created: apiwrite.M()}
	for _, kind := range createdKinds {
		i.created.Set(kind, int64(0))
	}
	for _, note := range notes {
		i.warnings = append(i.warnings, note)
	}
	if sent := bundle.Get("warnings"); phpvalue.IsArray(sent) {
		i.warnings = distinct(append(i.warnings, phpvalue.ArrayItems(sent)...))
	}

	i.sent = len(i.warnings)
	uuid, ip, port := "", apiwrite.String(payload.Get("ip")), apiwrite.Int(payload.Get("port"))
	if options.Preserve {
		uuid = apiwrite.String(payload.Get("uuid"))
	}
	checks, archive, err := ImportChecks(u, uuid, ip, options.Team, port)
	check1(err)
	if options.DryRun {
		return i.dryRun(bundle, uuid, ip, port, checks), nil, nil
	}
	for _, check := range checks {
		if check.Problem != "" {
			return nil, nil, invalid(check.Field, check.Problem)
		}
	}
	// The import validates the server over SSH, so it has the same limit on Cloud as a new server.
	if reply, err := servers.ThrottleValidation(u, options.Team, ip); reply != nil || err != nil {
		return nil, reply, err
	}
	var key *apiwrite.Record
	if err := u.InTransaction(func() (err error) {
		defer caught(&err)
		key = i.write(bundle, archive)
		return nil
	}); err != nil {
		check1(u.Restart())
		if i.server != nil {
			u.ClearSearchCache(i.Team) // PHP clears it with the first resource, before the rollback.
			check1(u.Commit())
		}
		return nil, nil, err
	}
	result = i.result(bundle, i.server.UUID, key.UUID())
	check1(u.Commit())

	// The provider and the storage get their requests after the commit, so they cannot undo the import.
	i.warnings = nil
	i.adoptRecords()
	i.storeIcons()
	result.Set("warnings", distinct(append(phpvalue.ArrayItems(result.Get("warnings")), i.warnings...)))
	i.claim(result)
	return result, nil, nil
}

func distinct(values []any) []any {
	out := []any{}
	for _, value := range values {
		if !slices.ContainsFunc(out, func(v any) bool { return apiwrite.String(v) == apiwrite.String(value) }) {
			out = append(out, value)
		}
	}
	return out
}

func (i *importer) result(bundle *apiwrite.Map, server, key any) *apiwrite.Map {
	steps := []any{}
	for _, step := range phpvalue.ArrayItems(bundle.Get("post_transfer_checklist")) {
		if text, ok := step.(string); ok {
			steps = append(steps, strings.ReplaceAll(text, "{target_url}", instanceURL(i.Unit)))
		}
	}
	return apiwrite.M("dry_run", i.DryRun, "warnings", distinct(i.warnings), "server_uuid", server, "private_key_uuid", key, "created", i.created,
		"preserved_uuids", i.Preserve, "export_id", bundle.Get("export_id"), "claimed", false, "claim", nil, "checklist", distinct(steps))
}

func (i *importer) dryRun(bundle *apiwrite.Map, uuid, ip string, port int64, checks []ImportCheck) *apiwrite.Map {
	for _, check := range checks {
		switch {
		case check.Problem == "":
		case check.Field == "server.uuid":
			i.warn("A server with UUID %s already exists on this instance.", uuid)
		case check.Field == "server.ip":
			i.warn("A server with IP/domain %s and SSH port %d already exists on this instance.", ip, port)
		}
	}
	size := func(m *apiwrite.Map, key string) int { return asMap(m.Get(key)).Len() }
	for _, project := range phpvalue.ArrayItems(bundle.Get("projects")) {
		i.count("projects", 1)
		for _, environment := range phpvalue.ArrayItems(asMap(project).Get("environments")) {
			i.count("environments", 1)
			for _, kind := range []string{"applications", "databases", "services"} {
				i.count(kind, size(asMap(environment), kind))
			}
			for _, application := range phpvalue.ArrayItems(asMap(environment).Get("applications")) {
				i.count("previews", size(asMap(application), "previews"))
			}
		}
	}
	for _, kind := range []string{"destinations", "private_keys", "github_apps", "gitlab_apps", "gitea_apps", "s3_storages", "cloud_provider_tokens",
		"integration_tokens", "managed_dns_records", "ssl_certificates", "image_scan_policies", "image_scan_ignores", "volume_backups"} {
		i.count(kind, size(bundle, kind))
	}
	if size(bundle, "private_keys") == 0 {
		i.count("private_keys", 1)
	}
	var server any
	if i.Preserve {
		server = uuid
	}
	return i.result(bundle, server, phpvalue.At(bundle, "private_key", "uuid"))
}

// write creates every record of the bundle and returns the SSH key of the server.
func (i *importer) write(bundle *apiwrite.Map, archive *models.Server) *apiwrite.Record {
	if archive != nil {
		check1(servers.DeleteArchive(i.Unit, archive, i.Principal()))
	}
	must(models.Lock[models.Team](i.Ctx, i.Team))
	if must(i.ServerLimitReached(i.Team)) {
		panic(stop{invalid("server", "Server limit reached for your subscription.")})
	}
	key := i.credentials(bundle)
	i.importServer(asMap(bundle.Get("server")), key)
	i.importDestinations(phpvalue.ArrayItems(bundle.Get("destinations")))
	i.runnerConfig(bundle.Get("github_runner_config"))
	i.sharedVariables(phpvalue.At(bundle, "shared_environment_variables", "server"), "server", "server_id", i.server.ID)
	i.teamVariables(phpvalue.ArrayItems(phpvalue.At(bundle, "shared_environment_variables", "team")))
	// A new project creates its production environment before we map the bundle.
	if len(i.grants) > 0 {
		i.existingEnvironments = map[int64]bool{}
		for _, env := range must(models.ListOwned[models.Environment](i.Ctx, i.Team, "id", "true")) {
			i.existingEnvironments[env.ID] = true
		}
	}
	for _, project := range phpvalue.ArrayItems(bundle.Get("projects")) {
		i.project(asMap(project))
	}
	i.linkSqliteVolumes()
	i.dnsZones(phpvalue.ArrayItems(bundle.Get("dns_zones")))
	i.dnsRecords(phpvalue.ArrayItems(bundle.Get("managed_dns_records")))
	i.certificates(phpvalue.ArrayItems(bundle.Get("ssl_certificates")))
	i.scanPolicies(phpvalue.ArrayItems(bundle.Get("image_scan_policies")))
	i.scanIgnores(phpvalue.ArrayItems(bundle.Get("image_scan_ignores")))
	i.volumeBackups(phpvalue.ArrayItems(bundle.Get("volume_backups")))

	// An archive until the claim, so a stop before it leaves no second manager of the server. Without transferred_at, the
	// source waits for the claim.
	metadata := Metadata(i.server)
	metadata.Set("transfer", apiwrite.M("status", "transferred", "export_id", bundle.Get("export_id"), "source_instance_url", phpvalue.At(bundle, "source_instance", "url"),
		"imported_at", i.Now().Format(isoTime), "adopt_mode", i.Adopt, "git_source_applications", distinct(i.gitSources)))
	check1(saveMetadata(i.Unit, i.server, metadata))
	return key
}

// adoptRecords takes the ownership of the DNS records at the provider. This instance never changes or deletes a record
// that it could not adopt.
func (i *importer) adoptRecords() {
	for _, pending := range i.adoptions {
		adopted, err := dns.New(i.Unit).Adopt(pending.record, pending.comment)
		check1(i.Ctx.Err())
		if err == nil && adopted {
			continue
		}
		check1(models.Update(i.Ctx, pending.record, apiwrite.M("owned", false)))
		i.warn("DNS record %s: this instance could not take ownership; it will not change or delete it.", pending.record.Name)
	}
}

// storeIcons saves the icons of the projects. Coolify stores and serves every icon as JPEG.
func (i *importer) storeIcons() {
	for _, pending := range i.icons {
		contents, valid := decodeBase64(apiwrite.String(pending.icon.Get("content_base64")))
		problem := ""
		switch {
		case !valid || len(contents) == 0:
			problem = "its content is not valid"
		case len(contents) > maxIconBytes:
			problem = "it is larger than 2 MB"
		case !strings.HasPrefix(string(contents), "\xff\xd8\xff"):
			problem = "it is not a JPEG image"
		default:
			if err := pictures.StoreProjectIcon(i.Unit, pending.project, contents); err == nil {
				continue
			}
			check1(i.Ctx.Err())
			problem = "the icon storage of this instance is not available"
		}
		i.warn("The icon of project %s was not imported, because %s. Upload it again in the project settings.", pending.project.Name, problem)
	}
}

// decodeBase64 is base64_decode() in strict mode, which skips whitespace and accepts missing padding.
func decodeBase64(text string) ([]byte, bool) {
	text = strings.Map(func(r rune) rune {
		if strings.ContainsRune(" \t\r\n", r) {
			return -1
		}
		return r
	}, text)
	encoding := base64.RawStdEncoding
	if strings.HasSuffix(text, "=") {
		encoding = base64.StdEncoding
	}
	contents, err := encoding.DecodeString(text)
	return contents, err == nil
}

// claim takes the management of the imported server. When the claim fails, the source still manages the server, so the
// import stays as an archive: it runs nothing on the host, its deletion keeps the containers and volumes, and the next
// transfer replaces it.
func (i *importer) claim(result *apiwrite.Map) {
	check1(i.Detach()) // The source can lose the connection. It asks for the result then.
	id, name := i.server.ID, i.server.Name
	claim, err := Claim(i.Unit, id)
	if err == nil {
		// The same check as the Validate button. It keeps a running proxy and Docker.
		i.Dispatch(handoff.Job{Class: `App\Jobs\ValidateAndInstallServerJob`, Args: handoff.Args{"server": handoff.Model("Server", id)}})
		err = i.Commit()
	}
	if err != nil {
		check1(i.Ctx.Err())
		check1(i.Restart())
		must(MarkTransferred(i.Unit, i.server, nil, nil, section(Metadata(i.server), "transfer").Get("source_instance_url")))
		result.Set("warnings", append(phpvalue.ArrayItems(result.Get("warnings")), "Server imported, but automatic claim failed: "+claimProblem(err)))
		return
	}
	result.Set("claim", claim)
	result.Set("claimed", true)
	if err := i.startChecklist(id, name); err != nil {
		check1(i.Ctx.Err())
		log.Printf("servertransfer: could not start the transfer finish checklist of server %s: %v", i.server.UUID, err)
		check1(i.Restart())
	}
	result.Set("server_url", instanceURL(i.Unit)+"/server/"+i.server.UUID)
}

// claimProblem also has the text of a failed command, which the user needs to repair the connection.
func claimProblem(err error) string {
	if failed, ok := errors.AsType[*remote.Error](err); ok {
		return failed.Message
	}
	return reasonOf(err)
}

// startChecklist saves the steps that finish the transfer, and tells the team about them.
func (i *importer) startChecklist(id int64, name string) error {
	steps, err := StartChecklist(i.Unit, id)
	if err != nil {
		return err
	}
	i.Dispatch(handoff.Job{Class: `App\Notifications\Internal\GeneralNotification`, Args: handoff.Args{"notifiable": handoff.Model("Team", i.Team),
		"message": fmt.Sprintf("Server '%s' was transferred to this instance. Open the server to finish the transfer: %d steps to check.", name, len(steps))}})
	return i.Commit()
}

// Failure is the reply of a failed import, as in ServerTransferController::import().
func Failure(err error) error {
	var problems Invalid
	if errors.As(err, &problems) {
		return apiwrite.Fail(http.StatusUnprocessableEntity, apiwrite.M("message", problems.Error(), "errors", problems.Errors))
	}
	var field *apiwrite.ValidationError
	if errors.As(err, &field) {
		return apiwrite.Fail(http.StatusUnprocessableEntity, apiwrite.M("message", field.Message, "errors", apiwrite.M(field.Field, []any{field.Message})))
	}
	return apiwrite.FailMessage(http.StatusUnprocessableEntity, reasonOf(err))
}
