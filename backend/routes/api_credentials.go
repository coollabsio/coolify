package routes

import (
	"app/handlers/api/credentials"
	"app/internal/api"
)

func credentialRoutes(r *api.Router) {
	r.Get("/github-apps", credentials.ListGithub)
	r.Write("POST /github-apps", credentials.CreateGithub)
	r.Write("PATCH /github-apps/{github_app_id}", credentials.UpdateGithub)
	r.Write("DELETE /github-apps/{github_app_id}", credentials.DeleteGithub)
	r.Write("GET /github-apps/{github_app_id}/repositories", credentials.Repositories)
	r.Write("GET /github-apps/{github_app_id}/repositories/{owner}/{repo}/branches", credentials.Branches)

	r.Get("/gitlab-apps", credentials.ListGitlab)
	r.Write("POST /gitlab-apps", credentials.CreateGitlab)
	r.Write("PATCH /gitlab-apps/{gitlab_app_id}", credentials.UpdateGitlab)
	r.Write("DELETE /gitlab-apps/{gitlab_app_id}", credentials.DeleteGitlab)
	r.Get("/gitea-apps", credentials.ListGitea)

	r.Get("/security/keys", credentials.ListKeys)
	r.Get("/security/keys/{uuid}", credentials.ShowKey)
	r.Write("POST /security/keys", credentials.CreateKey)
	r.Write("PATCH /security/keys/{uuid}", credentials.UpdateKey)
	r.Write("DELETE /security/keys/{uuid}", credentials.DeleteKey)

	r.Get("/security/integration-tokens", credentials.ListIntegrations)
	r.Get("/security/integration-tokens/{uuid}", credentials.ShowIntegration)
	r.Write("POST /security/integration-tokens", credentials.CreateIntegration)
	r.Write("PATCH /security/integration-tokens/{uuid}", credentials.UpdateIntegration)
	r.Write("DELETE /security/integration-tokens/{uuid}", credentials.DeleteIntegration)
	r.Write("POST /security/integration-tokens/{uuid}/sync-zones", credentials.SyncZones)

	r.Get("/s3-storages", credentials.ListStorages)
	r.Get("/s3-storages/{uuid}", credentials.ShowStorage)
	r.Write("POST /s3-storages", credentials.CreateStorage)
	r.Write("PATCH /s3-storages/{uuid}", credentials.UpdateStorage)
	r.Write("DELETE /s3-storages/{uuid}", credentials.DeleteStorage)
	r.Write("POST /s3-storages/{uuid}/validate", credentials.ValidateStorage)

	r.TokenExchange("POST /auth/oidc/token", credentials.ExchangeOIDCToken)
}
