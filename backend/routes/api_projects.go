package routes

import (
	"app/handlers/api/projects"
	"app/internal/api"
)

func projectRoutes(r *api.Router) {
	project := func(c *api.Context) { projects.Serve(c.W, c.R, c.DB, c.P, c.R.PathValue("uuid")) }
	r.Core("/projects", project)
	r.Core("/projects/{uuid}", project)
	r.Core("/projects/{uuid}/environments", func(c *api.Context) { projects.Environments(c.W, c.R, c.DB, c.P, c.R.PathValue("uuid")) })
	r.Get("/projects/{uuid}/{environment_name_or_uuid}", func(c *api.Context) { projects.ShowEnvironment(c.W, c.R, c.DB, c.P) })

	r.ProjectUpdate("PATCH /projects/{uuid}", func(c *api.Context) {
		projects.Patch(c.W, c.R, c.DB, c.Effects, c.P, c.R.PathValue("uuid"), c.Cloud, c.Audit)
	})
	writer := projects.Writer{DB: r.DB, Effects: r.Effects, Cloud: r.Cloud, Audit: r.Audit}
	r.ProjectWrite("POST /projects", adapt(writer.Project))
	r.ProjectWrite("DELETE /projects/{uuid}", adapt(writer.Project))
	r.ProjectWrite("POST /projects/{uuid}/environments", adapt(writer.Environment))
	r.ProjectWrite("PATCH /projects/{uuid}/environments/{environment_name_or_uuid}", adapt(writer.Environment))
	r.ProjectWrite("DELETE /projects/{uuid}/environments/{environment_name_or_uuid}", adapt(writer.Environment))
}
