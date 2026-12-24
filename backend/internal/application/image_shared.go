package application

import "app/internal/apiwrite"

// SharedImage gives the message of sharedImageNameMessage() when another application of the team builds the same Docker
// image, "" when none does. A deployment has no user, so the message does not name the other application.
func SharedImage(u *apiwrite.Unit, app *apiwrite.Record, team int64) (string, error) {
	if !pushesImage(app) {
		return "", nil
	}
	image := app.Text("docker_registry_image_name")
	applications, err := u.List("application", "ctid", inTeam+" AND id<>$2", team, app.ID())
	if err != nil {
		return "", err
	}
	for _, other := range applications {
		if pushesImage(other) && registryRepository(other.Text("docker_registry_image_name")) == registryRepository(image) {
			return sharedImageMessage("Another application of this team", image), nil
		}
	}
	return "", nil
}

func sharedImageMessage(owner, image string) string {
	return owner + " also builds the Docker image " + image + ". " +
		"Coolify tags each build with the commit SHA (latest for a Dockerfile set in Coolify, pr-<id>-<commit> for previews) and pushes the Docker image tag only in addition. " +
		"A different Docker image tag does not keep the images apart, so one application can run the image of the other. " +
		"Set a different Docker image name for each application in the General settings, for example " + image + "-staging."
}
