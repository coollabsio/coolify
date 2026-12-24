package main

import (
	"app/internal/apiwritecreds"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		const github, gitlab, keys = "/api/v1/github-apps", "/api/v1/gitlab-apps", "/api/v1/security/keys"
		a.handleWrite(routes, "POST "+github, apiwritecreds.CreateGithub)
		a.handleWrite(routes, "PATCH "+github+"/{github_app_id}", apiwritecreds.UpdateGithub)
		a.handleWrite(routes, "DELETE "+github+"/{github_app_id}", apiwritecreds.DeleteGithub)
		a.handleWrite(routes, "GET "+github+"/{github_app_id}/repositories", apiwritecreds.Repositories)
		a.handleWrite(routes, "GET "+github+"/{github_app_id}/repositories/{owner}/{repo}/branches", apiwritecreds.Branches)
		a.handleWrite(routes, "POST "+gitlab, apiwritecreds.CreateGitlab)
		a.handleWrite(routes, "PATCH "+gitlab+"/{gitlab_app_id}", apiwritecreds.UpdateGitlab)
		a.handleWrite(routes, "DELETE "+gitlab+"/{gitlab_app_id}", apiwritecreds.DeleteGitlab)
		a.handleWrite(routes, "POST "+keys, apiwritecreds.CreateKey)
		a.handleWrite(routes, "PATCH "+keys+"/{uuid}", apiwritecreds.UpdateKey)
		a.handleWrite(routes, "DELETE "+keys+"/{uuid}", apiwritecreds.DeleteKey)
		const integrations = "/api/v1/security/integration-tokens"
		a.handleWrite(routes, "POST "+integrations, apiwritecreds.CreateIntegration)
		a.handleWrite(routes, "PATCH "+integrations+"/{uuid}", apiwritecreds.UpdateIntegration)
		a.handleWrite(routes, "DELETE "+integrations+"/{uuid}", apiwritecreds.DeleteIntegration)
		a.handleWrite(routes, "POST "+integrations+"/{uuid}/sync-zones", apiwritecreds.SyncZones)
	})
}
