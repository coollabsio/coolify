package webresource

import (
	"errors"
	"slices"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/proxy"
	"app/internal/remote"
	"app/internal/servers"
	"app/internal/serverstate"
	"app/internal/webauth"
)

func init() {
	AddSection(Section{Routes: []string{"project.application.maintenance", "project.service.maintenance"}, Component: "Maintenance", Props: maintenanceProps})
	kinds := []string{"application", "service"}
	AddAction(kinds, "maintenance.toggle", Action("update", toggleMaintenance))
	AddAction(kinds, "maintenance.save", Action("update", saveMaintenancePage))
	AddAction(kinds, "maintenance.reset", Action("update", func(p *Page) (*webauth.Response, error) {
		return p.maintenancePage(nil, "Default maintenance page restored.")
	}))
}

const maxPageBytes = 1 << 20

func maintenanceProps(p *Page) (inertia.Props, error) {
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	hosts, err := p.maintenanceHosts()
	if err != nil {
		return nil, err
	}
	supported := slices.ContainsFunc(hosts, func(h *Host) bool { return !h.Swarm && (h.Proxy == "TRAEFIK" || h.Proxy == "CADDY") })
	return inertia.P("canUpdate", update, "isSupported", supported, "isMaintenanceEnabled", apiwrite.Bool(p.Record.Raw("is_maintenance_enabled")),
		"maintenancePage", p.Record.Get("maintenance_page"), "maxKb", maxPageBytes/1024,
		"urls", inertia.P("toggle", p.Link("maintenance.toggle"), "save", p.Link("maintenance.save"), "reset", p.Link("maintenance.reset"))), nil
}

func toggleMaintenance(p *Page) (*webauth.Response, error) {
	enabled := !apiwrite.Bool(p.Record.Raw("is_maintenance_enabled"))
	if err := p.set(p.Record, "is_maintenance_enabled", enabled); err != nil {
		return nil, err
	}
	if err := p.save(p.Record); err != nil {
		return nil, err
	}
	text := "Maintenance mode disabled."
	if enabled {
		text = "Maintenance mode enabled."
	}
	return p.syncMaintenance(text)
}

func saveMaintenancePage(p *Page) (*webauth.Response, error) {
	value := p.Form().Get("maintenancePage")
	switch value.(type) {
	case []any, *apiwrite.Map:
		return nil, errors.New("Array to string conversion") // PHP fails too.
	}
	size := apiwrite.RuleFunc(func(_ *apiwrite.Validation, _ string, value any) []string {
		if len(apiwrite.String(value)) > maxPageBytes {
			return []string{"The maintenance page must not be larger than 1024 KB."}
		}
		return nil
	})
	if errs := (apiwrite.Input{Map: apiwrite.M("maintenancePage", value)}).Validate(nil, apiwrite.F("maintenancePage", "nullable|string", size)); errs.Any() {
		return Toasts(p.Context, inertia.P("fieldErrors", inertia.P("maintenancePage", errs.FirstOf("maintenancePage"))), Toast{"error", "Error", E(errs.Summary())})
	}
	if apiwrite.Blank(value) {
		value = nil
	}
	return p.maintenancePage(value, "Maintenance page saved.")
}

func (p *Page) maintenancePage(page any, text string) (*webauth.Response, error) {
	if err := p.set(p.Record, "maintenance_page", page); err != nil {
		return nil, err
	}
	if err := p.save(p.Record); err != nil {
		return nil, err
	}
	if !apiwrite.Bool(p.Record.Raw("is_maintenance_enabled")) {
		return Success(p.Context, text)
	}
	return p.syncMaintenance(text)
}

// syncMaintenance is syncMaintenancePage(). It commits first, because the proxy files show the saved state of all
// resources, and a failed command keeps the change in PHP.
func (p *Page) syncMaintenance(text string) (*webauth.Response, error) {
	hosts, err := p.maintenanceHosts()
	if err != nil {
		return nil, err
	}
	if err := p.Unit.Commit(); err != nil {
		return nil, err
	}
	env, err := servers.Env(p.Unit)
	if err != nil {
		return nil, err
	}
	for _, host := range hosts {
		if !host.Functional {
			continue
		}
		server, err := serverstate.Load(p.Unit.Ctx, env.DB, host.ID)
		if err != nil {
			return nil, err
		}
		err = proxy.Files{Env: env, Server: server}.SetupMaintenancePages(p.Unit.Ctx)
		var failed *remote.Error
		if errors.As(err, &failed) {
			return Error(p.Context, failed.Error())
		}
		if err != nil {
			return nil, err
		}
	}
	return Success(p.Context, text)
}
