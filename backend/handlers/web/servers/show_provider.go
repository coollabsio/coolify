package servers

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/cloudprovider"
	"app/internal/cryptreader"
	"app/internal/inertia"
	"app/internal/servertransfer"
	"app/internal/webaction"
	"app/internal/webauth"
)

// providerToken is a token of the team of the server for a provider.
type providerToken struct {
	id    int64
	value string
}

// providerToken gives nil when the team has no such token for the provider.
func (s *Server) providerToken(c *webauth.Context, provider string, id int64) (*providerToken, error) {
	token := &providerToken{id: id}
	var sealed string
	err := c.App.DB.QueryRowContext(c, `SELECT token FROM cloud_provider_tokens WHERE id=$1 AND team_id=$2 AND provider=$3`, id, s.TeamID, provider).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	token.value, err = cryptreader.String(c.App.Crypt, sealed)
	return token, err
}

// machine reads a server at the provider: the one with id, or the one with the IP of s for an empty id.
func (s *Server) machine(c *webauth.Context, provider, token, id string) (*apiwrite.Map, error) {
	http, number := c.App.Write.HTTP, leadingInt(id)
	switch provider {
	case "hetzner":
		if api := cloudprovider.NewHetzner(http, token); id == "" {
			return api.FindServerByIP(c, s.IP)
		} else {
			return api.Server(c, number)
		}
	case "digitalocean":
		if api := cloudprovider.NewDigitalOcean(http, token); id == "" {
			return api.FindDropletByIP(c, s.IP)
		} else {
			return api.Droplet(c, number)
		}
	case "vultr":
		if api := cloudprovider.NewVultr(http, token); id == "" {
			return api.FindInstanceByIP(c, s.IP)
		} else {
			return api.Instance(c, id)
		}
	}
	if api := cloudprovider.NewHostinger(http, token); id == "" {
		return api.FindVirtualMachineByIP(c, s.IP)
	} else {
		return api.VirtualMachine(c, number)
	}
}

// leadingInt is an (int) cast of a text.
func leadingInt(text string) int64 { return apiwrite.Int(text) }

// ShowPowerOn is ServerShowController::powerOn().
var ShowPowerOn = ownAction(func(c *webauth.Context, s *Server) (*webauth.Response, error) {
	if s.IsTransferredAway() {
		return toasts(c, nil, toast{kind: "error", html: managedAway})
	}
	p := s.linkedProvider()
	var token string
	if p != nil {
		var sealed string
		err := c.App.DB.QueryRowContext(c, `SELECT token FROM cloud_provider_tokens WHERE id=$1`, s.Row.Get("cloud_provider_token_id")).Scan(&sealed)
		if err != nil && !webaction.IsMissing(err) {
			return nil, err
		}
		if err != nil {
			p = nil
		} else if token, err = cryptreader.String(c.App.Crypt, sealed); err != nil {
			return nil, err
		}
	}
	if p == nil {
		return toasts(c, nil, toast{kind: "error", html: "This server is not associated with a cloud provider server or token."})
	}
	http, id := c.App.Write.HTTP, apiwrite.String(s.Row.Get(p.column))
	status, name := "starting", p.label+" "+strings.ToLower(p.thing)
	var err error
	switch p.key {
	case "hetzner":
		err = cloudprovider.NewHetzner(http, token).PowerOnServer(c, leadingInt(id))
	case "vultr":
		err = cloudprovider.NewVultr(http, token).StartInstance(c, id)
	case "digitalocean":
		status = "new"
		err = cloudprovider.NewDigitalOcean(http, token).PowerOnDroplet(c, leadingInt(id))
	case "hostinger":
		name = "Hostinger VPS"
		err = cloudprovider.NewHostinger(http, token).StartVirtualMachine(c, leadingInt(id))
	}
	if err == nil {
		err = s.setColumns(c, apiwrite.M(p.statusColumn, status))
	}
	if err != nil {
		return toastFailure(c, err, nil)
	}
	return toasts(c, nil, toast{kind: "success", html: name + " is starting..."})
})

// setColumns is $server->update().
func (s *Server) setColumns(c *webauth.Context, columns *apiwrite.Map) error {
	return s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
		if err := server.Fill(columns); err != nil {
			return err
		}
		return u.Save(server)
	})
}

func providerKeys() string {
	keys := []string{}
	for _, p := range cloudProviders {
		keys = append(keys, p.key)
	}
	return strings.Join(keys, ",")
}

func searchAnswer(c *webauth.Context, problem string) (*webauth.Response, error) {
	return c.JSON(http.StatusOK, inertia.P("error", problem, "noMatch", false, "match", nil))
}

// searchFailure answers with the message of an exception, after before.
func searchFailure(c *webauth.Context, before string, err error) (*webauth.Response, error) {
	text, ok := webaction.Message(err)
	if !ok {
		return nil, err
	}
	return searchAnswer(c, before+text)
}

// ShowProviderSearch is ServerShowController::providerSearch().
func ShowProviderSearch(c *webauth.Context) (*webauth.Response, error) {
	s, err := FindOwn(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("provider", "required", "in:"+providerKeys()), apiwrite.F("token", "nullable", "integer"),
		apiwrite.F("id", "nullable", "string", "max:255"), apiwrite.F("byId", "boolean")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	p, byID, id := providerByKey(in.Text("provider")), apiwrite.Bool(in.Get("byId")), strings.Trim(in.Text("id"), " \t\n\r\x00\v")
	if !apiwrite.Bool(in.Get("token")) {
		text := "Please select a " + p.label + " token"
		if byID {
			text += " first"
		}
		return searchAnswer(c, text+".")
	}
	if byID && id == "" {
		return searchAnswer(c, "Please enter a "+p.idLabel+".")
	}
	if err := s.Authorize(c); err != nil {
		return searchFailure(c, "", err)
	}
	if s.IsTransferredAway() {
		return searchAnswer(c, managedAway)
	}
	token, err := s.providerToken(c, p.key, apiwrite.Int(in.Get("token")))
	if err != nil {
		return nil, err
	}
	if token == nil {
		return searchAnswer(c, "Invalid token selected.")
	}
	before := "Failed to fetch " + p.resource + ": "
	if !byID {
		id, before = "", "Failed to search "+p.resource+"s: "
	}
	found, err := s.machine(c, p.key, token.value, id)
	if err != nil {
		return searchFailure(c, before, err)
	}
	if found.Len() == 0 {
		return c.JSON(http.StatusOK, inertia.P("error", nil, "noMatch", true, "match", nil))
	}
	return c.JSON(http.StatusOK, inertia.P("error", nil, "noMatch", false, "match", providerMatch(p.key, found)))
}

// providerMatch is LinkServerCloudProvider::match().
func providerMatch(provider string, found *apiwrite.Map) inertia.Props {
	names, fallback, status := []string{"name"}, "Hetzner server", "status"
	switch provider {
	case "digitalocean":
		fallback = "DigitalOcean Droplet"
	case "vultr":
		names, fallback = []string{"label", "hostname"}, "Vultr instance"
	case "hostinger":
		names, fallback, status = []string{"hostname"}, "Hostinger VPS", "state"
	}
	var name any = fallback
	for _, key := range names {
		if value := found.Get(key); value != nil {
			name = value
			break
		}
	}
	return inertia.P("name", name, "id", found.Get("id"), "status", found.Get(status))
}

// ShowProviderLink is ServerShowController::providerLink().
func ShowProviderLink(c *webauth.Context) (*webauth.Response, error) {
	s, err := FindOwn(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("provider", "required", "in:"+providerKeys()), apiwrite.F("token", "nullable", "integer"),
		apiwrite.F("id", "nullable", "string", "max:255")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	p, id := providerByKey(in.Text("provider")), in.Text("id")
	not := func(html string) (*webauth.Response, error) {
		return toasts(c, inertia.P("linked", false), toast{kind: "error", html: html})
	}
	if apiwrite.Blank(in.Get("id")) {
		return not("No " + p.resource + " selected.")
	}
	if err := s.Authorize(c); err != nil {
		return toastFailure(c, err, inertia.P("linked", false))
	}
	if s.IsTransferredAway() {
		return not(managedAway)
	}
	token, err := s.providerToken(c, p.key, apiwrite.Int(in.Get("token")))
	if err != nil {
		return nil, err
	}
	if token == nil {
		return not("Invalid token selected.")
	}
	found, err := s.machine(c, p.key, token.value, id)
	if err == nil && found.Len() == 0 {
		err = webaction.Refusal("Could not find " + p.resource + " with ID: " + id)
	}
	if err == nil {
		err = s.link(c, p, token.id, id, found)
	}
	if err != nil {
		return toastFailure(c, err, inertia.P("linked", false))
	}
	return toasts(c, inertia.P("linked", true), toast{kind: "success", html: p.linked})
}

func (s *Server) link(c *webauth.Context, p *cloudProvider, token int64, id string, found *apiwrite.Map) error {
	columns, ip := apiwrite.M("cloud_provider_token_id", token, p.column, id, p.statusColumn, found.Get("status")), ""
	switch p.key {
	case "hetzner", "digitalocean":
		if number, err := strconv.ParseInt(id, 10, 64); err == nil {
			columns.Set(p.column, number)
		}
		if p.key == "digitalocean" {
			ip = cloudprovider.DropletIP(found, true, true)
		}
	case "hostinger":
		columns.Set(p.column, found.Get("id"))
		columns.Set(p.statusColumn, found.Get("state"))
		ip = cloudprovider.HostingerIP(found)
	}
	if ip != "" {
		columns.Set("ip", ip)
	}
	return s.setColumns(c, columns)
}

// ShowEnableManagement is ServerShowController::enableManagement(): this instance takes a transferred server back.
var ShowEnableManagement = ownAction(func(c *webauth.Context, s *Server) (*webauth.Response, error) {
	if s.IsLocalhost() || !s.IsTransferredAway() {
		return toasts(c, nil)
	}
	limited := false
	err := c.Write(func(u *apiwrite.Unit) (err error) {
		// The archive does not use a server slot, so taking it back needs a free slot.
		limited, err = u.ServerLimitReached(s.TeamID)
		return err
	})
	if err != nil {
		return nil, err
	}
	if limited {
		return toasts(c, nil, toast{kind: "error", html: "Your team is over its server limit. Upgrade your subscription or remove a server first."})
	}
	// The claim connects to the host over SSH, so it uses the same Cloud limit as a validation.
	if err = s.throttleValidation(c); err == nil {
		err = c.Write(func(u *apiwrite.Unit) error {
			_, err := servertransfer.Claim(u, s.ID)
			return err
		})
	}
	if err != nil {
		return toastFailure(c, err, nil)
	}
	if err := c.Write(func(u *apiwrite.Unit) error { return servertransfer.RestoreAfterTakeBack(u, s.ID) }); err != nil {
		return nil, err
	}
	err = s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
		// Sentinel must report here. While it reports to the other instance, that instance does not read the owner marker.
		u.RestartSentinel(s.ID)
		return u.Audit("ui.server.management_enabled", AuditContext(server))
	})
	if err != nil {
		return nil, err
	}
	return toasts(c, nil, toast{kind: "success", html: "This Coolify instance now manages the server."})
})
