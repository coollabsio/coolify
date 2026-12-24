package main

import (
	"app/internal/apiwriteconf"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		for _, kind := range []string{"application", "service"} {
			a.handleWrite(routes, "POST /api/v1/"+kind+"s/{uuid}/dns", apiwriteconf.CreateDNS(kind))
			a.handleWrite(routes, "POST /api/v1/"+kind+"s/{uuid}/dns/replace", apiwriteconf.ReplaceDNS(kind))
			a.handleWrite(routes, "DELETE /api/v1/"+kind+"s/{uuid}/dns/{hostname}", apiwriteconf.ReleaseDNS(kind))
		}
	})
}
