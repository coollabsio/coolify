package clusterapplications

import (
	"errors"
	"net/http"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/noderestore"
	"app/models"
)

// UploadImport is POST /cluster-databases/{uuid}/imports/uploads.
func UploadImport(c *apiwrite.Call) (*apiwrite.Response, error) {
	workload, err := find(c, clusternode.Write)
	if err != nil {
		return nil, err
	}
	in, files, done, err := c.Form("")
	if err != nil {
		return nil, err
	}
	defer done()
	errs := in.Validate(nil, apiwrite.F("upload_id", "required|uuid"))
	_, sent := files["file"]
	if !sent && in.Get("file") == nil {
		errs.Add("file", "The file field is required.")
	} else if !sent {
		errs.Add("file", "The file field must be a file.")
	}
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	uploadID := in.Text("upload_id")
	if in.Filled("dzuuid") && in.Text("dzuuid") != uploadID {
		uploadErrs := apiwrite.NewErrors()
		uploadErrs.Add("dzuuid", "dzuuid must be the upload_id.")
		return nil, apiwrite.Invalid(uploadErrs)
	}
	result, err := noderestore.ReceiveUpload(c, workload, uploadID, c.P.UserID, in, files)
	if err != nil {
		status := http.StatusUnprocessableEntity
		message := err.Error()
		var refusal *noderestore.Error
		if errors.As(err, &refusal) {
			message = refusal.Message
			if refusal.Status >= 400 && refusal.Status < 600 {
				status = refusal.Status
			}
		} else {
			return nil, err
		}
		return nil, apiwrite.FailMessage(status, message)
	}
	if !result.Done {
		return apiwrite.JSON(http.StatusOK, apiwrite.M("upload_id", uploadID, "done", result.Percentage, "status", true))
	}
	upload := result.Upload
	if upload == nil {
		return nil, errors.New("the staged upload is missing")
	}
	return apiwrite.JSON(http.StatusCreated, apiwrite.M(
		"upload_id", uploadID, "filename", upload.Filename, "size", upload.Size, "compression", upload.Compression, "format", upload.Format,
	))
}

// CreateImport is POST /cluster-databases/{uuid}/imports.
func CreateImport(c *apiwrite.Call) (*apiwrite.Response, error) {
	workload, err := find(c, clusternode.Write)
	if err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	allowed := []string{"source", "upload_id", "s3_storage_uuid", "path", "dump_all"}
	errs := in.Validate(nil,
		apiwrite.F("source", "required|in:upload,s3"),
		apiwrite.F("upload_id", "required_if:source,upload|prohibited_unless:source,upload|uuid"),
		apiwrite.F("s3_storage_uuid", "required_if:source,s3|prohibited_unless:source,s3|string"),
		apiwrite.F("path", "required_if:source,s3|prohibited_unless:source,s3|string|max:1024"),
		apiwrite.F("dump_all", "sometimes|boolean"),
	).Extra(in, allowed...)
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if !c.P.HasAbility("deploy") {
		return nil, apiwrite.FailMessage(http.StatusForbidden, "Missing required permissions: deploy. An import runs the restore command in the database container, so it needs a token with the deploy permission.")
	}
	source := noderestore.Source{Type: in.Text("source"), DumpAll: in.Boolean("dump_all", false)}
	if source.Type == "upload" {
		source.UploadID = in.Text("upload_id")
	} else {
		storage, err := models.FirstOwned[models.S3Storage](c.Ctx, workload.TeamID, "", "uuid=$2", in.Text("s3_storage_uuid"))
		if err != nil {
			return nil, err
		}
		if storage == nil {
			return nil, apiwrite.FailMessage(http.StatusNotFound, "S3 storage not found.")
		}
		source.S3StorageID = storage.ID
		source.Path = in.Text("path")
	}
	importID, err := noderestore.QueueImport(c.Unit, workload, source, c.P.UserID, c.P.CanUseTeamCredentials())
	if err != nil {
		var refusal *noderestore.Error
		if errors.As(err, &refusal) {
			status := refusal.Status
			if status < 400 || status >= 600 {
				status = http.StatusBadRequest
			}
			return nil, apiwrite.FailMessage(status, refusal.Message)
		}
		return nil, err
	}
	if err := c.Audit("api.database.import_started", apiwrite.M(
		"team_id", workload.TeamID, "database_uuid", workload.UUID, "database_name", workload.Name,
		"source", source.Type, "import_id", importID,
	)); err != nil {
		return nil, err
	}
	url := "/api/v1/cluster-databases/" + workload.UUID + "/imports/" + importID
	return &apiwrite.Response{
		Status: http.StatusAccepted,
		Header: http.Header{"Location": {url}},
		Body:   apiwrite.M("id", importID, "status", "queued", "message", "Database import queued.", "status_url", url),
	}, nil
}

// ShowImport is GET /cluster-databases/{uuid}/imports/{import_id}.
func ShowImport(c *apiwrite.Call) (*apiwrite.Response, error) {
	workload, err := find(c, clusternode.Read)
	if err != nil {
		return nil, err
	}
	cache, err := c.Cache()
	if err != nil {
		return nil, err
	}
	state, err := noderestore.ReadImportState(c.Ctx, cache, workload.ID)
	if err != nil {
		return nil, err
	}
	if !state.Exists || state.ImportID != c.Param("import_id") {
		return nil, apiwrite.FailMessage(http.StatusNotFound, "Database import not found.")
	}
	canUpdate, err := clusternode.AllowsWorkload(c.Ctx, c.P, clusternode.Write, workload.ID)
	if err != nil {
		return nil, err
	}
	var failure any
	if canUpdate {
		failure = state.Error
	}
	var status, source, updatedAt any = nil, nil, nil
	if state.State != "" {
		status = state.State
	}
	if state.Source != "" {
		source = state.Source
	}
	if state.UpdatedAt != "" {
		updatedAt = state.UpdatedAt
	}
	return apiwrite.JSON(http.StatusOK, apiwrite.M(
		"id", state.ImportID, "status", status, "source", source,
		"bytes_done", state.BytesDone, "bytes_total", state.BytesTotal, "error", failure, "updated_at", updatedAt,
	))
}
