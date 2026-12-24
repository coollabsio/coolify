package composestore

import (
	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
)

// PortOverrides are the ports of the domains that the user chose, by the domain without a port.
func PortOverrides(rec *apiwrite.Record) *php.Array { return array(rec, "domain_port_overrides") }

// EditableURLs is the attribute "url" of a service application.
func EditableURLs(part *apiwrite.Record) *string {
	return compose.EditableDomains(text(part, "fqdn"), PortOverrides(part))
}
