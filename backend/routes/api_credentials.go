package routes

import (
	"app/handlers/api/credentials"
	"app/internal/api"
)

func credentialRoutes(r *api.Router) {
	h := credentials.Handler{DB: r.DB, Effects: r.Effects, Cloud: r.Cloud}
	r.Get("/security/integration-tokens", adapt(h.Tokens))
	r.Get("/security/integration-tokens/{uuid}", adapt(h.Tokens))
	r.Get("/s3-storages", adapt(h.Storages))
	r.Get("/s3-storages/{uuid}", adapt(h.Storages))

	keyReads := credentials.Keys{DB: r.DB, Effects: r.Effects, Cloud: r.Cloud}
	r.Get("/security/keys", adapt(keyReads.Serve))
	r.Get("/security/keys/{uuid}", adapt(keyReads.Serve))

	const github, gitlab, keys = "/github-apps", "/gitlab-apps", "/security/keys"
	r.Write("POST "+github, credentials.CreateGithub)
	r.Write("PATCH "+github+"/{github_app_id}", credentials.UpdateGithub)
	r.Write("DELETE "+github+"/{github_app_id}", credentials.DeleteGithub)
	r.Write("GET "+github+"/{github_app_id}/repositories", credentials.Repositories)
	r.Write("GET "+github+"/{github_app_id}/repositories/{owner}/{repo}/branches", credentials.Branches)
	r.Write("POST "+gitlab, credentials.CreateGitlab)
	r.Write("PATCH "+gitlab+"/{gitlab_app_id}", credentials.UpdateGitlab)
	r.Write("DELETE "+gitlab+"/{gitlab_app_id}", credentials.DeleteGitlab)
	r.Write("POST "+keys, credentials.CreateKey)
	r.Write("PATCH "+keys+"/{uuid}", credentials.UpdateKey)
	r.Write("DELETE "+keys+"/{uuid}", credentials.DeleteKey)
	const integrations = "/security/integration-tokens"
	r.Write("POST "+integrations, credentials.CreateIntegration)
	r.Write("PATCH "+integrations+"/{uuid}", credentials.UpdateIntegration)
	r.Write("DELETE "+integrations+"/{uuid}", credentials.DeleteIntegration)
	r.Write("POST "+integrations+"/{uuid}/sync-zones", credentials.SyncZones)
	const storages = "/s3-storages"
	r.Write("POST "+storages, credentials.CreateStorage)
	r.Write("PATCH "+storages+"/{uuid}", credentials.UpdateStorage)
	r.Write("DELETE "+storages+"/{uuid}", credentials.DeleteStorage)
	r.Write("POST "+storages+"/{uuid}/validate", credentials.ValidateStorage)
	r.TokenExchange("POST /auth/oidc/token", credentials.ExchangeOIDCToken)
}
