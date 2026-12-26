package routes

import (
	"app/handlers/api/secrets"
	"app/internal/api"
)

func secretRoutes(r *api.Router) {
	s := secrets.Handler{DB: r.DB}
	r.Get("/applications/{uuid}/secret-manager", adapt(s.Manager))
	r.Get("/services/{uuid}/secret-manager", adapt(s.Manager))
	r.Get("/databases/{uuid}/secret-manager", adapt(s.Manager))

	for _, kind := range []string{"application", "service", "database"} {
		r.Write("PATCH /"+kind+"s/{uuid}/secret-manager", secrets.SetSecretSource(kind))
		r.Write("DELETE /"+kind+"s/{uuid}/secret-manager", secrets.RemoveSecretSource(kind))
		r.Write("GET /"+kind+"s/{uuid}/secret-manager/keys", secrets.SecretKeys(kind))
		r.Write("POST /"+kind+"s/{uuid}/secret-manager/references", secrets.AddSecretReference(kind))
		r.Write("POST /"+kind+"s/{uuid}/secret-manager/import", secrets.ImportSecrets(kind))
	}
}
