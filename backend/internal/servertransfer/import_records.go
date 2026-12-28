package servertransfer

import (
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/models"
)

// dnsZones reuses a zone that the team already has for the same token.
func (i *importer) dnsZones(list []any) {
	for _, value := range list {
		payload := asMap(value)
		token := i.made["integration_token"][apiwrite.String(payload.Get("integration_token_uuid"))]
		if token == nil {
			continue
		}
		provider := apiwrite.String(payload.Get("provider_zone_id"))
		zone := must(models.First[models.DnsProviderZone](i.Ctx, "id", "integration_token_id=$1 AND provider_zone_id=$2", token.ID(), provider))
		if zone == nil {
			values := fields(payload, "account_id", "account_name")
			values.Set("integration_token_id", token.ID())
			values.Set("provider_zone_id", provider)
			values.Set("name", strings.ToLower(apiwrite.String(payload.Get("name"))))
			values.Set("uuid", i.freeUUID("dns_provider_zone", i.wanted(payload), 0))
			zone = must(models.Create[models.DnsProviderZone](i.Ctx, values))
		}
		i.zones[apiwrite.String(get(payload, "uuid", zone.UUID))] = zone
	}
}

// users are the imported resources that need a DNS record.
func (i *importer) users(references any) []*apiwrite.Record {
	list := []*apiwrite.Record{}
	for _, reference := range phpvalue.ArrayItems(references) {
		kind, _ := phpvalue.At(reference, "kind").(string)
		var record *apiwrite.Record
		switch kind {
		case "application", "preview", "service_application":
			record = i.made[kind][apiwrite.String(phpvalue.At(reference, "uuid"))]
		case "server":
			record = must(models.Record(i.Ctx, i.server))
		}
		if record != nil {
			list = append(list, record)
		}
	}
	return list
}

// dnsRecords imports the managed DNS records. An owned record has the comment of the source at the provider until
// adoptRecords replaces it.
func (i *importer) dnsRecords(list []any) {
	manager := dns.New(i.Unit)
	for _, value := range list {
		payload := asMap(value)
		name := apiwrite.String(payload.Get("name"))
		zone, users := i.zones[apiwrite.String(payload.Get("dns_provider_zone_uuid"))], i.users(payload.Get("references"))
		if zone == nil || len(users) == 0 {
			i.warn("DNS record %s: its DNS zone or resources were not imported, so this instance does not manage it.", name)
			continue
		}
		provider := apiwrite.String(payload.Get("provider_record_id"))
		record := must(models.First[models.ManagedDnsRecord](i.Ctx, "id", "dns_provider_zone_id=$1 AND provider_record_id=$2", zone.ID, provider))
		if record == nil {
			// Without the comment of the source there is no proof of ownership at the provider.
			comment, _ := payload.Get("ownership_comment").(string)
			owned := flag(payload, "owned", false) && comment != ""
			record = must(models.Create[models.ManagedDnsRecord](i.Ctx, apiwrite.M("team_id", i.Team,
				"integration_token_id", zone.IntegrationTokenID, "dns_provider_zone_id", zone.ID, "provider_record_id", provider,
				"type", apiwrite.String(payload.Get("type")), "name", name, "content", apiwrite.String(payload.Get("content")), "owned", owned,
				"uuid", i.freeUUID("managed_dns_record", i.wanted(payload), 0))))
			if owned && comment != dns.OwnershipComment(record.UUID) {
				i.adoptions = append(i.adoptions, adoption{record, comment})
			}
			i.count("managed_dns_records", 1)
		}
		for _, user := range users {
			check1(manager.AddReference(record.ID, user))
		}
	}
}

func (i *importer) certificates(list []any) {
	for _, value := range list {
		payload := asMap(value)
		group, _ := payload.Get("resource_kind").(string)
		uuid := apiwrite.String(payload.Get("resource_uuid"))
		var owner *apiwrite.Record
		if group == "application" || group == "service" {
			owner = i.made[group][uuid]
		}
		if owner == nil {
			owner = i.made["database"][uuid]
		}
		values := fields(payload, "ssl_certificate", "ssl_private_key", "configuration_dir", "mount_path", "subject_alternative_names")
		values.Set("common_name", or(payload.Get("common_name"), "imported"))
		values.Set("valid_until", payload.Get("valid_until"))
		if !apiwrite.Bool(payload.Get("valid_until")) {
			values.Set("valid_until", i.Now().AddDate(1, 0, 0))
		}
		values.Set("is_ca_certificate", flag(payload, "is_ca_certificate", false))
		values.Set("server_id", i.server.ID)
		values.Set("resource_type", nil)
		values.Set("resource_id", nil)
		if owner != nil {
			values.Set("resource_type", owner.Model.Class)
			values.Set("resource_id", owner.ID())
		}
		must(models.Create[models.SslCertificate](i.Ctx, values))
		i.count("ssl_certificates", 1)
	}
}

// scanPolicies imports the scan rules of the server and of its applications. Older bundles have gate_enabled.
func (i *importer) scanPolicies(list []any) {
	for _, value := range list {
		payload := asMap(value)
		var scope *apiwrite.Record
		label := "the server"
		switch payload.Get("scope_kind") {
		case "server":
			scope = must(models.Record(i.Ctx, i.server))
		case "application":
			if scope = i.made["application"][apiwrite.String(payload.Get("scope_uuid"))]; scope != nil {
				label = "application " + scope.Text("name")
			}
		}
		if scope == nil {
			i.warn("Vulnerability scan rules were not imported, because their server or application is not in the bundle. Set the scan rules again.")
			continue
		}
		mode := payload.Get("gate_mode")
		if !payload.Has("gate_mode") {
			switch mode = payload.Get("gate_enabled"); mode {
			case true:
				mode = "strict"
			case false:
				mode = "off"
			}
		}
		rules := apiwrite.M("gate_mode", mode, "on_scan_error", payload.Get("on_scan_error"), "count_medium", payload.Get("count_medium"))
		if errs := (apiwrite.Input{Map: rules}).Validate(nil, apiwrite.F("gate_mode", "nullable|in:off,on,strict"),
			apiwrite.F("on_scan_error", "nullable|in:deploy,block"), apiwrite.F("count_medium", "nullable|boolean")); errs.Any() {
			i.warn("The vulnerability scan rules of %s were not imported, because they are not valid: %s Set the scan rules again.", label, errs.First())
			continue
		}
		policy := must(models.First[models.ImageScanPolicy](i.Ctx, "id", "scope_type=$1 AND scope_id=$2", scope.Model.Class, scope.ID()))
		if policy == nil {
			policy = must(models.Create[models.ImageScanPolicy](i.Ctx, apiwrite.M("scope_type", scope.Model.Class, "scope_id", scope.ID(),
				"gate_mode", mode, "on_scan_error", payload.Get("on_scan_error"), "count_medium", payload.Get("count_medium"))))
		} else {
			check1(models.Update(i.Ctx, policy, rules))
		}
		i.count("image_scan_policies", 1)
	}
}

func validDate(_ *apiwrite.Validation, _ string, value any) []string {
	if text, ok := value.(string); ok {
		if _, valid := phptime.Parse(text); valid {
			return nil
		}
	}
	return []string{"The expires at field must be a valid date."}
}

// scanIgnores imports the ignored vulnerabilities of the resources for the team.
func (i *importer) scanIgnores(list []any) {
	for _, value := range list {
		payload := asMap(value)
		var resource *apiwrite.Record
		switch kind, _ := payload.Get("resource_kind").(string); kind {
		case "application", "database", "service_application", "service_database":
			resource = i.made[kind][apiwrite.String(payload.Get("resource_uuid"))]
		}
		ignore := fields(payload, "vulnerability_id", "package", "reason", "expires_at")
		vulnerability, pack := ignore.Get("vulnerability_id"), ignore.Get("package")
		errs := (apiwrite.Input{Map: ignore}).Validate(nil,
			apiwrite.F("vulnerability_id", "nullable", "regex:/^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$/", "required_without:package"),
			apiwrite.F("package", "nullable|string|max:214|required_without:vulnerability_id"),
			apiwrite.F("reason", "required|string|max:500"),
			apiwrite.F("expires_at", "nullable", apiwrite.RuleFunc(validDate)))
		if resource == nil || errs.Any() {
			label, reason := "an unknown entry", "its resource is not in the bundle"
			if apiwrite.Filled(vulnerability) {
				label = apiwrite.String(vulnerability)
			} else if apiwrite.Filled(pack) {
				label = "package " + apiwrite.String(pack)
			}
			if resource != nil {
				reason = "it is not valid: " + errs.First()
			}
			i.warn("The vulnerability ignore for %s was not imported, because %s.", label, reason)
			continue
		}
		if !apiwrite.Filled(vulnerability) {
			vulnerability = nil
		}
		if !apiwrite.Filled(pack) {
			pack = nil
		}
		// A repeated import finds the ignore that it created before.
		if must(models.ExistsOwned[models.ImageScanIgnore](i.Ctx, i.Team, `resource_type=$2 AND resource_id=$3
 AND vulnerability_id IS NOT DISTINCT FROM $4::text AND package IS NOT DISTINCT FROM $5::text`, resource.Model.Class, resource.ID(), vulnerability, pack)) {
			continue
		}
		var expires any
		if at, ok := phptime.Parse(apiwrite.String(ignore.Get("expires_at"))); ok {
			expires = at.Format(time.DateTime)
		}
		must(models.Create[models.ImageScanIgnore](i.Ctx, apiwrite.M("team_id", i.Team, "resource_type", resource.Model.Class, "resource_id", resource.ID(), "vulnerability_id", vulnerability,
			"package", pack, "reason", ignore.Get("reason"), "expires_at", expires, "created_by", nil)))
		i.count("image_scan_ignores", 1)
	}
}
