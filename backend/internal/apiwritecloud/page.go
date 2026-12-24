package apiwritecloud

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/cloudprovider"
	"app/internal/handoff"
)

// Page is an order of the "New server" page: Provision<provider>Server::handle(). The caller validated the input and
// authorized the user.
type Page struct {
	Provider   string // hetzner, digitalocean, vultr or hostinger
	Name       string
	Token, Key *apiwrite.Record
	// Input has the names of the API fields.
	Input      apiwrite.Input
	ScanImages bool
	// SaveScript is the name under which the team keeps the cloud-init script. Empty saves none.
	SaveScript string

	server *apiwrite.Record
}

// PurchaseNotSaved is HostingerPurchaseNotSaved: the VPS is paid, and Coolify has no server for it.
type PurchaseNotSaved struct {
	ID    int64
	Cause error
}

func (e *PurchaseNotSaved) Error() string {
	return fmt.Sprintf("Hostinger VPS %d was purchased but could not be saved in Coolify. Manage it in hPanel.", e.ID)
}

// NotOffered has the errors of the API fields with a value that Hostinger does not sell now.
type NotOffered struct{ Errors *apiwrite.Errors }

func (e *NotOffered) Error() string { return e.Errors.Summary() }

// LimitReached tells whether another request used the last server slot of the team during the order. The server was
// deleted at the provider again.
func LimitReached(err error) bool { return errors.Is(err, errServerLimit) }

// Order buys the server and adds it to Coolify.
func (p *Page) Order(c *apiwrite.Call) (*apiwrite.Record, error) {
	if script := p.Input.Get("cloud_init_script"); p.SaveScript != "" && apiwrite.Bool(script) {
		saved, err := c.Create("cloud_init_script", apiwrite.M("team_id", c.P.TeamID, "name", p.SaveScript, "script", script))
		if err != nil {
			return nil, err
		}
		if err := c.Audit("ui.cloud_init_script.created", apiwrite.M("team_id", c.P.TeamID, "cloud_init_script_id", saved.ID(), "cloud_init_script_name", saved.Get("name"))); err != nil {
			return nil, err
		}
	}
	// From here the request must finish: the provider bills the new server.
	if err := c.Detach(); err != nil {
		return nil, err
	}
	o := &order{Call: c, in: p.Input, provider: p.Provider, name: apiwrite.Lower(strings.Trim(p.Name, " \t\n\r\x00\v")), token: p.Token, key: p.Key, page: p}
	if _, err := kinds[p.Provider].create(o); err != nil {
		return nil, err
	}
	return p.server, nil
}

func (p *Page) finish(o *order, server *apiwrite.Record) error {
	p.server = server
	o.Dispatch(handoff.Job{Class: `App\Jobs\ValidateNewCloudServerJob`, Args: handoff.Args{"server": handoff.Model("Server", server.ID())}})
	// The first server of a team ends its onboarding.
	team, err := o.Load("team", "id=$1", o.P.TeamID)
	if err != nil || team == nil || !apiwrite.Bool(team.Get("show_boarding")) {
		return err
	}
	if err := team.Set("show_boarding", false); err != nil {
		return err
	}
	return o.Save(team)
}

func scanImages(u *apiwrite.Unit, server *apiwrite.Record) error {
	settings, err := u.ServerSettings(server.ID())
	if err != nil {
		return err
	}
	if err := settings.Set("is_image_scan_enabled", true); err != nil {
		return err
	}
	return u.SaveQuietly(settings)
}

// offered is ProvisionHostingerServer::selectionErrors(). Hostinger charges for a VPS before its setup fails, so the
// selection is checked first.
func (o *order) offered(service *cloudprovider.Hostinger) error {
	errs := apiwrite.NewErrors()
	catalog, err := service.CatalogItems(o.Ctx)
	if err != nil {
		return err
	}
	centers, err := service.DataCenters(o.Ctx)
	if err != nil {
		return err
	}
	templates, err := service.Templates(o.Ctx)
	if err != nil {
		return err
	}
	var keys, scripts any
	chosen, script := items(o.in.Get("public_key_ids")), o.in.Get("post_install_script_id")
	if len(chosen) > 0 {
		if keys, err = service.PublicKeys(o.Ctx); err != nil {
			return err
		}
	}
	if script != nil {
		if scripts, err = service.PostInstallScripts(o.Ctx); err != nil {
			return err
		}
	}
	sold := slices.ContainsFunc(items(catalog), func(item any) bool {
		return slices.ContainsFunc(items(cloudprovider.Get(item, "prices")), func(price any) bool {
			return apiwrite.String(cloudprovider.Get(price, "id")) == o.in.Text("item_id")
		})
	})
	if !sold {
		errs.Add("item_id", "The selected Hostinger plan or billing period is no longer available.")
	}
	if !hasID(centers, o.in.Get("data_center_id")) {
		errs.Add("data_center_id", "The selected Hostinger data center is no longer available.")
	}
	if !hasID(templates, o.in.Get("template_id")) {
		errs.Add("template_id", "The selected Hostinger operating system is no longer available.")
	}
	if slices.ContainsFunc(chosen, func(id any) bool { return !hasID(keys, id) }) {
		errs.Add("public_key_ids", "One or more selected Hostinger SSH keys are no longer available.")
	}
	if script != nil && !hasID(scripts, script) {
		errs.Add("post_install_script_id", "The selected Hostinger post-install script is no longer available.")
	}
	if errs.Any() {
		return &NotOffered{errs}
	}
	return nil
}

func hasID(list, id any) bool {
	return slices.ContainsFunc(items(list), func(item any) bool {
		return apiwrite.Int(cloudprovider.Get(item, "id")) == apiwrite.Int(id)
	})
}

// OutOfStock tells whether Hetzner has the server type at the location, but cannot sell it now.
func OutOfStock(serverTypes []any, name, location string) bool {
	i := slices.IndexFunc(serverTypes, func(kind any) bool { return cloudprovider.Get(kind, "name") == name })
	if i < 0 {
		return false
	}
	places := items(cloudprovider.Get(serverTypes[i], "locations"))
	i = slices.IndexFunc(places, func(place any) bool { return cloudprovider.Get(place, "name") == location })
	return i >= 0 && cloudprovider.Get(places[i], "available") == false
}
