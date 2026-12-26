package deployments

import (
	"net/http"
	"os"
	"path/filepath"

	"app/handlers/web/resourcepage"
	"app/internal/apiwrite"
	"app/internal/createapplication"
	"app/internal/databaseimport"
	"app/internal/inertia"
	"app/internal/sitearchive"
	"app/internal/webauth"
	"app/internal/webplace"
)

// UploadArchive is UploadController::uploadStaticArchive(): a file for an archive site, or for a new application of the
// current team.
var UploadArchive = resourcepage.InUnit(uploadArchive)

func uploadArchive(c *webauth.Context, u *apiwrite.Unit) (*webauth.Response, error) {
	in := c.Form()
	team, found, err := uploadTeam(c, u, in)
	if err != nil {
		return nil, err
	}
	if !found {
		return c.JSON(http.StatusNotFound, inertia.P("message", "Application not found."))
	}
	call := &apiwrite.Call{Unit: u, R: c.R, P: *u.Principal()}
	call.P.TeamID = team
	sent, ok := c.Files["file"]
	file := apiwrite.File{Path: sent.Path, Size: sent.Size, Name: sent.Name}
	if ok {
		directory, err := sitearchive.New(u).Temporary()
		if err != nil {
			return nil, err
		}
		id, err := apiwrite.NewPublicID()
		if err != nil {
			return nil, err
		}
		file.Path = filepath.Join(directory, id)
		if err := databaseimport.Move(sent.Path, file.Path); err != nil {
			return nil, err
		}
		defer os.Remove(file.Path)
	}
	reply, err := createapplication.ReceiveArchive(call, in, file, ok)
	if refused, known := apiwrite.Failure(err); known {
		reply, err = refused, nil
	}
	if err != nil {
		return nil, err
	}
	return c.JSON(reply.Status, reply.Body)
}

// uploadTeam is the team that the upload counts for. The user can change and deploy the application, or create one.
func uploadTeam(c *webauth.Context, u *apiwrite.Unit, in apiwrite.Input) (team int64, found bool, err error) {
	if !in.Filled("application_uuid") {
		access, err := c.AccessTo(c.Team.ID)
		if err == nil && !access.Allows("write", "", "", "") {
			err = webauth.Forbidden
		}
		return c.Team.ID, true, err
	}
	application, err := webplace.First(u, "application", "id", "uuid=$1 AND is_archive_source", in.Text("application_uuid"))
	if err != nil || application == nil {
		return 0, false, err
	}
	place, err := webplace.Of(c, u, "application", application)
	if err != nil {
		return 0, false, err
	}
	if place == nil {
		return 0, true, webauth.Translated(apiwrite.Denied("You need at least admin or owner permissions to update this application."))
	}
	for _, ability := range []string{"update", "deploy"} {
		if err := place.Authorize(ability); err != nil {
			return 0, true, err
		}
	}
	return place.Team, true, nil
}
