package createapplication

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/databaseimport"
	"app/internal/sitearchive"
	"app/models"
)

const uploadBytesPerHour = 5 << 30

// ArchiveError is the 422 for an archive that StaticSiteArchive does not accept.
func ArchiveError(err error) error {
	if reason, ok := errors.AsType[*sitearchive.Refused](err); ok {
		return apiwrite.Fail(http.StatusUnprocessableEntity, apiwrite.M("message", reason.Message, "errors", apiwrite.M(reason.Field, []string{reason.Message})))
	}
	return err
}

// ReceiveArchive is StaticSiteArchive::receiveUpload(): it keeps an archive, or one DropZone chunk of it, for the team of
// c.P. The caller checked that the user can upload for the team. The file is in the storage directory.
func ReceiveArchive(c *apiwrite.Call, in apiwrite.Input, file apiwrite.File, sent bool) (*apiwrite.Response, error) {
	store := sitearchive.New(c.Unit)
	if storage, err := store.Configured(); err != nil {
		return nil, err
	} else if storage != 0 {
		return nil, fileError(http.StatusConflict, "Uploads go to the S3 storage of this instance. Reload the page, or use POST /api/v1/applications/archive/uploads/s3.")
	}
	if !in.Has("upload_id") {
		in.Set("upload_id", in.Get("dzuuid"))
	}
	uploadID := in.Text("upload_id")
	errs := in.Validate(nil, apiwrite.F("upload_id", "required|uuid"))
	if !sent && in.Get("file") == nil {
		errs.Add("file", "The file field is required.")
	} else if !sent {
		errs.Add("file", "The file field must be a file.")
	}
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if apiwrite.Int(in.Get("dztotalfilesize")) > sitearchive.MaxCompressedBytes {
		return nil, fileError(http.StatusUnprocessableEntity, "The archive is larger than 1 GiB.")
	}
	if err := countUpload(c, file.Size); err != nil {
		return nil, err
	}

	path := file.Path
	if in.Has("dztotalchunkcount") && in.Has("dzchunkindex") {
		complete, percentage, err := databaseimport.ReceiveChunk(c, file.Path, file.Name[strings.LastIndexAny(file.Name, `/\`)+1:], uploadID, apiwrite.Int(in.Get("dzchunkindex")), apiwrite.Int(in.Get("dztotalchunkcount")))
		if err != nil {
			return nil, err
		}
		if complete == "" {
			return apiwrite.JSON(http.StatusOK, apiwrite.M("upload_id", uploadID, "done", percentage, "status", true))
		}
		path = complete
	}
	archive, size, err := store.Stage(path, c.P.TeamID, uploadID)
	if err != nil {
		return nil, ArchiveError(err)
	}
	return apiwrite.JSON(http.StatusCreated, apiwrite.M("upload_id", apiwrite.Lower(uploadID), "size", size, "sha", archive.SHA))
}

func fileError(status int, message string) error {
	return apiwrite.Fail(status, apiwrite.M("message", message, "errors", apiwrite.M("file", []string{message})))
}

// countUpload counts the bytes that arrive against the hourly budget of the
// team, in the RateLimiter keys of PHP.
func countUpload(c *apiwrite.Call, size int64) error {
	redis, key := c.Effects.Redis, fmt.Sprintf("%sstatic-archive-upload-bytes:%d", c.Effects.Prefix, c.P.TeamID)
	timer := key + ":timer"
	number := func(key string) int64 {
		value, _ := redis.Get(c.Ctx, key).Int64()
		return value
	}
	if number(key)+size > uploadBytesPerHour {
		left := max(0, number(timer)-c.Now().Unix())
		return fileError(http.StatusTooManyRequests, fmt.Sprintf("This team uploaded more than 5 GiB of archives in the last hour. Try again in %d minutes.", (left+59)/60))
	}
	calls := redis.TxPipeline()
	calls.SetNX(c.Ctx, timer, c.Now().Add(time.Hour).Unix(), time.Hour)
	calls.SetNX(c.Ctx, key, 0, time.Hour)
	calls.IncrBy(c.Ctx, key, size)
	_, err := calls.Exec(c.Ctx)
	return err
}

// Refused gives the message of an archive that StaticSiteArchive does not accept.
func Refused(err error) (message string, ok bool) {
	reason, ok := errors.AsType[*sitearchive.Refused](err)
	if !ok {
		return "", false
	}
	return reason.Message, true
}

// ArchiveSite is StaticSiteArchive::createApplication().
func ArchiveSite(c *apiwrite.Call, in apiwrite.Input, environment *apiwrite.Resource, destination *apiwrite.Record, server *application.Server, domains any) (*apiwrite.Record, error) {
	name, isSPA := in.Get("name"), in.Boolean("is_spa", false)
	if apiwrite.Blank(name) {
		id, err := apiwrite.NewPublicID()
		if err != nil {
			return nil, err
		}
		name = "static-site-" + id
	}
	if err := AuthorizeBuildPlan(c, environment.ID(), "static", "", server.ID); err != nil {
		return nil, err
	}
	app, err := c.Create("application", apiwrite.M(
		"name", name, "description", in.Get("description"), "fqdn", domains, "repository_project_id", 0, "git_repository", "coollabsio/coolify", "git_branch", "main",
		"build_pack", "static", "static_image", "nginx:alpine", "ports_exposes", "80", "custom_nginx_configuration", application.NginxConfiguration(isSPA), "is_archive_source", true,
		"environment_id", environment.ID(), "destination_id", destination.ID(), "destination_type", destination.Model.Class, "health_check_enabled", false,
		"source_id", 0, "source_type", apiwrite.ModelOf("github_app").Class))
	if err != nil {
		return nil, err
	}
	if domains == nil && in.Boolean("autogenerate_domain", true) {
		if err := app.Set("fqdn", server.GenerateURL(app.UUID())); err != nil {
			return nil, err
		}
		if err := c.Save(app); err != nil {
			return nil, err
		}
	}
	if isSPA {
		settings, err := models.Load[models.ApplicationSetting](c.Ctx, "application_id=$1", app.ID())
		if err != nil {
			return nil, err
		}
		if err := models.Update(c.Ctx, settings, apiwrite.M("is_spa", true)); err != nil {
			return nil, err
		}
	}
	return app, c.Refresh(app)
}

// CreateArchive is CreateStaticArchiveApplication for an upload that the caller verified. It does not deploy.
func CreateArchive(c *apiwrite.Call, at Place) (*apiwrite.Record, error) {
	server, err := application.LoadServer(c.Unit, at.Server)
	if err != nil {
		return nil, err
	}
	environment, err := c.Load("environment", "id=$1", at.Environment)
	if err != nil {
		return nil, err
	}
	return ArchiveSite(c, apiwrite.Input{Map: apiwrite.M()}, &apiwrite.Resource{Record: environment}, at.Destination, server, nil)
}
