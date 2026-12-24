// Package apiwriteconf ports the write actions of DnsController,
// SecretManagerController and ProjectConfigController.
package apiwriteconf

import (
	"errors"

	"app/internal/apiwrite"
	"app/internal/dns"
)

func dnsResource(c *apiwrite.Call, kind string) (*dns.Resource, error) {
	resource, err := c.Find(kind, c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if err := c.Authorize("update", resource); err != nil {
		return nil, err
	}
	return dns.New(c.Unit).Resource(resource.Record, c.P.TeamID, c.P.Allows("write", "", "", "")), nil
}

// CreateDNS and ReplaceDNS change a record at the provider of the team.
func CreateDNS(kind string) apiwrite.Handler  { return changeDNS(kind, false) }
func ReplaceDNS(kind string) apiwrite.Handler { return changeDNS(kind, true) }

func changeDNS(kind string, replace bool) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		resource, err := dnsResource(c, kind)
		if err != nil {
			return nil, err
		}
		in, err := c.JSONBody()
		if err != nil {
			return nil, err
		}
		fields := []apiwrite.FieldRules{apiwrite.F("hostname", "required|string|max:255"), apiwrite.F("integration_token_uuid", "nullable|string")}
		if replace {
			fields = append(fields, apiwrite.F("record_id", "required|string"), apiwrite.F("current", "required|string"))
		}
		fields = append(fields, apiwrite.F("address", "nullable|string"))
		allowed := []string{"hostname", "integration_token_uuid", "address"}
		if replace {
			allowed = append(allowed, "record_id", "current")
		}
		if errs := in.Validate(apiwrite.APIMessages(nil), fields...).Extra(in, allowed...); errs.Any() {
			return nil, apiwrite.Invalid(errs)
		}
		// The provider can be changed already when the client disconnects.
		if err := c.Detach(); err != nil {
			return nil, err
		}
		hostname, status := in.Text("hostname"), 201
		var record *apiwrite.Record
		if replace {
			status = 200
			record, err = resource.Replace(hostname, optional(in, "integration_token_uuid"), in.Text("record_id"), in.Text("current"), optional(in, "address"))
		} else {
			record, err = resource.Create(hostname, optional(in, "integration_token_uuid"), optional(in, "address"))
		}
		var conflict *dns.Conflict
		var failed *dns.Error
		switch {
		case errors.As(err, &conflict):
			return nil, apiwrite.Fail(409, apiwrite.M("message", conflict.Error(), "conflict",
				apiwrite.M("record_id", conflict.RecordID, "current", conflict.Current, "proposed", conflict.Proposed)))
		case errors.Is(err, dns.ErrBusy):
			return nil, apiwrite.FailMessage(423, busyMessage(hostname))
		case errors.Is(err, dns.ErrTeamWideAccess):
			return nil, apiwrite.Denied(err.Error())
		case errors.As(err, &failed):
			return nil, apiwrite.FailMessage(400, failed.Message)
		case err != nil:
			return nil, err
		}
		data, err := resource.RecordData(record)
		if err != nil {
			return nil, err
		}
		return apiwrite.JSON(status, apiwrite.M("record", data))
	}
}

func optional(in apiwrite.Input, key string) *string {
	if in.Get(key) == nil {
		return nil
	}
	text := in.Text(key)
	return &text
}

func busyMessage(hostname string) string {
	return "Another DNS change for " + hostname + " is in progress. Try again in a few seconds."
}

var releaseMessages = map[dns.Result]string{
	dns.Deleted:           "The DNS record was deleted.",
	dns.AlreadyGone:       "The DNS record no longer existed.",
	dns.NotOwned:          "Coolify did not create the DNS record, so it was kept.",
	dns.ChangedExternally: "The DNS record changed outside Coolify, so it was kept.",
	"":                    "The DNS record was kept: another resource uses the hostname, or delete_record was false.",
}

// ReleaseDNS releases the record of a hostname that the resource no longer uses.
func ReleaseDNS(kind string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		resource, err := dnsResource(c, kind)
		if err != nil {
			return nil, err
		}
		in, err := c.All()
		if err != nil {
			return nil, err
		}
		if err := c.Detach(); err != nil {
			return nil, err
		}
		hostname := c.Param("hostname")
		result, err := resource.Release(hostname, in.Boolean("delete_record", true))
		if errors.Is(err, dns.ErrNoRecord) {
			return nil, apiwrite.FailMessage(404, "No managed DNS record of this resource for "+hostname+".")
		}
		if err != nil {
			return nil, err
		}
		switch result {
		case dns.Busy:
			return apiwrite.Message(423, busyMessage(hostname))
		case dns.Failed:
			return apiwrite.Message(502, "The DNS provider did not respond, so the DNS change could not be confirmed. Try again to reconcile the record.")
		}
		name := string(result)
		if result == "" {
			name = "kept"
		}
		return apiwrite.JSON(200, apiwrite.M("result", name, "message", releaseMessages[result]))
	}
}
