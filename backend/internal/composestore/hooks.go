package composestore

import (
	"errors"
	"slices"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/envvars"
	"app/internal/sqltext"
)

func init() {
	apiwrite.RegisterHook("service", "creating", serviceCreating)
	apiwrite.RegisterHook("service", "saving", serviceSaving)
	apiwrite.RegisterHook("service", "deleting", func(u *apiwrite.Unit, service *apiwrite.Record) error {
		_, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM secret_manager_links WHERE resourceable_type=$1 AND resourceable_id=$2", service.Model.Class, service.ID())
		return err
	})
	apiwrite.RegisterHook("service", "deleted", func(u *apiwrite.Unit, service *apiwrite.Record) error { return u.DeleteStarsAndLinks(service) })
	for _, kind := range []string{"service_application", "service_database"} {
		apiwrite.RegisterAccessor(kind, "image", func(_ *apiwrite.Unit, part *apiwrite.Record, _ any) (any, error) {
			if image := Image(part); image != nil {
				return *image, nil
			}
			return nil, nil
		})
		apiwrite.RegisterHook(kind, "saving", partSaving)
		apiwrite.RegisterHook(kind, "deleting", partDeleting)
	}
	apiwrite.RegisterHook("service_application", "deleted", func(u *apiwrite.Unit, part *apiwrite.Record) error { return u.ReleaseManagedDNS(part) })

	envvars.ApplyServiceEndpoint = func(u *apiwrite.Unit, service *apiwrite.Record, key string, value *string) error {
		s, err := LoadService(u, service)
		if err != nil {
			return err
		}
		if err := compose.ApplyEndpointVariable(s.State, key, value); err != nil {
			return err
		}
		return s.Save()
	}
	envvars.KeepLegacyRoutingPorts = keepLegacyPorts
}

// Image is $part->image: the stored text without HTML.
func Image(part *apiwrite.Record) *string { return compose.Sanitized(rawText(part, "image")) }

func serviceCreating(_ *apiwrite.Unit, service *apiwrite.Record) error {
	if apiwrite.Blank(service.Raw("name")) {
		id, err := apiwrite.NewPublicID()
		if err != nil {
			return err
		}
		if err := service.Set("name", "service-"+id); err != nil {
			return err
		}
	}
	return service.Set("compose_parsing_version", "6")
}

func serviceSaving(u *apiwrite.Unit, service *apiwrite.Record) error {
	dirty := service.Dirty()
	if slices.Contains(dirty, "docker_compose_raw") && u.Principal() != nil {
		owner, err := ownerOf(u, service)
		if err != nil {
			return err
		}
		if err := owner.AuthorizeComposeReferences(apiwrite.String(service.Original("docker_compose_raw")), service.Text("docker_compose_raw"), envvars.AllowWithoutUser); err != nil {
			return err
		}
	}
	if !service.Exists || slices.Contains(dirty, "docker_compose") || !slices.Contains(dirty, "environment_id") && !slices.Contains(dirty, "server_id") {
		return nil
	}
	if err := keepLegacyPorts(u, service); err != nil {
		return err
	}
	return service.Set("docker_compose", nil)
}

// ownerOf also works for a service that has no row yet.
func ownerOf(u *apiwrite.Unit, service *apiwrite.Record) (*envvars.Owner, error) {
	if service.Exists {
		return envvars.OwnerOf(u, service)
	}
	return envvars.OwnerIn(u, service, apiwrite.Int(service.Raw("environment_id")))
}

func keepLegacyPorts(u *apiwrite.Unit, service *apiwrite.Record) error {
	if !apiwrite.Blank(service.Raw("service_type")) || apiwrite.Blank(service.Raw("docker_compose")) {
		return nil
	}
	s, err := LoadService(u, service)
	if err != nil {
		return err
	}
	if err := compose.KeepLegacyPorts(s.State); err != nil {
		return err
	}
	return s.saveParts()
}

// partSaving is the saving event of a service application or database that code
// outside of the parser changes.
func partSaving(u *apiwrite.Unit, part *apiwrite.Record) error {
	dirty := part.Dirty()
	if slices.Contains(dirty, "status") {
		if err := part.Set("last_online_at", u.Now()); err != nil {
			return err
		}
	}
	if part.Model.Type != "service_application" || !slices.Contains(dirty, "fqdn") && part.Raw("domain_endpoints") == nil {
		return nil
	}
	services, err := u.List("service", "id", "id=$1", part.Raw("service_id"))
	if err != nil {
		return err
	}
	if len(services) == 0 {
		return errors.New("the service application has no service")
	}
	s, err := LoadService(u, services[0])
	if err != nil {
		return err
	}
	state, err := s.part(part)
	if err != nil {
		return err
	}
	if stored := s.Part(part); part.Exists && stored != nil {
		s.State.Parts[slices.Index(s.State.Parts, stored)] = state
	} else {
		s.State.Parts = append(s.State.Parts, state)
	}
	if err := compose.SyncDomains(s.State, state, originalText(part, "fqdn")); err != nil {
		return err
	}
	set(part, "fqdn", state.FQDN, "domain_port_overrides", state.DomainPortOverrides, "domain_endpoints", state.DomainEndpoints,
		"noindex_domains", state.NoindexDomains, "is_domain_removed", state.IsDomainRemoved)
	return nil
}

func originalText(rec *apiwrite.Record, field string) *string {
	value := rec.Original(field)
	if value == nil {
		return nil
	}
	return new(apiwrite.String(value))
}

func partDeleting(u *apiwrite.Unit, part *apiwrite.Record) error {
	if part.Model.Type == "service_application" {
		if err := part.Set("fqdn", nil); err != nil {
			return err
		}
	}
	for _, from := range []sqltext.SQL{
		"image_scans WHERE resource_type=$1 AND resource_id=$2",
		"image_scan_policies WHERE scope_type=$1 AND scope_id=$2",
		"image_scan_ignores WHERE resource_type=$1 AND resource_id=$2",
		"image_scan_notification_states WHERE resource_type=$1 AND resource_id=$2",
	} {
		if _, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM "+from, part.Model.Class, part.ID()); err != nil {
			return err
		}
	}
	if part.Model.Type == "service_application" {
		if err := u.Save(part); err != nil {
			return err
		}
	}
	for _, table := range []sqltext.SQL{"local_persistent_volumes", "local_file_volumes"} {
		if _, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM "+table+" WHERE resource_type=$1 AND resource_id=$2", part.Model.Class, part.ID()); err != nil {
			return err
		}
	}
	if part.Model.Type == "service_application" {
		return nil
	}
	_, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM scheduled_database_backups WHERE database_type=$1 AND database_id=$2", part.Model.Class, part.ID())
	return err
}

// SetEditableURLs is $part->setEditableUrls(). The caller saves the part.
func SetEditableURLs(part *apiwrite.Record, urls *string) {
	fqdn, overrides := compose.NormalizeDomainPorts(urls, nil)
	set(part, "fqdn", fqdn, "domain_port_overrides", overrides)
}
