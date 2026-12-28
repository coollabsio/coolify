package cloudservers

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/cloudprovider"
	"app/internal/handoff"
	"app/models"
)

// Page is an order of the "New server" page: Provision<provider>Server::handle(). The caller validated the input and
// authorized the user.
type Page struct {
	Provider string // hetzner, digitalocean, vultr or hostinger
	Name     string
	Token    *models.CloudProviderToken
	Key      *models.PrivateKey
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
func LimitReached(err error) bool { return errors.Is(err, ErrServerLimit) }

// Order buys the server and adds it to Coolify.
func (p *Page) Order(c *apiwrite.Call) (*apiwrite.Record, error) {
	if script := p.Input.Get("cloud_init_script"); p.SaveScript != "" && apiwrite.Bool(script) {
		saved, err := models.Create[models.CloudInitScript](c.Ctx, apiwrite.M("team_id", c.P.TeamID, "name", p.SaveScript, "script", script))
		if err != nil {
			return nil, err
		}
		if err := c.Audit("ui.cloud_init_script.created", apiwrite.M("team_id", c.P.TeamID, "cloud_init_script_id", saved.ID, "cloud_init_script_name", saved.Name)); err != nil {
			return nil, err
		}
	}
	// From here the request must finish: the provider bills the new server.
	if err := c.Detach(); err != nil {
		return nil, err
	}
	o := &Order{Call: c, In: p.Input, Provider: p.Provider, Name: apiwrite.Lower(strings.Trim(p.Name, " \t\n\r\x00\v")), Token: p.Token, Key: p.Key, page: p}
	if _, err := Kinds[p.Provider].Create(o); err != nil {
		return nil, err
	}
	return p.server, nil
}

func (p *Page) finish(o *Order, server *apiwrite.Record) error {
	p.server = server
	o.Dispatch(handoff.Job{Class: `App\Jobs\ValidateNewCloudServerJob`, Args: handoff.Args{"server": handoff.Model("Server", server.ID())}})
	// The first server of a team ends its onboarding.
	team, err := models.Lock[models.Team](o.Ctx, o.P.TeamID)
	if err != nil || team == nil || !team.ShowBoarding {
		return err
	}
	return models.Update(o.Ctx, team, apiwrite.M("show_boarding", false))
}

func scanImages(u *apiwrite.Unit, server *apiwrite.Record) error {
	settings, err := models.Load[models.ServerSetting](u.Ctx, "server_id=$1", server.ID())
	if err != nil {
		return err
	}
	return models.UpdateQuietly(u.Ctx, settings, apiwrite.M("is_image_scan_enabled", true))
}

// offered is ProvisionHostingerServer::selectionErrors(). Hostinger charges for a VPS before its setup fails, so the
// selection is checked first.
func (o *Order) offered(service *cloudprovider.Hostinger) error {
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
	chosen, script := cloudprovider.Items(o.In.Get("public_key_ids")), o.In.Get("post_install_script_id")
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
	sold := slices.ContainsFunc(cloudprovider.Items(catalog), func(item any) bool {
		return slices.ContainsFunc(cloudprovider.Items(cloudprovider.Get(item, "prices")), func(price any) bool {
			return apiwrite.String(cloudprovider.Get(price, "id")) == o.In.Text("item_id")
		})
	})
	if !sold {
		errs.Add("item_id", "The selected Hostinger plan or billing period is no longer available.")
	}
	if !hasID(centers, o.In.Get("data_center_id")) {
		errs.Add("data_center_id", "The selected Hostinger data center is no longer available.")
	}
	if !hasID(templates, o.In.Get("template_id")) {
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
	return slices.ContainsFunc(cloudprovider.Items(list), func(item any) bool {
		return apiwrite.Int(cloudprovider.Get(item, "id")) == apiwrite.Int(id)
	})
}
