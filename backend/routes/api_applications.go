package routes

import (
	"app/handlers/api/applications"
	"app/internal/api"
)

func applicationRoutes(r *api.Router) {
	route := func(kind string) api.Handler {
		return func(c *api.Context) {
			applications.Serve(c.W, c.R, c.DB, c.P, kind)
		}
	}
	r.Get("/applications", route("list"))
	r.Get("/applications/{uuid}", route("detail"))
	r.Get("/applications/{uuid}/storages", route("storages"))
	r.Get("/applications/{uuid}/destinations", route("destinations"))

	for path, kind := range map[string]applications.Kind{
		"public": applications.Public, "private-deploy-key": applications.DeployKey,
		"private-github-app": applications.GithubApp, "private-gitea-app": applications.GiteaApp,
		"dockerfile": applications.Dockerfile, "dockerimage": applications.Image,
	} {
		r.Write("POST /applications/"+path, applications.Create(kind))
	}
	r.Write("POST /applications/archive", applications.CreateArchiveSite)
	r.Write("POST /applications/archive/uploads", applications.UploadArchive)
	r.Write("POST /applications/archive/uploads/s3", applications.PrepareArchiveUpload)
	r.Write("POST /applications/{uuid}/archive", applications.DeployArchive)
	r.Write("PATCH /applications/{uuid}", applications.Update)
	r.Write("DELETE /applications/{uuid}", applications.Delete)

	const app = "/applications/{uuid}"
	r.Write("POST "+app+"/start", applications.Start)
	r.Write("POST "+app+"/restart", applications.Restart)
	r.Write("POST "+app+"/stop", applications.Stop)
	r.Write("POST "+app+"/rollback", applications.Rollback)
	r.Write("GET "+app+"/rollback-images", applications.RollbackImages)
	r.Write("POST "+app+"/destinations", applications.AddDestination)
	r.Write("DELETE "+app+"/destinations/{destination_uuid}", applications.RemoveDestination)
	r.Write("POST "+app+"/destinations/{destination_uuid}/deploy", applications.DeployDestination)
	r.Write("POST "+app+"/previews", applications.CreatePreview)
	r.Write("PATCH "+app+"/previews/{pull_request_id}", applications.UpdatePreview)
	r.Write("DELETE "+app+"/previews/{pull_request_id}", applications.DeletePreview)
	r.Write("POST "+app+"/previews/{pull_request_id}/approve", applications.ApprovePreview)
	r.Write("GET "+app+"/logs", applications.Logs)
	r.Write("GET "+app+"/previews/{pull_request_id}/logs", applications.PreviewLogs)
	r.Terminal("POST "+app+"/exec", applications.Exec)

	previews := func(c *api.Context) {
		applications.Previews(c.W, c.R, c.DB, c.P)
	}
	r.Get("/applications/{uuid}/previews", previews)
	r.Get("/applications/{uuid}/previews/{pull_request_id}", previews)
}
