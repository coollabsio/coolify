package servers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/gitsource"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/notify"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/serverstate"
	"app/internal/sqltext"
	"app/internal/storageprobe"
	"app/models"
)

func init() {
	live.Register("CheckTransferFinishStepsJob", checkFinishSteps, live.Options{Timeout: 2 * time.Minute, Unique: &live.Unique{
		For: 2 * time.Minute, ID: func(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
			id, err := serverID(raw)
			return fmt.Sprint(id), err
		},
	}})
}

// step is the result of the check of one step: ok, action (the user must do something) or unchecked.
type step struct{ status, message, reason string }

func todo(message, reason string) step { return step{"action", message, reason} }
func okay(message string) step         { return step{"ok", message, ""} }

// checklist is TransferFinishChecklist: the steps that finish a transfer on the instance that has the server now.
type checklist struct {
	*live.Deps
	env     *serverstate.Env
	server  *serverstate.Server
	started time.Time
	git     *gitsource.Client
}

func checkFinishSteps(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	env, server, err := load(ctx, d, raw)
	if err != nil {
		return err
	}
	finish := finishOf(server.Metadata)
	c := checklist{Deps: d, env: env, server: server, started: d.Now(), git: gitsource.ForJob(d.Write, d.HTTP, d.Remote.Cache)}
	if text, ok := finish.Get("started_at").(string); ok {
		if c.started, err = time.Parse(isoTime, text); err != nil {
			return err
		}
	}
	items, _ := finish.Get("items").([]any)
	for _, value := range items {
		item, ok := value.(*apiwrite.Map)
		if !ok || !slices.Contains([]any{"pending", "action", "unchecked"}, item.Get("status")) || slices.Contains([]any{"github_app_urls", "previous_ssh_key"}, item.Get("type")) {
			continue
		}
		result, err := c.check(ctx, apiwrite.String(item.Get("type")), apiwrite.String(item.Get("subject")))
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			result = todo("Coolify could not do this step.", err.Error())
		}
		if err := c.save(ctx, func(finish *apiwrite.Map) { c.record(finish, item.Get("key"), result) }); err != nil {
			return err
		}
	}
	return c.save(ctx, func(finish *apiwrite.Map) { finish.Set("last_checked_at", d.Now().Format(isoTime)) })
}

func finishOf(metadata *apiwrite.Map) *apiwrite.Map {
	if metadata != nil {
		if transfer, ok := metadata.Get("transfer").(*apiwrite.Map); ok {
			if finish, ok := transfer.Get("finish").(*apiwrite.Map); ok {
				return finish
			}
		}
	}
	return apiwrite.M()
}

// save changes only transfer.finish in the current row, because a user can mark a step or finish the transfer meanwhile.
func (c *checklist) save(ctx context.Context, change func(finish *apiwrite.Map)) error {
	err := c.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		server, err := models.Load[models.Server](u.Ctx, "id=$1", c.server.ID)
		if err != nil {
			return err
		}
		if server == nil {
			return sql.ErrNoRows
		}
		metadata, _ := server.ServerMetadata.Decode().(*apiwrite.Map)
		if metadata == nil {
			metadata = apiwrite.M()
		}
		finish := finishOf(metadata)
		change(finish)
		metadata.SetPath("transfer.finish", finish)
		c.server.Metadata = metadata
		// In a web request, the audit log gets the change.
		return models.Update(u.Ctx, server, apiwrite.M("server_metadata", metadata))
	})
	if err != nil {
		return err
	}
	return c.env.Push(ctx, `App\Events\TransferFinishChanged`, handoff.Args{"server": handoff.Model("Server", c.server.ID)})
}

func (c *checklist) record(finish *apiwrite.Map, key any, result step) {
	items, _ := finish.Get("items").([]any)
	for _, value := range items {
		if item, ok := value.(*apiwrite.Map); ok && item.Get("key") == key {
			item.Set("status", result.status)
			item.Set("message", result.message)
			item.Set("error", nil)
			if result.reason != "" {
				item.Set("error", result.reason)
			}
			item.Set("checked_at", c.Now().Format(isoTime))
			return
		}
	}
}

func (c *checklist) check(ctx context.Context, kind, subject string) (step, error) {
	switch kind {
	case "server_connection":
		problem, err := c.env.ValidateConnection(ctx, c.server)
		if err != nil || problem != "" {
			return todo("This instance cannot connect to the server over SSH.", problem), err
		}
		return okay("This instance connects to the server over SSH."), nil
	case "sentinel":
		if at := c.server.SentinelUpdated; at.After(c.started) {
			return okay("Sentinel sent data at " + at.UTC().Format("15:04") + "."), nil
		}
		return todo("No data from Sentinel since the transfer.", ""), nil
	case "github_app_webhook":
		return c.githubWebhook(ctx, subject)
	case "gitlab_webhook":
		return c.webhook(ctx, "gitlab_app", subject)
	case "manual_webhook":
		return c.webhook(ctx, "application", subject)
	case "dns_record":
		return c.dnsRecord(ctx, subject)
	case "domain":
		return c.domain(ctx, subject), nil
	case "s3_storage":
		return c.storage(ctx, subject)
	case "git_source":
		return c.gitSource(ctx, subject)
	case "project_config":
		linked, err := c.exists(ctx, `SELECT 1 FROM environment_config_links l JOIN environments e ON e.id = l.environment_id WHERE e.uuid = $1`, subject)
		if linked {
			return okay("The environment is linked to coolify.json."), err
		}
		return todo("The environment is not linked to coolify.json on this instance.", ""), err
	case "github_runners":
		enabled, err := c.exists(ctx, `SELECT 1 FROM (SELECT is_enabled FROM github_runner_configs WHERE server_id = $1 LIMIT 1) r WHERE is_enabled`, c.server.ID)
		if enabled {
			return okay("GitHub runners are enabled."), err
		}
		return todo("Disabled after the transfer. Enable them when the GitHub App sends its webhooks here.", ""), err
	}
	return step{}, errors.New("Coolify cannot check this step. Do it by hand, then mark it as done.")
}

func (c *checklist) exists(ctx context.Context, query sqltext.SQL, args ...any) (found bool, err error) {
	err = c.DB.QueryRowContext(ctx, "SELECT EXISTS("+query+")", args...).Scan(&found)
	return found, err
}

// find returns 0 for a record that this instance does not have.
func (c *checklist) find(ctx context.Context, table sqltext.SQL, uuid string) (id int64, err error) {
	err = c.DB.QueryRowContext(ctx, "SELECT COALESCE((SELECT id FROM "+table+" WHERE uuid = $1 ORDER BY id LIMIT 1), 0)", uuid).Scan(&id)
	return id, err
}

// webhook looks for the time that the webhook controllers store when a verified webhook arrives.
func (c *checklist) webhook(ctx context.Context, kind, uuid string) (step, error) {
	text, found, err := c.env.Cache.Get(ctx, "transfer-finish:webhook:"+kind+":"+uuid)
	if err != nil {
		return step{}, err
	}
	if found {
		at, err := time.Parse(isoTime, text)
		if err != nil {
			return step{}, err
		}
		if at.After(c.started) {
			return okay("A webhook arrived at " + at.Format("15:04") + "."), nil
		}
	}
	return todo("No webhook arrived since the transfer.", ""), nil
}

func (c *checklist) githubWebhook(ctx context.Context, uuid string) (step, error) {
	id, err := c.find(ctx, "github_apps", uuid)
	if err != nil {
		return step{}, err
	}
	if id == 0 {
		return step{"unchecked", "The GitHub App does not exist on this instance anymore.", ""}, nil
	}
	app, err := c.git.Github(ctx, id)
	if err != nil {
		return step{}, err
	}
	current, err := c.webhookURL(ctx, app)
	if err != nil {
		// Without the API, a webhook that arrives here still proves the URL.
		result, failure := c.webhook(ctx, "github_app", uuid)
		if result.status != "ok" {
			result.message = "GitHub cannot be asked with the App key. " + result.message
		}
		result.reason = err.Error()
		return result, failure
	}
	instance, err := c.instance(ctx)
	if err != nil {
		return step{}, err
	}
	if strings.TrimRight(current, "/") == instance+"/webhooks/source/github/events" {
		return okay("GitHub sends webhooks to this instance."), nil
	}
	if current == "" {
		current = "none"
	}
	return todo("GitHub sends webhooks to another URL.", "Current URL: "+current), nil
}

func (c *checklist) webhookURL(ctx context.Context, app *gitsource.Github) (string, error) {
	return c.webhookConfig(ctx, app, outbound.Request{})
}

// webhookConfig sends request to the webhook settings of the GitHub App, and gives the URL of the answer.
func (c *checklist) webhookConfig(ctx context.Context, app *gitsource.Github, request outbound.Request) (string, error) {
	token, err := c.git.GithubJWT(app)
	if err != nil {
		return "", err
	}
	rule := c.HTTP.GitSource()
	request.URL, request.Token, request.Rule, request.Redirects = strings.TrimRight(app.APIURL, "/")+"/app/hook/config", token, &rule, outbound.SameOriginRedirects
	request.Header = map[string]string{"Accept": "application/vnd.github+json"}
	response, err := c.HTTP.Do(ctx, request)
	if err != nil {
		return "", err
	}
	decoded, _ := apiwrite.Decode(response.Body)
	body, _ := decoded.(*apiwrite.Map)
	if body == nil {
		body = apiwrite.M()
	}
	if !response.Successful() {
		if err := gitsource.GithubClockInSync(response, c.Now()); err != nil {
			return "", err
		}
		text := "no details"
		if body.Has("message") {
			text = apiwrite.String(body.Get("message"))
		}
		return "", fmt.Errorf("GitHub answered with HTTP %d: %s", response.Status, text)
	}
	return apiwrite.String(body.Get("url")), nil
}

func (c *checklist) gitSource(ctx context.Context, uuid string) (step, error) {
	var kind string
	var id int64
	err := c.DB.QueryRowContext(ctx, `SELECT COALESCE(max(source_type), ''), COALESCE(max(source_id), 0) FROM applications WHERE uuid = $1 AND deleted_at IS NULL`, uuid).Scan(&kind, &id)
	if err != nil {
		return step{}, err
	}
	name, systemWide := "", false
	switch kind {
	case `App\Models\GithubApp`:
		app, err := c.git.Github(ctx, id)
		if gitsource.ErrNotFound(err) {
			break
		}
		if err != nil {
			return step{}, err
		}
		if !app.Public {
			if _, err := c.git.InstallationToken(ctx, app, 0); err != nil {
				return todo("GitHub App "+app.Name+" cannot read the repository.", err.Error()), nil
			}
		}
		name, systemWide = app.Name, app.SystemWide
	case `App\Models\GitlabApp`:
		if err := c.DB.QueryRowContext(ctx, `SELECT COALESCE(max(name), ''), COALESCE(bool_or(is_system_wide), false) FROM gitlab_apps WHERE id = $1`, id).Scan(&name, &systemWide); err != nil {
			return step{}, err
		}
	}
	if name == "" {
		return todo("No git source on this instance, so deployments from git fail.", ""), nil
	}
	result := okay("Uses " + name + ".")
	if systemWide {
		// Push webhooks of a system-wide App go to the instance where the App is registered.
		result.reason = "For push-to-deploy, use a manual webhook if the system-wide App is registered on another instance."
	}
	return result, nil
}

func (c *checklist) dnsRecord(ctx context.Context, uuid string) (result step, err error) {
	err = c.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		record, err := models.Load[models.ManagedDnsRecord](u.Ctx, "uuid=$1", uuid)
		if err != nil {
			return err
		}
		if record == nil {
			result = step{"unchecked", "This instance does not track this record anymore.", ""}
			return nil
		}
		provider, err := c.dnsProvider(u, record)
		if err != nil {
			return err
		}
		if !record.Owned {
			result = todo("This instance does not own the record yet.", "Until it owns the record, this instance does not change or delete it.")
			return nil
		}
		reclaimed, err := dns.New(u).Reclaim(record)
		if reclaimed {
			result = okay("This instance manages the record at " + provider + ".")
		} else {
			result = todo(phpvalue.UCFirst(provider)+" does not confirm the record.", "The record changed at "+provider+", or "+provider+" cannot be reached with the token.")
		}
		return err
	})
	return result, err
}

// dnsProvider is dnsProviderName().
func (c *checklist) dnsProvider(u *apiwrite.Unit, record *models.ManagedDnsRecord) (provider string, err error) {
	err = u.Tx.QueryRowContext(u.Ctx, `SELECT COALESCE((SELECT provider FROM integration_tokens WHERE id = $1), '')`, record.IntegrationTokenID).Scan(&provider)
	if provider = (dns.Token{Provider: provider}).ProviderName(); provider == "" {
		provider = "the DNS provider"
	}
	return provider, err
}

func (c *checklist) domain(ctx context.Context, host string) step {
	address := apiwrite.NormalizeIPAddress(c.server.IP)
	server := []string{address}
	if _, err := netip.ParseAddr(address); err != nil {
		server = resolve(ctx, address)
	}
	found := resolve(ctx, host)
	if len(found) == 0 {
		return todo("The domain does not resolve.", "")
	}
	if slices.ContainsFunc(found, func(ip string) bool { return slices.Contains(server, ip) }) {
		return okay("The domain points to the server.")
	}
	if len(server) == 0 {
		server = []string{c.server.IP}
	}
	return todo("The domain points to another address.", "Resolves to "+strings.Join(found, ", ")+"; the server is "+strings.Join(server, ", ")+". If a proxy or load balancer is in front, mark it as done.")
}

// resolve gives the IPv4 addresses before the IPv6 addresses. An IP address is no host name, so it does not resolve.
func resolve(ctx context.Context, host string) []string {
	var found []string
	if _, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil || host == "" {
		return found
	}
	for _, family := range []string{"ip4", "ip6"} {
		addresses, _ := net.DefaultResolver.LookupNetIP(ctx, family, host)
		for _, address := range addresses {
			found = append(found, address.String())
		}
	}
	return found
}

func (c *checklist) storage(ctx context.Context, uuid string) (result step, err error) {
	err = c.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		storage, err := models.Load[models.S3Storage](u.Ctx, "uuid=$1", uuid)
		if err != nil {
			return err
		}
		if storage == nil {
			result = step{"unchecked", "The S3 storage does not exist on this instance anymore.", ""}
			return nil
		}
		for _, secret := range []models.Secret{storage.Key, storage.Secret} {
			if _, err := secret.Open(u.Crypt); err != nil {
				result = todo("This instance cannot use the S3 storage.", "The payload is invalid.")
				return nil
			}
		}
		problem, err := storageprobe.Test(u, c.Deps, notify.AppURL()+"/settings/advanced", storage, false)
		if result = okay("This instance can use the S3 storage."); problem != "" {
			result = todo("This instance cannot use the S3 storage.", problem)
		}
		return err
	})
	return result, err
}
