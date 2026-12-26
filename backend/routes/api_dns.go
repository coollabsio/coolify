package routes

import (
	"app/handlers/api/dns"
	"app/internal/api"
)

func dnsRoutes(r *api.Router) {
	h := dns.Handler{DB: r.DB, Effects: r.Effects, Cloud: r.Cloud}
	r.Get("/dns/zones", adapt(h.Zones))
	r.Get("/applications/{uuid}/dns", adapt(h.Application))
	r.Get("/services/{uuid}/dns", adapt(h.Service))

	for _, kind := range []string{"application", "service"} {
		r.Write("POST /"+kind+"s/{uuid}/dns", dns.CreateDNS(kind))
		r.Write("POST /"+kind+"s/{uuid}/dns/replace", dns.ReplaceDNS(kind))
		r.Write("DELETE /"+kind+"s/{uuid}/dns/{hostname}", dns.ReleaseDNS(kind))
	}
}
