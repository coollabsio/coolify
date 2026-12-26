package main

import (
	"net/http"

	"app/handlers/web/canvas"
	"app/handlers/web/create"
	"app/handlers/web/dashboard"
	"app/handlers/web/projects"
	"app/handlers/web/realtime"
	"app/handlers/web/search"
	"app/handlers/web/servers"
	"app/handlers/web/sharedvariables"
	"app/handlers/web/tags"
	"app/internal/access"
	"app/internal/canvasview"
	"app/internal/configlinks"
	"app/internal/inertia"
	"app/internal/places"
	sharedvariablespkg "app/internal/sharedvariables"
	"app/internal/webauth"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("onboarding", servers.Onboarding)
		app.Handle("onboarding.action", servers.OnboardingAction)
		app.Handle("onboarding.validation-step", func(c *webauth.Context) (*webauth.Response, error) {
			c.Params["server_uuid"] = c.Params["uuid"]
			return servers.ShowValidationStep(c)
		})
		app.Handle("onboarding.activity", servers.LayoutActivity)
	})
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("shell.search.index", search.Index)
		app.Handle("shell.search.create-form", search.CreateForm)
		app.Handle("shell.search.servers", search.ForWriters(search.Servers))
		app.Handle("shell.search.destinations", search.ForWriters(search.Destinations))
		app.Handle("shell.search.projects", search.ForWriters(search.Projects))
		app.Handle("shell.search.environments", search.ForWriters(search.Environments))
		app.Handle("shell.search.choose", search.ForWriters(search.Choose))
		app.Handle("shell.search.project", func(c *webauth.Context) (*webauth.Response, error) {
			path, err := places.CreateProject(c)
			return search.SearchCreated(c, c.URL(path), err)
		})
		app.Handle("shell.search.team", func(c *webauth.Context) (*webauth.Response, error) {
			return search.SearchCreated(c, c.Path("team.index"), c.CreateTeam())
		})
	})
}

// The canvas calls routes of the REST API with the browser session: canvas/api/<path> is /api/v1/<path>.
func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		for route, handler := range canvas.CanvasReads {
			app.Handle(route, func(c *webauth.Context) (*webauth.Response, error) {
				return c.API(func(w http.ResponseWriter, r *http.Request, p access.Principal) { handler(c.App, w, r, p) }), nil
			})
		}
		for route, handler := range canvas.CanvasWrites {
			app.Handle(route, func(c *webauth.Context) (*webauth.Response, error) { return c.API(c.App.Write.Handle(handler)), nil })
		}
	})
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		canvas.CanvasRead(app, "tags/canvas", canvas.TagsGraph)
		canvas.CanvasWrite(app, "POST canvas/api/tags/canvas/links", canvas.AddTag)
		canvas.CanvasWrite(app, "DELETE canvas/api/tags/canvas/links/{link_id}", canvas.RemoveTag)
		for _, scope := range []string{"team", "{scope}/{uuid}"} {
			canvas.CanvasRead(app, "shared-variables/"+scope+"/canvas", canvas.VariablesGraph)
			canvas.CanvasWrite(app, "POST canvas/api/shared-variables/"+scope+"/canvas/links", canvas.UseVariable)
			canvas.CanvasWrite(app, "DELETE canvas/api/shared-variables/"+scope+"/canvas/links/{link_id}", canvas.RemoveVariable)
		}
	})
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		canvas.CanvasRead(app, "projects/canvas", canvas.ProjectsGraph)
		canvas.CanvasRead(app, "projects/{uuid}/canvas", canvas.ProjectGraph)
		canvas.CanvasRead(app, "projects/{uuid}/environments/{environment_name_or_uuid}/canvas", canvas.EnvironmentGraph)
	})
	const environment = "canvas/api/projects/{uuid}/environments/{environment_name_or_uuid}/canvas/"
	canvas.CanvasWrites["PATCH canvas/api/projects/canvas/positions"] = canvas.SaveZones("project")
	canvas.CanvasWrites["PATCH "+environment+"positions"] = canvas.SaveCards
	canvas.CanvasWrites["POST "+environment+"links"] = canvas.CreateLink
	canvas.CanvasWrites["PATCH "+environment+"links/{link_uuid}"] = canvas.RenameLink
	canvas.CanvasWrites["DELETE "+environment+"links/{link_uuid}"] = canvas.DeleteLink
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		canvas.CanvasRead(app, "servers/canvas", canvas.ServersGraph)
		canvas.CanvasRead(app, "dashboard/canvas", canvas.DashboardGraph)
		canvas.CanvasRead(app, "servers/{uuid}/canvas", canvas.ServerGraph)
		canvas.CanvasRead(app, "servers/{uuid}/canvas/containers", canvas.ServerContainers)
		canvas.CanvasRead(app, "servers/{uuid}/canvas/usage", canvas.ServerUsage)
	})
	canvas.CanvasWrites["PATCH canvas/api/servers/canvas/positions"] = canvas.SaveZones("server")
	canvas.CanvasWrites["PATCH canvas/api/dashboard/canvas/positions"] = canvas.SaveZones("server")
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("project.index", projects.Index)
		app.Handle("project.show", projects.Show)
	})
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("backups", dashboard.Backups)
		app.Handle("backups.data", dashboard.BackupsData)
	})
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("deploy-canvas", canvas.Deploy)
		app.Handle("tags.canvas", func(c *webauth.Context) (*webauth.Response, error) { return tags.RenderCanvas(c, nil) })
		app.Handle("tags.canvas.store", tags.StoreFromCanvas)
		app.Handle("project.canvas.index", projects.IndexCanvas)
		app.Handle("project.canvas.index.store", projects.StoreFromCanvas)
		app.Handle("project.canvas", func(c *webauth.Context) (*webauth.Response, error) {
			p, err := places.Find(c, false)
			if err != nil {
				return nil, err
			}
			canvasview.Remember(c, "project")
			return projects.ProjectCanvas(c, p)
		})
		app.Handle("project.canvas.environment.store", projects.StoreEnvironmentFromCanvas)
		app.Handle("project.environment.canvas", projects.EnvironmentCanvas)
		app.Handle("server.canvas.index", canvas.Servers)
		for _, scope := range sharedvariablespkg.Scopes {
			app.Handle("shared-variables."+scope+".canvas", sharedvariables.Canvas)
			app.Handle("shared-variables."+scope+".canvas.store", sharedvariables.StoreFromCanvas)
		}
	})
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) { app.Handle("server.canvas", canvas.Server) })
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("project.clone-me", projects.Clone)
		app.Handle("project.clone-me.store", projects.StoreClone)
	})
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("project.environment.configuration", projects.Configuration)
		app.Handle(projects.ConfigRoute+"export", projects.ExportConfiguration)
		app.Handle(projects.ConfigRoute+"connect.preview", projects.PreviewConnect)
		app.Handle(projects.ConfigRoute+"connect", projects.ConnectRepository)
		app.Handle(projects.ConfigRoute+"server.preview", projects.PreviewConfigServer)
		app.Handle(projects.ConfigRoute+"server", projects.ChangeConfigServer)
		app.Handle(projects.ConfigRoute+"auto-apply", projects.WithLink("", func(e *projects.ConfigLink) error {
			if err := e.Link.Set("auto_apply", e.C.Form().Boolean("auto_apply", false)); err != nil {
				return err
			}
			return e.Call.Save(e.Link.Record)
		}))
		app.Handle(projects.ConfigRoute+"suspend", projects.WithLink("Link suspended. Settings can be edited in Coolify again.", func(e *projects.ConfigLink) error {
			return configlinks.Suspend(e.Call, e.Link)
		}))
		app.Handle(projects.ConfigRoute+"resume", projects.WithLink("Link resumed. coolify.json manages this environment again.", func(e *projects.ConfigLink) error {
			_, err := configlinks.Resume(e.Call, e.Link)
			return err
		}))
		app.Handle(projects.ConfigRoute+"disconnect", projects.WithLink("Disconnected. The resources stay and can be edited in Coolify.", func(e *projects.ConfigLink) error {
			return e.Link.Disconnect(e.Call.Unit, e.Call.P.UserID)
		}))
		app.Handle(projects.ConfigRoute+"resume.preview", projects.PreviewResume)
		app.Handle(projects.ConfigRoute+"approve", projects.ApproveRevision)
		app.Handle(projects.ConfigRoute+"release", projects.WithLink("", func(e *projects.ConfigLink) error {
			revision, err := e.Revision()
			if err != nil {
				return err
			}
			return configlinks.Release(e.Call, e.Link, revision)
		}))
		app.Handle(projects.ConfigRoute+"retry", projects.RetryRevision)
	})
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("project.resource.create", create.Show)
		app.Handle("project.resource.create.store", create.Store)
		app.Handle("project.resource.create.choose", create.Choose)
	})
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("project.resource.create.application", create.StoreApplication)
		app.Handle("project.resource.create.static-archive.prepare-s3", create.PrepareArchive)
	})
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("project.resource.create.public", create.CheckPublic)
		app.Handle("project.resource.create.repositories", create.Repositories)
		app.Handle("project.resource.create.branches", create.Branches)
	})
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("project.resource.create.scan", create.Scan)
		app.Handle("project.resource.create.config-plan", create.PlanConfigFile)
		app.Handle("project.resource.create.config-create", create.StoreFromConfigFile)
	})
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("dashboard", dashboard.Show)
		app.Handle("dashboard.stars.destroy", dashboard.DestroyStar)
		app.Handle("dashboard.stars.reorder", dashboard.ReorderStars)
		app.Handle("dashboard.canvas", dashboard.Canvas)
	})
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) { app.Handle("deployments.index", dashboard.Deployments) })
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("project.index.store", projects.Store)
		app.Handle("project.environment.store", projects.StoreEnvironment)
		app.Handle("project.edit", func(c *webauth.Context) (*webauth.Response, error) {
			p, err := places.Find(c, false)
			if err != nil {
				return nil, err
			}
			return projects.EditPage(c, p, nil)
		})
		app.Handle("project.edit.update", projects.Update)
		app.Handle("project.destroy", projects.Destroy)
		app.HandleUpload("project.icon.store", 32<<20, projects.StoreIcon)
		app.Handle("project.icon.destroy", projects.DestroyIcon)
		app.Handle("project.icon", projects.Icon)
		app.Handle("project.environment.edit", func(c *webauth.Context) (*webauth.Response, error) {
			p, err := places.Find(c, false)
			if err != nil {
				return nil, err
			}
			return projects.EnvironmentEditPage(c, p, nil)
		})
		app.Handle("project.environment.update", projects.UpdateEnvironment)
		app.Handle("project.environment.destroy", projects.Destroy)
	})
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("metrics", dashboard.Metrics)
		app.Handle("metrics.data", dashboard.MetricsData)
		app.Handle("metrics.enable", dashboard.EnableMetrics)
	})
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("project.resource.index", projects.Resources)
		app.Handle("project.resource.index.rows", projects.RefreshResources)
	})
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("security", dashboard.Security)
		app.Handle("security.data", dashboard.SecurityData)
	})
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("tags.show", tags.Show)
		app.Handle("tags.store", tags.Store)
		app.Handle("tags.deployments", tags.WithTag(func(c *webauth.Context, t *tags.Tag) (*webauth.Response, error) {
			rows, err := tags.TagDeployments(c, t)
			if err != nil {
				return nil, err
			}
			return c.JSON(http.StatusOK, inertia.P("deployments", rows))
		}))
		app.Handle("tags.resources", tags.WithTag(func(c *webauth.Context, t *tags.Tag) (*webauth.Response, error) { return tags.TagResources(c, t) }))
		app.Handle("tags.resources.toggle", tags.WithTag(tags.ToggleResource))
		app.Handle("tags.destroy", tags.WithTag(tags.Destroy))
		app.Handle("tags.redeploy", tags.WithTag(tags.Redeploy))
	})
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("analytics", dashboard.Analytics)
		app.Handle("analytics.data", dashboard.AnalyticsData)
		app.Handle("dashboard.traffic", dashboard.Traffic)
	})
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("usage", dashboard.Usage)
		app.Handle("usage.live", dashboard.UsageLive)
	})
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("shared-variables.index", sharedvariables.Index)
		app.Handle("shared-variables.project.index", sharedvariables.Projects)
		app.Handle("shared-variables.environment.index", sharedvariables.Environments)
		app.Handle("shared-variables.server.index", sharedvariables.Servers)
		for _, scope := range sharedvariablespkg.Scopes {
			app.Handle((&sharedvariablespkg.Owner{Scope: scope}).Page(), sharedvariables.Show)
			app.Handle("shared-variables."+scope+".store", sharedvariables.Store)
			app.Handle("shared-variables."+scope+".dev-view", sharedvariables.SaveLines)
		}
		app.Handle("shared-variables.variable.values", sharedvariables.WithVariable("read", func(v *sharedvariables.VariablePage) (*webauth.Response, error) {
			return v.C.JSON(http.StatusOK, inertia.P("value", v.Shown(), "realValue", nil, "isShared", false, "legacyEscapingChangesValue", false))
		}))
		app.Handle("shared-variables.variable.copy", sharedvariables.WithVariable("read", func(v *sharedvariables.VariablePage) (*webauth.Response, error) {
			return v.C.JSON(http.StatusOK, inertia.P("value", v.Shown()))
		}))
		app.Handle("shared-variables.variable.update", sharedvariables.WithVariable("write", sharedvariables.Update))
		app.Handle("shared-variables.variable.lock", sharedvariables.WithVariable("write", sharedvariables.Lock))
		app.Handle("shared-variables.variable.delete", sharedvariables.WithVariable("write", sharedvariables.Delete))
	})
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("vulnerabilities", dashboard.Vulnerabilities)
		app.Handle("vulnerabilities.data", dashboard.VulnerabilitiesData)
		app.Handle("vulnerabilities.export", dashboard.ExportVulnerabilities)
	})
}

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("GET broadcasting/auth", realtime.Authorize)
	})
}
