package clusterapps

import (
	"errors"
	"strings"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodepreview"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
	"github.com/coollabsio/sentinel/protocol"
)

const maintenanceMaxKb = 256

// maintenance is ClusterMaintenanceSection::props().
func (p *page) maintenance() (inertia.Props, error) {
	unsupported, err := clusternode.WithoutCapability(p.unit.Ctx, p.workload.ID, protocol.CapabilityIngressMaintenance)
	if err != nil {
		return nil, err
	}
	var blocked any
	if !p.workload.IsMaintenanceEnabled {
		switch {
		case len(unsupported) > 0:
			blocked = "Upgrade Sentinel on " + strings.Join(unsupported, ", ") + " first."
		case !nodepreview.HasIngressRoutes(p.workload):
			blocked = "Add a domain first."
		}
	}
	return inertia.P(
		"isMaintenanceEnabled", p.workload.IsMaintenanceEnabled,
		"blockedReason", blocked,
		"unsupportedServers", unsupported,
		"hasDomain", nodepreview.HasIngressRoutes(p.workload),
		"form", inertia.P("maintenancePage", phpvalue.OrEmpty(p.workload.MaintenancePage)),
		"maxKb", maintenanceMaxKb,
		"urls", inertia.P(
			"toggle", p.link(maintenanceRoute+".toggle"),
			"save", p.link(maintenanceRoute+".save"),
			"reset", p.link(maintenanceRoute+".reset")),
	), nil
}

// maintenanceUpdate runs a change of the maintenance mode of the application.
func maintenanceUpdate(fn func(p *page) (apiwrite.Input, string)) webauth.Handler {
	return opened(func(p *page) (*webauth.Response, error) {
		if err := p.need(clusternode.Write); err != nil {
			return nil, err
		}
		if !workload.SupportsMaintenanceMode(p.workload) {
			return nil, webauth.NotFound
		}
		options, text := fn(p)
		err := workload.SaveIngress(p.unit, p.workload.ID, workload.SettingsChange{Options: &options})
		if err != nil {
			if _, invalid := errors.AsType[*workload.Invalid](err); invalid {
				return nil, mappedErrors(err, map[string]string{"maintenance_page": "maintenancePage"}, "isMaintenanceEnabled")
			}
			return nil, err
		}
		return resources.Success(p.Context, text)
	})
}

// ToggleMaintenance is ClusterMaintenanceSection::toggle().
var ToggleMaintenance = maintenanceUpdate(func(p *page) (apiwrite.Input, string) {
	enabled := !p.workload.IsMaintenanceEnabled
	text := "Maintenance mode disabled."
	if enabled {
		text = "Maintenance mode enabled."
	}
	return apiwrite.Input{Map: apiwrite.M("is_maintenance_enabled", enabled)}, text
})

// SaveMaintenancePage is ClusterMaintenanceSection::savePage().
var SaveMaintenancePage = maintenanceUpdate(func(p *page) (apiwrite.Input, string) {
	return apiwrite.Input{Map: apiwrite.M("maintenance_page", p.Form().Get("maintenancePage"))}, "Maintenance page saved."
})

// ResetMaintenancePage is ClusterMaintenanceSection::reset().
var ResetMaintenancePage = maintenanceUpdate(func(p *page) (apiwrite.Input, string) {
	return apiwrite.Input{Map: apiwrite.M("maintenance_page", nil)}, "Default maintenance page restored."
})
