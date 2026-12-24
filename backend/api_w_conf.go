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
		for _, kind := range []string{"application", "service", "database"} {
			a.handleWrite(routes, "PATCH /api/v1/"+kind+"s/{uuid}/secret-manager", apiwriteconf.SetSecretSource(kind))
			a.handleWrite(routes, "DELETE /api/v1/"+kind+"s/{uuid}/secret-manager", apiwriteconf.RemoveSecretSource(kind))
			a.handleWrite(routes, "GET /api/v1/"+kind+"s/{uuid}/secret-manager/keys", apiwriteconf.SecretKeys(kind))
			a.handleWrite(routes, "POST /api/v1/"+kind+"s/{uuid}/secret-manager/references", apiwriteconf.AddSecretReference(kind))
			a.handleWrite(routes, "POST /api/v1/"+kind+"s/{uuid}/secret-manager/import", apiwriteconf.ImportSecrets(kind))
		}
		a.handleWrite(routes, "POST /api/v1/config/links", apiwriteconf.CreateLink)
		a.handleWrite(routes, "PATCH /api/v1/config/links/{uuid}", apiwriteconf.UpdateLink)
		a.handleWrite(routes, "DELETE /api/v1/config/links/{uuid}", apiwriteconf.DeleteLink)
		a.handleWrite(routes, "POST /api/v1/config/links/{uuid}/suspend", apiwriteconf.SuspendLink)
		a.handleWrite(routes, "POST /api/v1/config/links/{uuid}/resume", apiwriteconf.ResumeLink)
		a.handleWrite(routes, "POST /api/v1/config/links/{uuid}/apply", apiwriteconf.ApplyLink)
		a.handleWrite(routes, "POST /api/v1/environments/{uuid}/config/plan", apiwriteconf.PlanEnvironment)
		a.handleWrite(routes, "POST /api/v1/environments/{uuid}/config/template", apiwriteconf.CreateTemplate)
		a.handleWrite(routes, "POST /api/v1/environments/{uuid}/config/template/plan", apiwriteconf.PlanTemplate)
		a.handleWrite(routes, "POST /api/v1/config/revisions/{uuid}/retry", apiwriteconf.RetryRevision)
		a.handleWrite(routes, "POST /api/v1/config/revisions/{uuid}/release", apiwriteconf.ReleaseRevision)
		a.handleWrite(routes, "POST /api/v1/config/revisions/{uuid}/approve", apiwriteconf.ApproveRevision)
	})
}
