package routes

import (
	"app/handlers/api/secrets"
	"app/internal/api"
)

func secretRoutes(r *api.Router) {
	r.Get("/applications/{uuid}/secret-manager", secrets.Application)
	r.Get("/services/{uuid}/secret-manager", secrets.Service)
	r.Get("/databases/{uuid}/secret-manager", secrets.Database)

	r.Write("PATCH /applications/{uuid}/secret-manager", secrets.SetSecretSource("application"))
	r.Write("DELETE /applications/{uuid}/secret-manager", secrets.RemoveSecretSource("application"))
	r.Write("GET /applications/{uuid}/secret-manager/keys", secrets.SecretKeys("application"))
	r.Write("POST /applications/{uuid}/secret-manager/references", secrets.AddSecretReference("application"))
	r.Write("POST /applications/{uuid}/secret-manager/import", secrets.ImportSecrets("application"))

	r.Write("PATCH /services/{uuid}/secret-manager", secrets.SetSecretSource("service"))
	r.Write("DELETE /services/{uuid}/secret-manager", secrets.RemoveSecretSource("service"))
	r.Write("GET /services/{uuid}/secret-manager/keys", secrets.SecretKeys("service"))
	r.Write("POST /services/{uuid}/secret-manager/references", secrets.AddSecretReference("service"))
	r.Write("POST /services/{uuid}/secret-manager/import", secrets.ImportSecrets("service"))

	r.Write("PATCH /databases/{uuid}/secret-manager", secrets.SetSecretSource("database"))
	r.Write("DELETE /databases/{uuid}/secret-manager", secrets.RemoveSecretSource("database"))
	r.Write("GET /databases/{uuid}/secret-manager/keys", secrets.SecretKeys("database"))
	r.Write("POST /databases/{uuid}/secret-manager/references", secrets.AddSecretReference("database"))
	r.Write("POST /databases/{uuid}/secret-manager/import", secrets.ImportSecrets("database"))
}
