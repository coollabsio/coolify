package apiwriteteam

import (
	"errors"

	"app/internal/apiwrite"
	"app/internal/cloneresource"
)

const cloneNeedsDeploy = "Missing required permissions: deploy. Cloning volume data stops and starts the source resource, so it needs a token with the deploy permission."

var cloneFunctions = map[string]func(*apiwrite.Unit, cloneresource.Request) (*apiwrite.Record, error){
	"application": cloneresource.Application, "database": cloneresource.Database, "service": cloneresource.Service,
}

// Clone is clone_by_uuid() of the three controllers.
func Clone(kind string) apiwrite.Handler {
	label := resourceLabels[kind]
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		in, err := c.Body()
		if err != nil {
			return nil, err
		}
		if errs := in.Validate(apiwrite.APIMessages(apiwrite.MessagesOf("combinedMessages()")),
			apiwrite.F("destination_uuid", "required|string"),
			apiwrite.F("name", apiwrite.RulesOf("nameRules(required: false)")...),
			apiwrite.F("clone_volumes", "boolean"),
		).Extra(in, "destination_uuid", "name", "clone_volumes"); errs.Any() {
			return nil, apiwrite.Invalid(errs)
		}
		source, err := c.Find(kind, c.Param("uuid"))
		if err != nil {
			return nil, err
		}
		if err := c.Authorize("update", source); err != nil {
			return nil, err
		}
		if !c.P.Allows("write", source.Project, source.Environment, "") {
			return nil, apiwrite.Denied("")
		}
		copyData := in.Boolean("clone_volumes", false)
		if copyData && !c.P.HasAbility("deploy") {
			return nil, apiwrite.FailMessage(403, cloneNeedsDeploy)
		}
		destination, err := cloneresource.FindDestination(c, in.Text("destination_uuid"))
		if err != nil {
			return nil, err
		}
		if destination == nil {
			return nil, apiwrite.NotFound("Destination")
		}
		if err := c.Authorize("placeResource", &apiwrite.Resource{Record: destination.Server}); err != nil {
			return nil, err
		}
		own, err := cloneresource.DestinationOf(c.Unit, source.Record)
		if err != nil {
			return nil, err
		}
		var from *apiwrite.Record
		if own != nil {
			from = own.Server
		}
		if kind != "service" {
			volumes, err := cloneresource.Volumes(c.Unit, source.Record)
			if err != nil {
				return nil, err
			}
			if err := cloneresource.EnsureVolumes(c.Unit, volumes, from, destination.Server); err != nil {
				var reason *cloneresource.VolumeError
				if errors.As(err, &reason) {
					return apiwrite.Message(422, reason.Message)
				}
				return nil, err
			}
		}
		r := cloneresource.Request{Team: c.P.TeamID, TeamWide: c.P.Allows("write", "", "", ""), Source: source.Record, From: from, CopyData: copyData, Destination: destination}
		if in.Filled("name") {
			r.Name = in.Text("name")
		}
		clone, err := cloneFunctions[kind](c.Unit, r)
		if err != nil {
			var refused *apiwrite.ValidationError
			if errors.As(err, &refused) {
				// PHP keeps the rows that it wrote before the refused one.
				return apiwrite.JSON(422, apiwrite.M("message", refused.Message, "errors", apiwrite.M(refused.Field, []string{refused.Message})))
			}
			return nil, err
		}
		if err := c.Audit("api."+kind+".cloned", apiwrite.M(
			"team_id", apiwrite.String(c.P.TeamID), "source_uuid", source.UUID(), kind+"_uuid", clone.UUID(), kind+"_name", clone.Get("name"),
			"destination_uuid", destination.UUID(), "clone_volumes", copyData,
		)); err != nil {
			return nil, err
		}
		return apiwrite.JSON(201, apiwrite.M("uuid", clone.UUID(), "message", label+" cloned."))
	}
}
