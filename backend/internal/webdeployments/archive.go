package webdeployments

import (
	"net/http"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/sitearchive"
	"app/internal/webauth"
	"app/internal/webresource"
)

func init() {
	webresource.AddAction(onlyApplication, "general.archive.prepare-s3", archiveAction(prepareArchive))
	webresource.AddAction(onlyApplication, "general.archive.deploy", archiveAction(deployArchive))
}

// archiveAction opens the application for a user who can change and deploy it.
func archiveAction(run func(p *webresource.Page) (*webauth.Response, error)) webauth.Handler {
	handler := webresource.Action("update", func(p *webresource.Page) (*webauth.Response, error) {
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

func prepareArchive(p *webresource.Page) (*webauth.Response, error) {
	if !apiwrite.Bool(p.Record.Get("is_archive_source")) {
		return answer(p.Context, nil, failure(notAnArchiveSite))
	}
	upload, err := sitearchive.New(p.Unit).PrepareS3(p.TeamID)
	if err != nil {
		return toastOf(p.Context, err)
	}
	return p.JSON(http.StatusOK, inertia.P("upload_id", upload.UploadID, "url", upload.URL, "headers", []any{}, "expires_at", upload.Expires.Format("2006-01-02T15:04:05-07:00")))
}

func deployArchive(p *webresource.Page) (*webauth.Response, error) {
	in, err := validate(p.Context, apiwrite.F("uploadId", "required|string|max:255"))
	if err != nil {
		return nil, err
	}
	if !apiwrite.Bool(p.Record.Get("is_archive_source")) {
		return answer(p.Context, nil, failure(notAnArchiveSite))
	}
	store := sitearchive.New(p.Unit)
	store.Page = true
	_, result, err := store.Publish(p.Record, p.TeamID, in.Text("uploadId"))
	if err != nil {
		return toastOf(p.Context, err)
	}
	if result.UUID == "" {
		return answer(p.Context, nil, failure(e(result.Message)))
	}
	return p.JSON(http.StatusOK, inertia.P("redirect", p.URL(deploymentURL(p.Context, of(p), result.UUID))))
}
