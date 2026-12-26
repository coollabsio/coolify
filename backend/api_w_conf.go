package main

import (
	"app/handlers/api/config"
	"app/handlers/api/dns"
	"app/handlers/api/secrets"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		for _, kind := range []string{"application", "service"} {
			a.handleWrite(routes, "POST /api/v1/"+kind+"s/{uuid}/dns", dns.CreateDNS(kind))
			a.handleWrite(routes, "POST /api/v1/"+kind+"s/{uuid}/dns/replace", dns.ReplaceDNS(kind))
			a.handleWrite(routes, "DELETE /api/v1/"+kind+"s/{uuid}/dns/{hostname}", dns.ReleaseDNS(kind))
		}
		for _, kind := range []string{"application", "service", "database"} {
			a.handleWrite(routes, "PATCH /api/v1/"+kind+"s/{uuid}/secret-manager", secrets.SetSecretSource(kind))
			a.handleWrite(routes, "DELETE /api/v1/"+kind+"s/{uuid}/secret-manager", secrets.RemoveSecretSource(kind))
			a.handleWrite(routes, "GET /api/v1/"+kind+"s/{uuid}/secret-manager/keys", secrets.SecretKeys(kind))
			a.handleWrite(routes, "POST /api/v1/"+kind+"s/{uuid}/secret-manager/references", secrets.AddSecretReference(kind))
			a.handleWrite(routes, "POST /api/v1/"+kind+"s/{uuid}/secret-manager/import", secrets.ImportSecrets(kind))
		}
		a.handleWrite(routes, "POST /api/v1/config/links", config.CreateLink)
		a.handleWrite(routes, "PATCH /api/v1/config/links/{uuid}", config.UpdateLink)
		a.handleWrite(routes, "DELETE /api/v1/config/links/{uuid}", config.DeleteLink)
		a.handleWrite(routes, "POST /api/v1/config/links/{uuid}/suspend", config.SuspendLink)
		a.handleWrite(routes, "POST /api/v1/config/links/{uuid}/resume", config.ResumeLink)
		a.handleWrite(routes, "POST /api/v1/config/links/{uuid}/apply", config.ApplyLink)
		a.handleWrite(routes, "POST /api/v1/environments/{uuid}/config/plan", config.PlanEnvironment)
		a.handleWrite(routes, "POST /api/v1/environments/{uuid}/config/template", config.CreateTemplate)
		a.handleWrite(routes, "POST /api/v1/environments/{uuid}/config/template/plan", config.PlanTemplate)
		a.handleWrite(routes, "POST /api/v1/config/revisions/{uuid}/retry", config.RetryRevision)
		a.handleWrite(routes, "POST /api/v1/config/revisions/{uuid}/release", config.ReleaseRevision)
		a.handleWrite(routes, "POST /api/v1/config/revisions/{uuid}/approve", config.ApproveRevision)
	})
}
