package deployments

import (
	"net/http"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/sitearchive"
	"app/internal/webauth"
	"app/models"
)

// ArchiveAction opens the application for a user who can change and deploy it.
func ArchiveAction(run func(p *resources.Page) (*webauth.Response, error)) webauth.Handler {
	handler := resources.Action("update", func(p *resources.Page) (*webauth.Response, error) {
		if err := p.Authorize("deploy"); err != nil {
			return nil, err
		}
		return run(p)
	})
	return func(c *webauth.Context) (*webauth.Response, error) {
		response, err := handler(c)
		if missing, ok := err.(*webauth.Abort); ok && missing.Status == http.StatusNotFound {
			return nil, &webauth.Abort{Status: http.StatusNotFound}
		}
		return response, err
	}
}

const notAnArchiveSite = "This application is not deployed from an uploaded archive."

func PrepareArchive(p *resources.Page) (*webauth.Response, error) {
	if !apiwrite.Bool(p.Record.Get("is_archive_source")) {
		return resourcepage.Answer(p.Context, nil, resourcepage.Failure(notAnArchiveSite))
	}
	upload, err := sitearchive.New(p.Unit).PrepareS3(p.TeamID)
	if err != nil {
		return toastOf(p.Context, err)
	}
	return p.JSON(http.StatusOK, inertia.P("upload_id", upload.UploadID, "url", upload.URL, "headers", []any{}, "expires_at", upload.Expires.Format("2006-01-02T15:04:05-07:00")))
}

func DeployArchive(p *resources.Page) (*webauth.Response, error) {
	in, err := resourcepage.Validate(p.Context, apiwrite.F("uploadId", "required|string|max:255"))
	if err != nil {
		return nil, err
	}
	app, err := models.Of[models.Application](p.Record)
	if err != nil {
		return nil, err
	}
	if !app.IsArchiveSource {
		return resourcepage.Answer(p.Context, nil, resourcepage.Failure(notAnArchiveSite))
	}
	store := sitearchive.New(p.Unit)
	store.Page = true
	_, result, err := store.Publish(app, p.TeamID, in.Text("uploadId"))
	if err != nil {
		return toastOf(p.Context, err)
	}
	if result.UUID == "" {
		return resourcepage.Answer(p.Context, nil, resourcepage.Failure(phpvalue.EscapeHTML(result.Message)))
	}
	return p.JSON(http.StatusOK, inertia.P("redirect", p.URL(resourcepage.DeploymentURL(p.Context, resourcepage.Of(p), result.UUID))))
}
