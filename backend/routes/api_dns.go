package routes

import (
	"app/handlers/api/dns"
	"app/internal/api"
)

func dnsRoutes(r *api.Router) {
	r.Get("/dns/zones", dns.Zones)
	r.Get("/applications/{uuid}/dns", dns.Application)
	r.Get("/services/{uuid}/dns", dns.Service)

	r.Write("POST /applications/{uuid}/dns", dns.CreateDNS("application"))
	r.Write("POST /applications/{uuid}/dns/replace", dns.ReplaceDNS("application"))
	r.Write("DELETE /applications/{uuid}/dns/{hostname}", dns.ReleaseDNS("application"))

	r.Write("POST /services/{uuid}/dns", dns.CreateDNS("service"))
	r.Write("POST /services/{uuid}/dns/replace", dns.ReplaceDNS("service"))
	r.Write("DELETE /services/{uuid}/dns/{hostname}", dns.ReleaseDNS("service"))
}
