package clusterapps

import (
	"errors"
	"net/http"

	"app/handlers/web/resources"
	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/noderestore"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

// importing runs fn for a database that can import files.
func importing(fn func(*page) (*webauth.Response, error)) webauth.Handler {
	return opened(func(p *page) (*webauth.Response, error) {
		if err := p.need(clusternode.Write); err != nil {
			return nil, err
		}
		if !noderestore.Supports(p.workload) {
			return nil, webauth.NotFound
		}
		return fn(p)
	})
}

// UploadedImport is the end of an upload in the browser. The parts of the file go to UploadImport.
var UploadedImport = importing(func(p *page) (*webauth.Response, error) {
	staged, err := noderestore.StagedUpload(p.workload, nil)
	if err != nil {
		return nil, err
	}
	if staged == nil {
		return resources.Error(p.Context, "The uploaded file does not exist. Upload it again.")
	}
	return resources.Toasts(p.Context, inertia.P())
})

var DiscardImport = importing(func(p *page) (*webauth.Response, error) {
	cache, err := p.unit.Cache()
	if err != nil {
		return nil, err
	}
	active, err := noderestore.ImportActive(p.unit.Ctx, cache, p.workload.ID)
	if err == nil && !active {
		err = noderestore.DiscardUploads(p.workload, "")
	}
	if err != nil {
		return nil, err
	}
	return resources.Toasts(p.Context, inertia.P())
})

func fileFound(c *webauth.Context, text string, bytes int64) (*webauth.Response, error) {
	size := phpvalue.FormatBytes(float64(bytes))
	return resources.Toasts(c, inertia.P("size", size), resources.Toast{Type: "success", Title: "Success", Text: text + " Size: " + size})
}

// notImportable answers with the reason why a file cannot be imported.
func notImportable(c *webauth.Context, err error) (*webauth.Response, error) {
	if text, ok := told(err); ok {
		return resources.Error(c, phpvalue.EscapeHTML(text))
	}
	return nil, err
}

// CheckImportStorage asks the storage outside the transaction that checks the request.
func CheckImportStorage(c *webauth.Context) (*webauth.Response, error) {
	var storage *models.S3Storage
	var key string
	_, err := importing(func(p *page) (_ *webauth.Response, err error) {
		in := p.Form()
		if errs := in.Validate(nil, apiwrite.F("s3StorageId", "nullable|integer"), apiwrite.F("s3Path", "nullable|string")); errs.Any() {
			return nil, webauth.Errors(errs)
		}
		storage, key, err = noderestore.S3Key(p.unit.Ctx, p.workload, apiwrite.Int(in.Get("s3StorageId")), in.Text("s3Path"), p.teamWide())
		return nil, err
	})(c)
	if err != nil {
		return notImportable(c, err)
	}
	size, err := noderestore.S3FileSize(c, c.Acting(), storage, key)
	if err != nil {
		return notImportable(c, err)
	}
	return fileFound(c, "File found in the storage.", size)
}

// CheckImportServerFile asks the server outside the transaction that checks the request.
func CheckImportServerFile(c *webauth.Context) (*webauth.Response, error) {
	var loaded *page
	_, err := importing(func(p *page) (*webauth.Response, error) {
		loaded = p
		return nil, nil
	})(c)
	if err != nil {
		return nil, err
	}
	_, size, err := noderestore.InspectHostFile(c, c.Acting(), clusternode.Link(), loaded.workload, c.Form().Text("serverPath"), loaded.teamWide())
	if err != nil {
		return notImportable(c, err)
	}
	return fileFound(c, "File found on the server.", size)
}

func StartImport(c *webauth.Context) (*webauth.Response, error) {
	var loaded *page
	source := noderestore.Source{}
	_, err := importing(func(p *page) (*webauth.Response, error) {
		loaded = p
		in := p.Form()
		if errs := in.Validate(nil, apiwrite.F("source", "required|in:upload,s3,server"), apiwrite.F("dumpAll", "required|boolean"),
			apiwrite.F("s3StorageId", "nullable|integer"), apiwrite.F("s3Path", "nullable|string"), apiwrite.F("serverPath", "nullable|string")); errs.Any() {
			return nil, webauth.Errors(errs)
		}
		source.Type, source.DumpAll = in.Text("source"), in.Boolean("dumpAll", false)
		switch source.Type {
		case "s3":
			source.S3StorageID, source.Path = apiwrite.Int(in.Get("s3StorageId")), in.Text("s3Path")
		case "server":
			source.Path = in.Text("serverPath")
		}
		return nil, p.EnsurePassword(p.Input.String("password"))
	})(c)
	if err != nil {
		return nil, err
	}
	if source.Type == "server" {
		_, _, err = noderestore.InspectHostFile(c, c.Acting(), clusternode.Link(), loaded.workload, source.Path, loaded.teamWide())
	}
	if err == nil {
		_, err = importing(func(p *page) (*webauth.Response, error) { return nil, p.queueImport(source) })(c)
	}
	if text, ok := told(err); ok {
		return webshell.AnswerToast(c, webshell.Toast("error", text))
	}
	if err != nil {
		return nil, err
	}
	return webshell.AnswerToast(c, webshell.Toast("success", "Import queued."))
}

func (p *page) queueImport(source noderestore.Source) error {
	if source.Type == "upload" {
		staged, err := noderestore.StagedUpload(p.workload, nil)
		if err != nil {
			return err
		}
		if staged != nil {
			source.UploadID = staged.UploadID
		}
	}
	id, err := noderestore.QueueImport(p.unit, p.workload, source, p.User.ID, p.teamWide())
	if err != nil {
		return err
	}
	return p.unit.Audit("ui.database.import_started", apiwrite.M("team_id", p.workload.TeamID, "database_uuid", p.workload.UUID,
		"database_name", p.workload.Name, "source", source.Type, "import_id", id))
}

// UploadImport receives a file, or a part of it, from the browser.
func UploadImport(c *webauth.Context) (*webauth.Response, error) {
	refuse := func(status int, text string) (*webauth.Response, error) {
		return c.JSON(status, inertia.P("error", text))
	}
	response, err := within(c, c.Params["workloadUuid"], func(p *page) (*webauth.Response, error) {
		if err := p.need(clusternode.Write); err != nil {
			return nil, err
		}
		if !p.isDatabase() {
			return refuse(http.StatusNotFound, "Database not found.")
		}
		files := map[string]apiwrite.File{}
		if file, ok := c.Files["file"]; ok {
			files["file"] = apiwrite.File{Path: file.Path, Size: file.Size, Name: file.Name}
		}
		in := c.Form()
		call := &apiwrite.Call{Unit: p.unit, R: c.R, P: access.Principal{UserID: c.User.ID, TeamID: p.workload.TeamID}}
		result, err := noderestore.ReceiveUpload(call, p.workload, in.Text("dzuuid"), c.User.ID, in, files)
		if err != nil {
			return nil, err
		}
		if !result.Done {
			return c.JSON(http.StatusOK, inertia.P("done", result.Percentage, "status", true))
		}
		return c.JSON(http.StatusOK, inertia.P("upload_id", result.Upload.UploadID, "filename", result.Upload.Filename, "size", result.Upload.Size))
	})
	if refusal, ok := errors.AsType[*noderestore.Error](err); ok {
		status := refusal.Status
		if status < 400 || status > 599 {
			status = http.StatusUnprocessableEntity
		}
		return refuse(status, refusal.Message)
	}
	return response, err
}
