package serverops

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"app/handlers/web/servers"
	"app/internal/activity"
	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/dns"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/webauth"
	"app/models"
)

const (
	cloudflaredDirectory = "/data/coolify/cloudflared"
	cloudflaredImage     = "peakimages/cloudflared:2026.12.2-v0.2.3" // ConfigureCloudflared::IMAGE
	cloudflareAPI        = "https://api.cloudflare.com/client/v4"
	tunnelPermission     = "The Cloudflare token needs the Account → Cloudflare Tunnel → Edit permission."
	// Cloudflare does not delete a tunnel while its connector is connected.
	tunnelDeleteAttempts = 5
)

// tunnelName is CloudflareTunnelService::tunnelName().
func tunnelName(uuid string) string { return "coolify-" + uuid }

// configureCloudflared is ConfigureCloudflared: it starts cloudflared and returns the activity.
func configureCloudflared(u *apiwrite.Unit, server *remote.Server, token, hostname string) (int64, error) {
	config := yaml.Dump(php.Map("services", php.Map("coolify-cloudflared", php.Map(
		"container_name", "coolify-cloudflared", "image", cloudflaredImage, "restart", "unless-stopped", "network_mode", "host", "command", "tunnel run",
		"environment", php.List("TUNNEL_TOKEN="+token, "TUNNEL_METRICS=127.0.0.1:60123"),
		"healthcheck", php.Map("test", php.List("CMD", "cloudflared", "tunnel", "--metrics", "127.0.0.1:60123", "ready"),
			"interval", "5s", "timeout", "30s", "retries", 5, "start_period", "120s"),
	))), yaml.Options{Inline: 12, Indent: 2})
	return activity.Start(u, server, []string{
		"mkdir -p " + cloudflaredDirectory,
		"cd " + cloudflaredDirectory,
		"echo '" + base64.StdEncoding.EncodeToString([]byte(config)) + "' | base64 -d | tee docker-compose.yml > /dev/null",
		"echo Pulling Cloudflare Tunnel image.",
		"docker compose pull",
		"echo Stopping existing Cloudflare Tunnel container.",
		"docker rm -f coolify-cloudflared || true",
		"echo Starting new Cloudflare Tunnel container.",
		"docker compose up --wait --wait-timeout 180 --remove-orphans || timeout -k 5s 30s docker logs coolify-cloudflared",
	}, activity.Options{Event: "CloudflareTunnelChanged", EventData: apiwrite.M("server_id", server.ID, "team_id", server.TeamID, "ssh_domain", hostname)})
}

// tunnels is CloudflareTunnelService for one token.
type tunnels struct {
	u     *apiwrite.Unit
	token *models.IntegrationToken
}

func (t tunnels) send(method, path string, query url.Values, body any) (*outbound.Response, error) {
	return t.u.HTTP.Do(t.u.Ctx, outbound.Request{Method: method, URL: cloudflareAPI + path, Query: query, JSON: body, Token: t.token.Token.Text(t.u.Crypt),
		Header: map[string]string{"Accept": "application/json"}})
}

// request returns the decoded answer of a successful request.
func (t tunnels) request(method, path string, query url.Values, body any) (*apiwrite.Map, error) {
	response, err := t.send(method, path, query, body)
	if err != nil {
		return nil, err
	}
	if response.Status == http.StatusForbidden {
		return nil, webauth.Refusal(tunnelPermission)
	}
	value, _ := apiwrite.Decode(response.Body)
	answer, _ := value.(*apiwrite.Map)
	if !response.Successful() || answer.Get("success") == false {
		text := "."
		if list, ok := answer.Get("errors").([]any); ok && len(list) > 0 {
			first, _ := list[0].(*apiwrite.Map)
			if message, ok := first.Get("message").(string); ok {
				text = ": " + message
			}
		}
		return nil, webauth.Refusal("Cloudflare Tunnel request failed" + text)
	}
	return answer, nil
}

type confirmedConflict struct{ record, current string }

// setUp creates or reuses the tunnel, sends the hostname to it and starts cloudflared. It returns the activity.
func (t tunnels) setUp(s *servers.Server, server *models.Server, settings *models.ServerSetting, hostname string, confirmed *confirmedConflict) (int64, error) {
	if err := s.Server.AssertNotTransferredAway(); err != nil {
		return 0, err
	}
	user, err := models.Record(t.u.Ctx, server)
	if err != nil {
		return 0, err
	}
	// No transaction stays open during the requests to Cloudflare. A closed browser does not stop the setup.
	if err := t.u.Detach(); err != nil {
		return 0, err
	}
	manager := dns.New(t.u)
	zone, account, err := t.zone(manager, s.TeamID, hostname)
	if err != nil {
		return 0, err
	}
	id, secret, created, err := t.findOrCreate(account, tunnelName(s.UUID))
	if err != nil {
		return 0, err
	}
	path := "/accounts/" + account + "/cfd_tunnel/" + id
	proxied := true
	change := dns.Change{Zone: zone, Hostname: hostname, Content: id + ".cfargotunnel.com", Users: []*apiwrite.Record{user}, Proxied: &proxied}
	_, err = t.request(http.MethodPut, path+"/configurations", nil, apiwrite.M("config", apiwrite.M("ingress", []any{
		apiwrite.M("hostname", hostname, "service", fmt.Sprintf("ssh://localhost:%d", s.Port)), apiwrite.M("service", "http_status:404")})))
	switch {
	case err != nil:
	case confirmed != nil:
		_, err = manager.Replace(change, confirmed.record, confirmed.current)
	default:
		_, err = manager.Create(change)
	}
	if err != nil {
		// Coolify does not know the tunnel yet, so a tunnel of this run would stay at Cloudflare.
		if created {
			_, _ = t.send(http.MethodDelete, path, nil, nil)
		}
		return 0, err
	}
	if _, err := manager.ReleaseOf(user, s.TeamID, hostname); err != nil {
		return 0, err
	}
	// Saved before cloudflared starts, so a later "disable" can clean up.
	if err := models.Update(t.u.Ctx, settings, apiwrite.M("cloudflare_tunnel_id", id, "cloudflare_tunnel_account_id", account,
		"cloudflare_tunnel_integration_token_id", t.token.ID)); err != nil {
		return 0, err
	}
	if err := t.u.Commit(); err != nil {
		return 0, err
	}
	return configureCloudflared(t.u, s.Server.Server, secret, hostname)
}

func (t tunnels) zone(manager *dns.Manager, team int64, hostname string) (*dns.Zone, string, error) {
	find := func(manager *dns.Manager) (*dns.Zone, error) {
		zones, err := manager.FindZones(team, hostname, "")
		if err != nil {
			return nil, err
		}
		for _, zone := range zones {
			if zone.Token.ID == t.token.ID {
				return zone, nil
			}
		}
		return nil, nil
	}
	zone, err := find(manager)
	if err == nil && zone == nil {
		// The zones stay saved when the setup fails.
		if _, err = manager.SyncZones(t.token); err == nil {
			err = t.u.Commit()
		}
		if err == nil {
			zone, err = find(dns.New(t.u))
		}
	}
	if err != nil {
		return nil, "", err
	}
	if zone == nil {
		return nil, "", webauth.Refusal("No Cloudflare zone of the token " + t.token.Name + " manages " + hostname + ".")
	}
	var account *string
	if err := t.u.Tx.QueryRowContext(t.u.Ctx, "SELECT account_id FROM dns_provider_zones WHERE id=$1", zone.ID).Scan(&account); err != nil {
		return nil, "", err
	}
	if account == nil || apiwrite.Blank(*account) {
		return nil, "", webauth.Refusal("Cloudflare returned no account for the zone " + zone.Name + ".")
	}
	return zone, *account, t.u.Commit()
}

func (t tunnels) findOrCreate(account, name string) (id, secret string, created bool, err error) {
	path := "/accounts/" + account + "/cfd_tunnel"
	answer, err := t.request(http.MethodGet, path, url.Values{"name": {name}, "is_deleted": {"false"}}, nil)
	if err != nil {
		return "", "", false, err
	}
	list, _ := answer.Get("result").([]any)
	found := false
	for _, item := range list {
		if tunnel, ok := item.(*apiwrite.Map); ok && tunnel.Get("name") == name {
			id, found = tunnel.Get("id").(string)
			break
		}
	}
	var token any
	if found {
		if answer, err = t.request(http.MethodGet, path+"/"+id+"/token", nil, nil); err != nil {
			return "", "", false, err
		}
		token = answer.Get("result")
	} else {
		if answer, err = t.request(http.MethodPost, path, nil, apiwrite.M("name", name, "config_src", "cloudflare")); err != nil {
			return "", "", false, err
		}
		result, _ := answer.Get("result").(*apiwrite.Map)
		id, found = result.Get("id").(string)
		token, created = result.Get("token"), true
	}
	secret, _ = token.(string)
	if !found || secret == "" {
		return "", "", false, webauth.Refusal("Cloudflare returned no tunnel token.")
	}
	return id, secret, created, nil
}

// The outer sh lets sudo run this fixed command on a server without Bash.
func detachedCloudflaredCommand(command string) string {
	return `sh -c 'nohup setsid sh -c "sleep 2; ` + command + `" > /dev/null 2>&1 < /dev/null &'`
}

// removeConnector removes the cloudflared container. Coolify usually reaches the server through this tunnel, so the
// removal runs after the SSH session. It commits the changes of u.
func removeConnector(u *apiwrite.Unit, server *remote.Server) error {
	if err := u.Detach(); err != nil {
		return err
	}
	_, err := u.Remote.Run(u.Ctx, server, []string{detachedCloudflaredCommand("docker rm -f coolify-cloudflared")},
		remote.Opts{IgnoreErrors: true})
	return err
}

// tearDown stops cloudflared and deletes the tunnel and its DNS record. It returns warnings and always forgets the tunnel.
func tearDown(u *apiwrite.Unit, s *servers.Server, server *models.Server, settings *models.ServerSetting) ([]string, error) {
	if err := removeConnector(u, s.Server.Server); err != nil {
		return nil, err
	}
	user, err := models.Record(u.Ctx, server)
	if err != nil {
		return nil, err
	}
	released, err := dns.New(u).ReleaseOf(user, s.TeamID, "")
	if err != nil {
		return nil, err
	}
	warnings := []string{}
	for _, record := range released {
		switch record.Result {
		case dns.ChangedExternally:
			warnings = append(warnings, "The DNS record "+record.Hostname+" changed outside Coolify and was left untouched.")
		case dns.Failed, dns.Busy:
			warnings = append(warnings, "The DNS record "+record.Hostname+" could not be deleted. Delete it in Cloudflare.")
		}
	}
	name := tunnelName(s.UUID)
	token, err := models.LoadOwned[models.IntegrationToken](u.Ctx, s.TeamID, "id=$2", settings.CloudflareTunnelIntegrationTokenID)
	if err != nil {
		return nil, err
	}
	if err := u.Commit(); err != nil {
		return nil, err
	}
	if token == nil {
		warnings = append(warnings, "The Cloudflare token of the tunnel no longer exists. Delete the tunnel "+name+" in Cloudflare.")
	} else if warning := (tunnels{u, token}).deleteStopped(phpvalue.OrEmpty(settings.CloudflareTunnelAccountID), phpvalue.OrEmpty(settings.CloudflareTunnelID), name); warning != "" {
		warnings = append(warnings, warning)
	}
	return warnings, models.Update(u.Ctx, settings, apiwrite.M("cloudflare_tunnel_id", nil, "cloudflare_tunnel_account_id", nil, "cloudflare_tunnel_integration_token_id", nil))
}

func (t tunnels) deleteStopped(account, id, name string) string {
	path := "/accounts/" + account + "/cfd_tunnel/" + id
	for attempt := 1; ; attempt++ {
		_, err := t.send(http.MethodDelete, path+"/connections", nil, nil)
		var response *outbound.Response
		if err == nil {
			response, err = t.send(http.MethodDelete, path, nil, nil)
		}
		switch {
		case err != nil:
			return "Cloudflare did not respond. Delete the tunnel " + name + " in Cloudflare."
		case response.Successful() || response.Status == http.StatusNotFound:
			return ""
		case response.Status == http.StatusForbidden:
			return tunnelPermission + " Delete the tunnel " + name + " in Cloudflare."
		case attempt == tunnelDeleteAttempts:
			return "Cloudflare could not delete the tunnel " + name + ". Delete it in Cloudflare."
		}
		time.Sleep(2 * time.Second)
	}
}

// updateCloudflared is UpdateCloudflared. The new container starts after the SSH session, because Coolify usually reaches
// the server through this tunnel.
func updateCloudflared(u *apiwrite.Unit, server *remote.Server) (int64, error) {
	output, err := u.Remote.Run(u.Ctx, server, []string{"for dir in " + cloudflaredDirectory +
		` /tmp/cloudflared; do if [ -f "$dir/docker-compose.yml" ]; then echo "$dir"; break; fi; done`}, remote.Opts{IgnoreErrors: true})
	if err != nil {
		return 0, err
	}
	if apiwrite.Blank(output.Text) {
		return 0, webauth.Refusal("The cloudflared configuration was not found on the server. Configure the tunnel again with the automated setup.")
	}
	return activity.Start(u, server, []string{
		"cd " + phpvalue.Trim(output.Text),
		`sed -i "s#^    image: .*#    image: '` + cloudflaredImage + `'#" docker-compose.yml`,
		"echo Pulling Cloudflare Tunnel image.",
		"docker compose pull",
		"echo Recreating the Cloudflare Tunnel container in the background. SSH through the tunnel reconnects in a few seconds.",
		detachedCloudflaredCommand("docker compose up -d --force-recreate --remove-orphans"),
	}, activity.Options{})
}

// normalizeDomain is normalizeSshDomain().
func normalizeDomain(domain string) string {
	domain = strings.NewReplacer("https://", "", "http://", "").Replace(domain)
	return strings.ToLower(phpvalue.Trim(strings.ReplaceAll(domain, "/", "")))
}

// asConflict returns the DNS record that blocks a hostname.
func asConflict(err error) *dns.Conflict {
	var conflict *dns.Conflict
	errors.As(err, &conflict)
	return conflict
}
