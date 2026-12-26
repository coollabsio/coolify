package routes

import (
	"app/handlers/api/config"
	"app/internal/api"
)

func configRoutes(r *api.Router) {
	r.Get("/config/links/{uuid}", func(c *api.Context) {
		config.Serve(c.W, c.R, c.DB, c.P, false)
	})
	r.Get("/config/links/{uuid}/revisions", func(c *api.Context) {
		config.Serve(c.W, c.R, c.DB, c.P, true)
	})

	r.Write("POST /config/links", config.CreateLink)
	r.Write("PATCH /config/links/{uuid}", config.UpdateLink)
	r.Write("DELETE /config/links/{uuid}", config.DeleteLink)
	r.Write("POST /config/links/{uuid}/suspend", config.SuspendLink)
	r.Write("POST /config/links/{uuid}/resume", config.ResumeLink)
	r.Write("POST /config/links/{uuid}/apply", config.ApplyLink)
	r.Write("POST /environments/{uuid}/config/plan", config.PlanEnvironment)
	r.Write("POST /environments/{uuid}/config/template", config.CreateTemplate)
	r.Write("POST /environments/{uuid}/config/template/plan", config.PlanTemplate)
	r.Write("POST /config/revisions/{uuid}/retry", config.RetryRevision)
	r.Write("POST /config/revisions/{uuid}/release", config.ReleaseRevision)
	r.Write("POST /config/revisions/{uuid}/approve", config.ApproveRevision)
}
