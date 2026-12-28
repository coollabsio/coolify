package deployqueue

import (
	"net/http"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/models"
)

// MissingImage is the refusal of Queue when another server must pull the image, but the application has no Docker image
// name to push it to. The API replies with a 422. Docs is the page of the documentation.
type MissingImage struct{ Message, Docs string }

func (e *MissingImage) Error() string { return e.Message }

func (e *MissingImage) Unwrap() error {
	return apiwrite.FailMessage(http.StatusUnprocessableEntity, e.Message)
}

const serverDocs = "https://coolify.io/docs/knowledge-base/server/"

// missingImage finds a deployment on server that cannot work without a Docker image name. A restart and a rollback also
// pull the image. An application without a usable build server can still build on its own server.
func missingImage(u *apiwrite.Unit, app *models.Application, server, pullRequest int64) (*MissingImage, error) {
	if phpvalue.OrEmpty(app.DockerRegistryImageName) != "" {
		return nil, nil
	}
	builders, err := BuildServers(u, app, server)
	if err != nil {
		return nil, err
	}
	if len(builders) > 0 {
		return &MissingImage{"To use a build server, you must first set a Docker image.", serverDocs + "build-server"}, nil
	}
	// Previews run only on the main server, and Compose applications cannot have more servers.
	if pullRequest != 0 || app.BuildPack == "dockercompose" {
		return nil, nil
	}
	several, err := models.Exists[models.Server](u.Ctx, "deleted_at IS NULL AND id IN (SELECT server_id FROM additional_destinations WHERE application_id=$1)", app.ID)
	if err != nil || !several {
		return nil, err
	}
	return &MissingImage{"Before deploying to multiple servers, you must first set a Docker image in the General tab.", serverDocs + "multiple-servers"}, nil
}
