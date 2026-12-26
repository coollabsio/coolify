package routes

import (
	"app/handlers/api/applications"
	"app/internal/api"
)

func applicationRoutes(r *api.Router) {
	r.Get("/applications", applications.Index)
	r.Get("/applications/{uuid}", applications.Show)
	r.Get("/applications/{uuid}/storages", applications.Storages)
	r.Get("/applications/{uuid}/destinations", applications.Destinations)
	r.Get("/applications/{uuid}/previews", applications.Previews)
	r.Get("/applications/{uuid}/previews/{pull_request_id}", applications.ShowPreview)

	r.Write("POST /applications/public", applications.Create(applications.Public))
	r.Write("POST /applications/private-deploy-key", applications.Create(applications.DeployKey))
	r.Write("POST /applications/private-github-app", applications.Create(applications.GithubApp))
	r.Write("POST /applications/private-gitea-app", applications.Create(applications.GiteaApp))
	r.Write("POST /applications/dockerfile", applications.Create(applications.Dockerfile))
	r.Write("POST /applications/dockerimage", applications.Create(applications.Image))
	r.Write("POST /applications/archive", applications.CreateArchiveSite)
	r.Write("POST /applications/archive/uploads", applications.UploadArchive)
	r.Write("POST /applications/archive/uploads/s3", applications.PrepareArchiveUpload)
	r.Write("POST /applications/{uuid}/archive", applications.DeployArchive)
	r.Write("PATCH /applications/{uuid}", applications.Update)
	r.Write("DELETE /applications/{uuid}", applications.Delete)

	r.Write("POST /applications/{uuid}/start", applications.Start)
	r.Write("POST /applications/{uuid}/restart", applications.Restart)
	r.Write("POST /applications/{uuid}/stop", applications.Stop)
	r.Write("POST /applications/{uuid}/rollback", applications.Rollback)
	r.Write("GET /applications/{uuid}/rollback-images", applications.RollbackImages)
	r.Write("POST /applications/{uuid}/destinations", applications.AddDestination)
	r.Write("DELETE /applications/{uuid}/destinations/{destination_uuid}", applications.RemoveDestination)
	r.Write("POST /applications/{uuid}/destinations/{destination_uuid}/deploy", applications.DeployDestination)
	r.Write("POST /applications/{uuid}/previews", applications.CreatePreview)
	r.Write("PATCH /applications/{uuid}/previews/{pull_request_id}", applications.UpdatePreview)
	r.Write("DELETE /applications/{uuid}/previews/{pull_request_id}", applications.DeletePreview)
	r.Write("POST /applications/{uuid}/previews/{pull_request_id}/approve", applications.ApprovePreview)
	r.Write("GET /applications/{uuid}/logs", applications.Logs)
	r.Write("GET /applications/{uuid}/previews/{pull_request_id}/logs", applications.PreviewLogs)
	r.Terminal("POST /applications/{uuid}/exec", applications.Exec)
}
