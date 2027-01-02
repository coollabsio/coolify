// Package tunnel shares Cloudflare Tunnel operations between the API and web handlers.
package tunnel

import (
	"net/http"
	"net/url"
	"time"

	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
)

const (
	cloudflareAPI = "https://api.cloudflare.com/client/v4"
	Permission    = "The Cloudflare token needs the Account → Cloudflare Tunnel → Edit permission."
	// Cloudflare does not delete a tunnel while its connector is connected.
	tunnelDeleteAttempts = 5
)

// Name is CloudflareTunnelService::tunnelName().
func Name(uuid string) string { return "coolify-" + uuid }

func Send(u *apiwrite.Unit, token *models.IntegrationToken, method, path string, query url.Values, body any) (*outbound.Response, error) {
	return u.HTTP.Do(u.Ctx, outbound.Request{Method: method, URL: cloudflareAPI + path, Query: query, JSON: body, Token: token.Token.Text(u.Crypt),
		Header: map[string]string{"Accept": "application/json"}})
}

// The outer sh lets sudo run this fixed command on a server without Bash.
func DetachedCommand(command string) string {
	return `sh -c 'nohup setsid sh -c "sleep 2; ` + command + `" > /dev/null 2>&1 < /dev/null &'`
}

// Disable stops cloudflared before changing the SSH address. Only an enabled tunnel replaced the address.
func Disable(u *apiwrite.Unit, target *remote.Server, server *models.Server, settings *models.ServerSetting, event string) (warnings []string, err error) {
	if err := target.AssertNotTransferredAway(); err != nil {
		return nil, err
	}
	wasEnabled := settings.IsCloudflareTunnel
	previous := phpvalue.OrEmpty(server.IPPrevious)
	if err := u.Detach(); err != nil {
		return nil, err
	}
	warnings = []string{}
	if warning := removeConnector(u, target, previous); warning != "" {
		warnings = append(warnings, warning)
	}
	if !apiwrite.Blank(phpvalue.OrEmpty(settings.CloudflareTunnelID)) {
		warnings, err = tearDown(u, server, settings, warnings)
		if err != nil {
			return nil, err
		}
	}
	// SSH may have saved a host key while removing the connector.
	if err := models.Refresh(u.Ctx, settings); err != nil {
		return nil, err
	}
	if err := models.Update(u.Ctx, settings, apiwrite.M("is_cloudflare_tunnel", false)); err != nil {
		return nil, err
	}
	if err := u.Audit(event, apiwrite.M("team_id", server.TeamID, "server_uuid", server.UUID, "server_name", server.Name)); err != nil {
		return nil, err
	}
	if wasEnabled {
		if apiwrite.Bool(previous) {
			return warnings, models.Update(u.Ctx, server, apiwrite.M("ip", previous))
		}
		warnings = append(warnings, "Cloudflare Tunnel disabled. Action required: Update the server IP address to its real IP address in the Advanced settings.")
	}
	return warnings, nil
}

func removeConnector(u *apiwrite.Unit, server *remote.Server, previous string) string {
	out, err := u.Remote.Run(u.Ctx, server, []string{DetachedCommand("docker rm -f coolify-cloudflared")}, remote.Opts{IgnoreErrors: true})
	if err != nil || out.Null {
		return "The server " + server.Name + " did not respond. The cloudflared container (coolify-cloudflared) may still run there. Remove it with: docker rm -f coolify-cloudflared"
	}
	direct := *server
	if direct.Settings.CloudflareTunnel {
		direct.IP = remote.NormalizeIP(previous)
		direct.Settings.CloudflareTunnel = false
	}
	if !apiwrite.Blank(direct.IP) {
		time.Sleep(3 * time.Second)
		result, err := u.Remote.Run(u.Ctx, &direct, []string{`sh -c 'docker ps -aq --filter "name=^/coolify-cloudflared$" && echo checked'`}, remote.Opts{IgnoreErrors: true, Timeout: 5 * time.Second, DisableMultiplexing: true, MaxAttempts: 1})
		if err == nil && result.Text == "checked" {
			return ""
		}
	}
	return "Coolify could not confirm removal of coolify-cloudflared on " + server.Name + ". Check the server and run docker rm -f coolify-cloudflared if needed."
}

func tearDown(u *apiwrite.Unit, server *models.Server, settings *models.ServerSetting, warnings []string) ([]string, error) {
	user, err := models.Record(u.Ctx, server)
	if err != nil {
		return nil, err
	}
	released, err := dns.New(u).ReleaseOf(user, server.TeamID, "")
	if err != nil {
		return nil, err
	}

	for _, record := range released {
		switch record.Result {
		case dns.ChangedExternally:
			warnings = append(warnings, "The DNS record "+record.Hostname+" changed outside Coolify and was left untouched.")
		case dns.Failed, dns.Busy:
			warnings = append(warnings, "The DNS record "+record.Hostname+" could not be deleted. Delete it in Cloudflare.")
		}
	}
	name := Name(server.UUID)
	token, err := models.LoadOwned[models.IntegrationToken](u.Ctx, server.TeamID, "id=$2", settings.CloudflareTunnelIntegrationTokenID)
	if err != nil {
		return nil, err
	}
	if err := u.Commit(); err != nil {
		return nil, err
	}
	if token == nil {
		warnings = append(warnings, "The Cloudflare token of the tunnel no longer exists. Delete the tunnel "+name+" in Cloudflare.")
	} else if warning := deleteStopped(u, token, phpvalue.OrEmpty(settings.CloudflareTunnelAccountID), phpvalue.OrEmpty(settings.CloudflareTunnelID), name); warning != "" {
		warnings = append(warnings, warning)
	}
	return warnings, models.Update(u.Ctx, settings, apiwrite.M("cloudflare_tunnel_id", nil, "cloudflare_tunnel_account_id", nil, "cloudflare_tunnel_integration_token_id", nil))
}

func deleteStopped(u *apiwrite.Unit, token *models.IntegrationToken, account, id, name string) string {
	path := "/accounts/" + account + "/cfd_tunnel/" + id
	for attempt := 1; ; attempt++ {
		_, err := Send(u, token, http.MethodDelete, path+"/connections", nil, nil)
		var response *outbound.Response
		if err == nil {
			response, err = Send(u, token, http.MethodDelete, path, nil, nil)
		}
		switch {
		case err != nil:
			return "Cloudflare did not respond. Delete the tunnel " + name + " in Cloudflare."
		case response.Successful() || response.Status == http.StatusNotFound:
			return ""
		case response.Status == http.StatusForbidden:
			return Permission + " Delete the tunnel " + name + " in Cloudflare."
		case attempt == tunnelDeleteAttempts:
			return "Cloudflare could not delete the tunnel " + name + ". Delete it in Cloudflare."
		}
		time.Sleep(2 * time.Second)
	}
}
