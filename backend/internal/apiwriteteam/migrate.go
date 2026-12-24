package apiwriteteam

import (
	"errors"
	"time"

	"app/internal/apiwrite"
	"app/internal/cloneresource"
	"app/internal/dockerconf"
)

// Migrate is migrateResourceToDestination(). Only a development instance has it.
func Migrate(kind string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		res, in, err := routed(c, kind)
		if err != nil {
			return nil, err
		}
		if !dockerconf.Dev() {
			return nil, apiwrite.FailMessage(404, "")
		}
		if err := strictFields(in, apiwrite.F("destination_uuid", "required|string"), apiwrite.F("migrate_volumes", "boolean")); err != nil {
			return nil, err
		}
		to, err := cloneresource.FindDestination(c, in.Text("destination_uuid"))
		if err != nil {
			return nil, err
		}
		if to == nil {
			return nil, apiwrite.NotFound("Destination")
		}
		if err := c.Authorize("placeResource", &apiwrite.Resource{Record: to.Server}); err != nil {
			return nil, err
		}
		from, err := cloneresource.DestinationOf(c.Unit, res.Record)
		if err != nil {
			return nil, err
		}
		// The stop waits for the containers.
		c.SlowReply(10 * time.Minute)
		copyData := in.Boolean("migrate_volumes", true)
		result, err := cloneresource.Migrate(c.Unit, res.Record, from, to, copyData)
		var refused *apiwrite.ValidationError
		if errors.As(err, &refused) {
			return apiwrite.JSON(422, apiwrite.M("message", refused.Message, "errors", apiwrite.M(refused.Field, []string{refused.Message})))
		}
		if err != nil {
			return nil, err
		}
		if err := c.Audit("api."+kind+".migrated", apiwrite.M(
			"team_id", c.P.TeamID, "resource_uuid", res.UUID(), "resource_type", kind, "from_destination_uuid", from.UUID(), "to_destination_uuid", to.UUID(),
			"from_server_id", from.Raw("server_id"), "to_server_id", to.Raw("server_id"), "migrate_volumes", copyData, "async", result.Async, "volume_jobs", result.VolumeJobs,
		)); err != nil {
			return nil, err
		}
		return apiwrite.JSON(200, apiwrite.M("message", result.Message, "uuid", res.UUID(), "destination_uuid", to.UUID(), "async", result.Async, "volume_jobs", result.VolumeJobs))
	}
}
