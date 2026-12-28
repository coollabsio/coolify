package servertransfer

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/internal/sshkeys"
	"app/models"
)

// StartChecklist is TransferFinishChecklist::start(): the steps that finish a transfer on the instance that manages the
// server now. It replaces an earlier list. jobs/servers checks the steps.
func StartChecklist(u *apiwrite.Unit, id int64) (steps []any, err error) {
	defer caught(&err)
	server := must(lock(u, id))
	steps = (&checklist{exporter: &exporter{Unit: u, server: server, team: server.TeamID, destinations: map[string]string{}}, instance: instanceURL(u)}).build()
	atomic(u, func() {
		metadata := Metadata(server)
		transfer := section(metadata, "transfer")
		transfer.Set("finish", apiwrite.M("started_at", u.Now().Format(isoTime), "finished_at", nil, "finished_by", nil, "skipped", []any{}, "items", steps))
		metadata.Set("transfer", transfer)
		check1(saveMetadata(u, server, metadata))
	})
	u.Dispatch(handoff.Job{Class: `App\Events\TransferFinishChanged`, Args: handoff.Args{"server": handoff.Model("Server", id)}})
	return steps, nil
}

type checklist struct {
	*exporter
	instance string
	steps    []any
}

// step is one entry. The hint says what to do, and the details are values to copy.
type step struct {
	hint, link, linkLabel string
	details               []any
}

func (c *checklist) add(kind, subject, label string, s step) {
	text := func(value string) any {
		if value == "" {
			return nil
		}
		return value
	}
	if s.details == nil {
		s.details = []any{}
	}
	c.steps = append(c.steps, apiwrite.M("key", kind+":"+subject, "type", kind, "subject", subject, "label", label, "status", "pending", "hint", text(s.hint),
		"message", nil, "details", s.details, "error", nil, "link", text(s.link), "link_label", text(s.linkLabel), "checked_at", nil))
}

func detail(label, value string) any { return apiwrite.M("label", label, "value", value) }

func (c *checklist) build() []any {
	c.loadResources()
	additional := c.list("application", "id", "id IN (SELECT application_id FROM additional_destinations WHERE server_id=$1)", c.server.ID)
	c.applications = unique(append(c.applications, additional...), (*apiwrite.Record).ID)
	parts := []*apiwrite.Record{}
	for _, service := range c.services {
		parts = append(parts, c.parts("service_application", service)...)
	}
	c.add("server_connection", "server", "Connection to the server", step{})
	c.add("sentinel", "server", "Sentinel sends its data to this instance", step{})
	c.previousKey()
	c.gitApps()
	moved := c.withoutSource()
	c.webhooks(moved)
	c.projectConfigs()
	for _, record := range c.records(parts) {
		c.add("dns_record", record.UUID, "DNS record "+record.Name, step{})
	}
	for _, host := range c.hosts(parts) {
		c.add("domain", host, "Domain "+host+" points to the server", step{})
	}
	for _, storage := range c.backupStorages() {
		c.add("s3_storage", storage.UUID, "S3 storage "+storage.Name+" works from this instance", step{})
	}
	if c.runner != nil {
		c.add("github_runners", c.runner.UUID, "GitHub runners on this server", step{
			hint: "Disabled after the transfer. Enable them when the GitHub App sends its webhooks here.",
			link: "/server/" + c.server.UUID + "/github-runners", linkLabel: "Open runners"})
	}
	for _, application := range c.applications {
		if slices.Contains(moved, any(application.UUID())) {
			c.add("git_source", application.UUID(), "Git source of "+application.Text("name"), step{
				hint: "System-wide git sources are not transferred. Select a source of this instance.",
				link: c.environmentPath(application.Raw("environment_id"), "/application/"+application.UUID()+"/source"), linkLabel: "Open source"})
		}
	}
	return c.steps
}

// The SSH key moved with the server, so the previous instance still has a copy of it.
func (c *checklist) previousKey() {
	hint := "The previous instance keeps a copy of the SSH key. Open the SSH key of this server in Security > Private Keys and use Rotate key. It moves the server to a new key and removes the old public key from ~/.ssh/authorized_keys on the server."
	if key := must(models.Find[models.PrivateKey](c.Ctx, c.server.PrivateKeyID)); key != nil {
		if weak := sshkeys.ValidationError(key.PrivateKey.Text(c.Crypt)); weak != "" {
			hint += " The key is also weak: " + weak + " Rotate key replaces it with an Ed25519 key."
		}
	}
	c.add("previous_ssh_key", "server", "Remove the SSH key of the previous instance from the server",
		step{hint: hint, link: "/server/" + c.server.UUID + "/private-key", linkLabel: "Open private key"})
}

func (c *checklist) gitApps() {
	github, gitlab := []*models.GitSourceColumns{}, []*models.GitSourceColumns{}
	for _, application := range c.applications {
		source := c.source(application)
		if source == nil || source.IsSystemWide {
			continue
		}
		switch source.kind {
		case "github_app":
			github = append(github, source.GitSourceColumns)
		case "gitlab_app":
			gitlab = append(gitlab, source.GitSourceColumns)
		}
	}
	if c.runner != nil {
		if app := find[models.GithubApp](c.exporter, c.runner.GitHubAppID); app != nil && !app.IsSystemWide {
			github = append(github, &app.GitSourceColumns)
		}
	}
	id := func(source *models.GitSourceColumns) int64 { return source.ID }
	for _, app := range unique(github, id) {
		if app.IsPublic {
			continue
		}
		c.add("github_app_webhook", app.UUID, "Webhook URL of GitHub App "+app.Name, step{
			hint: "GitHub must send webhooks to this instance.", details: []any{detail("Webhook URL", c.instance+"/webhooks/source/github/events")}})
		c.add("github_app_urls", app.UUID, "Setup and Callback URL of GitHub App "+app.Name, step{
			hint:    "Set both in the GitHub App settings. GitHub has no API for them.",
			details: []any{detail("Setup URL", c.instance+"/webhooks/source/github/install"), detail("Callback URL", c.instance+"/login/github/app")}})
	}
	for _, app := range unique(gitlab, id) {
		c.add("gitlab_webhook", app.UUID, "GitLab webhooks of GitLab App "+app.Name, step{
			hint: "Set the webhook URL in each GitLab project that uses it, then push once.", details: []any{detail("Webhook URL", c.instance+"/webhooks/source/gitlab/events")}})
	}
}

// withoutSource are the applications that used a system-wide Git source, or one that this instance does not have.
func (c *checklist) withoutSource() []any {
	return phpvalue.ArrayItems(phpvalue.At(c.server.ServerMetadata.Decode(), "transfer", "git_source_applications"))
}

func (c *checklist) webhooks(moved []any) {
	for _, application := range c.applications {
		// An application from a Docker image keeps a default repository, but it never deploys from Git.
		if slices.Contains(moved, any(application.UUID())) || application.Text("build_pack") == "dockerimage" || !apiwrite.Filled(application.Get("git_repository")) {
			continue
		}
		if source := c.source(application); source != nil && !source.IsPublic {
			continue
		}
		details := []any{}
		for _, provider := range []string{"GitHub", "GitLab", "Bitbucket", "Gitea"} {
			details = append(details, detail(provider, c.instance+"/webhooks/source/"+strings.ToLower(provider)+"/events/manual"))
		}
		c.add("manual_webhook", application.UUID(), "Manual webhook of "+application.Text("name"), step{hint: "If the repository has a webhook to Coolify, change its URL, then push once.", details: details})
	}
}

// projectConfigs are the environments that a coolify.json managed. Its link stays on the previous instance.
func (c *checklist) projectConfigs() {
	environments := []*models.Environment{}
	for _, resource := range slices.Concat(c.applications, c.services, c.databases) {
		if apiwrite.Filled(resource.Get("config_key")) {
			environment := c.environment(resource.Raw("environment_id"))
			if environment != nil && !slices.ContainsFunc(environments, func(e *models.Environment) bool { return e.ID == environment.ID }) {
				environments = append(environments, environment)
			}
		}
	}
	for _, environment := range environments {
		c.add("project_config", environment.UUID, "coolify.json of environment "+environment.Name, step{
			hint: "Resources of this environment were managed by coolify.json. Link the environment again on this instance.",
			link: c.environmentPath(environment.ID, "/configuration"), linkLabel: "Open coolify.json"})
	}
}

func (c *checklist) environment(id any) *models.Environment {
	return must(models.First[models.Environment](c.Ctx, "", "id=$1", id))
}

// environmentPath is a page of an environment. It is relative, because the host of the import request can be an internal one.
func (c *checklist) environmentPath(id any, page string) string {
	environment := c.environment(id)
	if environment == nil {
		return ""
	}
	project := must(models.Find[models.Project](c.Ctx, environment.ProjectID))
	if project == nil {
		return ""
	}
	return "/project/" + project.UUID + "/environment/" + environment.UUID + page
}

func (c *checklist) records(parts []*apiwrite.Record) []*models.ManagedDnsRecord {
	return must(models.List[models.ManagedDnsRecord](c.Ctx, "name", `id IN (SELECT managed_dns_record_id FROM managed_dns_record_references
 WHERE resource_type='App\Models\Application' AND resource_id=ANY($1) OR resource_type='App\Models\ServiceApplication' AND resource_id=ANY($2))`, ids(c.applications), ids(parts)))
}

func (c *checklist) hosts(parts []*apiwrite.Record) []string {
	hosts := []string{}
	for _, resource := range slices.Concat(c.applications, parts) {
		for address := range strings.SplitSeq(resource.Text("fqdn"), ",") {
			parsed, _ := phpvalue.ParseURL(phpvalue.Trim(address))
			if host := phpvalue.ASCIILower(parsed.Host); apiwrite.Bool(host) && !slices.Contains(hosts, host) {
				hosts = append(hosts, host)
			}
		}
	}
	return hosts
}

func (c *checklist) backupStorages() []*models.S3Storage {
	used := []int64{}
	for _, database := range c.databases {
		for _, backup := range c.databaseBackups(database) {
			if backup.S3StorageID != nil {
				used = append(used, *backup.S3StorageID)
			}
			used = append(used, c.selectedIDs("database", backup.ID)...)
		}
	}
	return must(models.ListOwned[models.S3Storage](c.Ctx, c.team, "id", "id=ANY($2)", used))
}
