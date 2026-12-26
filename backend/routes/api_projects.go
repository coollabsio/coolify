package routes

import (
	"app/handlers/api/projects"
	"app/internal/api"
)

func projectRoutes(r *api.Router) {
	r.Core("/projects", projects.Index)
	r.Core("/projects/{uuid}", projects.Show)
	r.Core("/projects/{uuid}/environments", projects.Environments)
	r.Get("/projects/{uuid}/{environment_name_or_uuid}", projects.ShowEnvironment)

	r.ProjectUpdate("PATCH /projects/{uuid}", projects.Update)
	r.ProjectWrite("POST /projects", projects.Create)
	r.ProjectWrite("DELETE /projects/{uuid}", projects.Delete)
	r.ProjectWrite("POST /projects/{uuid}/environments", projects.CreateEnvironment)
	r.ProjectWrite("PATCH /projects/{uuid}/environments/{environment_name_or_uuid}", projects.UpdateEnvironment)
	r.ProjectWrite("DELETE /projects/{uuid}/environments/{environment_name_or_uuid}", projects.DeleteEnvironment)
}
