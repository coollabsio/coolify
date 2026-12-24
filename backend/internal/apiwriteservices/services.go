// Package apiwriteservices ports the write actions of ServicesController,
// ServiceApplicationsController and ServiceDatabasesController.
package apiwriteservices

import (
	"slices"

	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/handoff"
)

const missingDeploy = "Missing required permissions: deploy"

func canDeploy(c *apiwrite.Call) bool { return c.P.HasAbility("deploy") }

// find is whereUuid($request->uuid): a "uuid" field in the request replaces the
// one in the route.
func find(c *apiwrite.Call, in apiwrite.Input) (*apiwrite.Resource, error) {
	uuid := c.Param("uuid")
	if in.Has("uuid") {
		uuid = in.Text("uuid")
	}
	return c.Find("service", uuid)
}

func findFor(c *apiwrite.Call, ability string) (*apiwrite.Resource, apiwrite.Input, error) {
	in, err := c.All()
	if err != nil {
		return nil, in, err
	}
	service, err := find(c, in)
	if err != nil {
		return nil, in, err
	}
	return service, in, c.Authorize(ability, service)
}

func audit(c *apiwrite.Call, event string, service *apiwrite.Record, more ...any) error {
	return c.Audit("api.service."+event, apiwrite.M(append([]any{
		"team_id", c.P.TeamID, "service_uuid", service.UUID(), "service_name", service.Get("name"),
	}, more...)...))
}

func model(rec *apiwrite.Record) handoff.ModelRef {
	names := map[string]string{"service": "Service", "service_application": "ServiceApplication", "service_database": "ServiceDatabase"}
	return handoff.Model(names[rec.Model.Type], rec.ID())
}

func start(c *apiwrite.Call, service *apiwrite.Record) {
	c.Dispatch(handoff.Job{Class: `App\Actions\Service\StartService`, Args: handoff.Args{"service": model(service)}})
}

func dnsOf(c *apiwrite.Call, service *apiwrite.Record) *dns.Resource {
	return dns.New(c.Unit).Resource(service, c.P.TeamID, c.P.Allows("write", "", "", ""))
}

func Delete(c *apiwrite.Call) (*apiwrite.Response, error) {
	service, in, err := findFor(c, "delete")
	if err != nil {
		return nil, err
	}
	if in.Boolean("delete_from_coolify_only", false) {
		return nil, apiwrite.FailMessage(422, "The delete_from_coolify_only parameter is no longer supported. Nothing was deleted. Send the request without it: Coolify removes the service also when the server is not reachable.")
	}
	if err := c.Delete(service.Record); err != nil {
		return nil, err
	}
	c.Dispatch(handoff.Job{Class: `App\Jobs\DeleteResourceJob`, Args: handoff.Args{
		"resource":                model(service.Record),
		"deleteVolumes":           in.Boolean("delete_volumes", true),
		"deleteConnectedNetworks": in.Boolean("delete_connected_networks", true),
		"deleteConfigurations":    in.Boolean("delete_configurations", true),
		"dockerCleanup":           in.Boolean("docker_cleanup", true),
		"deleteBackups":           in.Boolean("delete_backups", false),
	}})
	if err := audit(c, "deleted", service.Record); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Service deletion request queued.")
}

// reply is the body of a created or changed service.
func reply(c *apiwrite.Call, status int, service *apiwrite.Record) (*apiwrite.Response, error) {
	parts, err := c.List("service_application", "id", "service_id=$1", service.ID())
	if err != nil {
		return nil, err
	}
	domains := []string{}
	for _, part := range parts {
		if fqdn := part.Text("fqdn"); fqdn != "" && fqdn != "0" {
			domains = append(domains, fqdn)
		}
	}
	slices.Sort(domains)
	return apiwrite.JSON(status, apiwrite.M("uuid", service.UUID(), "domains", domains))
}
