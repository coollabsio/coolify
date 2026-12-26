package apiwriteapps

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose"
	"app/internal/databaseimport"
	"app/internal/sitearchive"
)

const (
	uploadBytesPerHour = 5 << 30
	inspectionTime     = 10 * time.Minute
)

// refused is the 422 for an archive that StaticSiteArchive does not accept.
func refused(err error) error {
	if reason, ok := errors.AsType[*sitearchive.Refused](err); ok {
		return apiwrite.Fail(http.StatusUnprocessableEntity, apiwrite.M("message", reason.Message, "errors", apiwrite.M(reason.Field, []string{reason.Message})))
	}
	return err
}

// authorizeUpload allows an upload for an archive site, or for a new application.
func authorizeUpload(c *apiwrite.Call, in apiwrite.Input) error {
	if !in.Filled("application_uuid") {
		return c.AuthorizeTeam("write", "")
	}
	app, err := c.Find("application", in.Text("application_uuid"))
	if err != nil {
		return err
	}
	if !apiwrite.Bool(app.Get("is_archive_source")) {
		return apiwrite.NotFound("Application")
	}
	return authorizeArchive(c, app)
}

func authorizeArchive(c *apiwrite.Call, app *apiwrite.Resource) error {
	if err := c.Authorize("update", app); err != nil {
		return err
	}
	return c.Authorize("deploy", app)
}

// UploadArchive is upload(). It receives an archive, or one chunk of it.
func UploadArchive(c *apiwrite.Call) (*apiwrite.Response, error) {
	store := sitearchive.New(c.Unit)
	directory, err := store.Temporary()
	if err != nil {
		return nil, err
	}
	in, files, done, err := c.Form(directory)
	if err != nil {
		return nil, err
	}
	defer done()
	if err := authorizeUpload(c, in); err != nil {
		return nil, err
	}
	file, sent := files["file"]
	return ReceiveArchive(c, in, file, sent)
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
		return nil, refused(err)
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

// PrepareArchiveUpload is prepareS3Upload().
func PrepareArchiveUpload(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	if errs := in.Validate(apiwrite.APIMessages(nil), apiwrite.F("application_uuid", "nullable|string")); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if err := authorizeUpload(c, in); err != nil {
		return nil, err
	}
	upload, err := sitearchive.New(c.Unit).PrepareS3(c.P.TeamID)
	if err != nil {
		return nil, refused(err)
	}
	return apiwrite.JSON(http.StatusCreated, apiwrite.M("upload_id", upload.UploadID, "url", upload.URL, "headers", []any{}, "expires_at", upload.Expires.Format("2006-01-02T15:04:05-07:00")))
}

var archiveFields = []string{"project_uuid", "server_uuid", "environment_name", "environment_uuid", "destination_uuid", "name", "description", "domains", "autogenerate_domain", "force_domain_override", "is_spa", "upload_id"}

// CreateArchiveSite is create(). With an upload it deploys the site at once.
func CreateArchiveSite(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	f := apiwrite.F
	errs := in.Validate(apiwrite.APIMessages(apiwrite.MessagesOf("combinedMessages()")),
		f("project_uuid", "string|required"),
		f("server_uuid", "string|required"),
		f("environment_name", "string|nullable"),
		f("environment_uuid", "string|nullable"),
		f("destination_uuid", "string|nullable"),
		f("name", apiwrite.RulesOf("nameRules(required: false, nullable: false)")),
		f("description", apiwrite.RulesOf("descriptionRules()")),
		f("domains", "string|nullable"),
		f("autogenerate_domain", "boolean"),
		f("force_domain_override", "boolean"),
		f("is_spa", "boolean"),
		f("upload_id", "uuid|nullable"),
	).Extra(in, archiveFields...)
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if apiwrite.Blank(in.Get("environment_uuid")) && apiwrite.Blank(in.Get("environment_name")) {
		return nil, apiwrite.FailMessage(http.StatusUnprocessableEntity, "You need to provide at least one of environment_name or environment_uuid.")
	}
	deploys := in.Filled("upload_id")
	if deploys && !c.P.HasAbility("deploy") {
		return nil, apiwrite.FailMessage(http.StatusForbidden, missingDeploy+". Deploying the archive needs a token with the deploy permission. Create the application without upload_id to only create it.")
	}

	r := &creation{c: c, in: in}
	if err := r.findArchivePlace(); err != nil {
		return nil, err
	}
	domains, err := r.archiveDomains()
	if err != nil {
		return nil, err
	}
	store, uploadID := sitearchive.New(c.Unit), in.Text("upload_id")
	if deploys {
		c.SlowReply(inspectionTime)
		if found, err := store.HasStaged(c.P.TeamID, uploadID); err != nil {
			return nil, err
		} else if !found {
			return nil, errNoUpload()
		}
		if err := store.Verify(c.P.TeamID, uploadID); err != nil {
			return nil, refused(err)
		}
	}
	app, err := r.saveArchiveSite(domains)
	if err != nil {
		return nil, err
	}
	reply := apiwrite.M()
	if deploys {
		// The site stays when its deployment fails.
		if err := c.Commit(); err != nil {
			return nil, err
		}
		environment := r.environment
		if err := c.Authorize("deploy", &apiwrite.Resource{Record: app, Project: environment.Project, Environment: environment.UUID()}); err != nil {
			return nil, err
		}
		_, result, err := store.Publish(app, c.P.TeamID, uploadID)
		if reason, ok := errors.AsType[*sitearchive.Refused](err); ok {
			return nil, apiwrite.Fail(http.StatusUnprocessableEntity, apiwrite.M("message", reason.Message, "uuid", app.UUID()))
		}
		if err != nil {
			return nil, err
		}
		if result.UUID != "" {
			reply.Set("deployment_uuid", result.UUID)
		} else {
			reply.Set("message", messageOf(result.Message))
		}
	}
	if err := audit(c, "created", app, "application_type", "archive", "build_pack", app.Get("build_pack"), "instant_deploy", deploys); err != nil {
		return nil, err
	}
	// serializeApiResponse() sorts the keys and puts the uuid first.
	body := apiwrite.M("uuid", app.UUID())
	if id := reply.Get("deployment_uuid"); id != nil {
		body.Set("deployment_uuid", id)
	}
	body.Set("domains", app.Get("fqdn"))
	body.Set("link", linkOf(c, r.environment.Project, r.environment.UUID(), app.UUID()))
	if message := reply.Get("message"); message != nil {
		body.Set("message", message)
	}
	return apiwrite.JSON(http.StatusCreated, body)
}

func messageOf(message string) string {
	if message == "" {
		return "The deployment could not be queued."
	}
	return message
}

func errNoUpload() error {
	return apiwrite.FailMessage(http.StatusNotFound, "Upload not found. Upload the archive again.")
}

func linkOf(c *apiwrite.Call, project, environment, app string) string {
	return c.URL("/project/" + project + "/environment/" + environment + "/application/" + app)
}

func (r *creation) findArchivePlace() (err error) {
	if r.environment, err = findEnvironment(r.c, r.in); err != nil {
		return err
	}
	server, err := r.c.Find("server", r.in.Text("server_uuid"))
	if err != nil {
		return err
	}
	if err := r.c.Authorize("placeResource", server); err != nil {
		return err
	}
	destinations, err := r.findDestinations(server.ID())
	if err != nil {
		return err
	}
	if r.in.Filled("destination_uuid") {
		return r.pickDestination(destinations, wrongDestination)
	}
	if len(destinations) > 1 {
		return errSeveralDestinations()
	}
	r.destination = destinations[0]
	return nil
}

// archiveDomains checks the domains of the request. They are nil without one.
func (r *creation) archiveDomains() (any, error) {
	if !r.in.Filled("domains") {
		return nil, nil
	}
	domains := compose.NormalizeDomains(r.in.Text("domains"))
	if domains == nil {
		return nil, errors.New("PHP cannot check empty domains")
	}
	if errs := compose.DomainErrors(*domains); len(errs) > 0 {
		return nil, apiwrite.Fail(http.StatusUnprocessableEntity, apiwrite.M("message", "Validation failed.", "errors", errs))
	}
	return *domains, checkConflicts(r.c, compose.DomainList(domains), "", r.in.Boolean("force_domain_override", false))
}

// saveArchiveSite is StaticSiteArchive::createApplication() with its DNS records.
func (r *creation) saveArchiveSite(domains any) (*apiwrite.Record, error) {
	app, err := r.createArchiveSite(domains)
	if err != nil {
		return nil, err
	}
	if _, err := dnsOf(r.c, app).QueueAutomatic(nil); err != nil {
		return nil, err
	}
	return app, application.MarkConfigurationApplied(r.c.Unit, app)
}

// createArchiveSite is StaticSiteArchive::createApplication().
func (r *creation) createArchiveSite(domains any) (*apiwrite.Record, error) {
	c, in := r.c, r.in
	name, isSPA := in.Get("name"), in.Boolean("is_spa", false)
	if apiwrite.Blank(name) {
		id, err := apiwrite.NewPublicID()
		if err != nil {
			return nil, err
		}
		name = "static-site-" + id
	}
	if err := authorizeBuildPlan(c, r.environment.ID(), "static", "", r.server.ID); err != nil {
		return nil, err
	}
	app, err := c.Create("application", apiwrite.M(
		"name", name, "description", in.Get("description"), "fqdn", domains, "repository_project_id", 0, "git_repository", "coollabsio/coolify", "git_branch", "main",
		"build_pack", "static", "static_image", "nginx:alpine", "ports_exposes", "80", "custom_nginx_configuration", application.NginxConfiguration(isSPA), "is_archive_source", true,
		"environment_id", r.environment.ID(), "destination_id", r.destination.ID(), "destination_type", r.destination.Model.Class, "health_check_enabled", false,
		"source_id", 0, "source_type", apiwrite.ModelOf("github_app").Class))
	if err != nil {
		return nil, err
	}
	if domains == nil && in.Boolean("autogenerate_domain", true) {
		if err := app.Set("fqdn", r.server.GenerateURL(app.UUID())); err != nil {
			return nil, err
		}
		if err := c.Save(app); err != nil {
			return nil, err
		}
	}
	if isSPA {
		settings, err := c.Load("application_setting", "application_id=$1", app.ID())
		if err != nil {
			return nil, err
		}
		if err := saveSetting(c, settings, "is_spa", true); err != nil {
			return nil, err
		}
	}
	return app, c.Refresh(app)
}

// DeployArchive is deploy().
func DeployArchive(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	if errs := in.Validate(apiwrite.APIMessages(nil), apiwrite.F("upload_id", "uuid|required")).Extra(in, "upload_id"); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if !c.P.HasAbility("deploy") {
		return nil, apiwrite.FailMessage(http.StatusForbidden, missingDeploy+". Uploading a site archive deploys it.")
	}
	app, err := c.Find("application", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if err := authorizeArchive(c, app); err != nil {
		return nil, err
	}
	if !apiwrite.Bool(app.Get("is_archive_source")) {
		return nil, apiwrite.FailMessage(http.StatusUnprocessableEntity, "The application is not deployed from an uploaded archive.")
	}
	store, uploadID := sitearchive.New(c.Unit), in.Text("upload_id")
	if found, err := store.HasStaged(c.P.TeamID, uploadID); err != nil {
		return nil, err
	} else if !found {
		return nil, errNoUpload()
	}
	c.SlowReply(inspectionTime)
	sha, result, err := store.Publish(app.Record, c.P.TeamID, uploadID)
	if reason, ok := errors.AsType[*sitearchive.Refused](err); ok {
		return nil, apiwrite.FailMessage(http.StatusUnprocessableEntity, reason.Message)
	}
	if err != nil {
		return nil, err
	}
	if result.UUID == "" {
		return nil, apiwrite.Fail(http.StatusTooManyRequests, apiwrite.M("message", messageOf(result.Message), "sha", sha))
	}
	if err := audit(c, "deployed", app.Record, "deployment_uuid", result.UUID, "site_version", sha); err != nil {
		return nil, err
	}
	return apiwrite.JSON(http.StatusCreated, apiwrite.M("deployment_uuid", result.UUID, "sha", sha, "domains", app.Get("fqdn"), "link", linkOf(c, app.Project, app.Environment, app.UUID())))
}
