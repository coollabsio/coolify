package loadcompose

import (
	"context"

	"app/internal/apiwrite"
)

// CheckoutCommand is Application::serverCheckoutCommand(): it clones the repository of an application on a server without
// a checkout, with the credentials of a deployment. The commit is git_commit_sha.
func CheckoutCommand(ctx context.Context, d *Deps, app *apiwrite.Record, id, directory string, shallow, submodules bool) (string, error) {
	r, err := newRepository(ctx, d, app, id)
	if err != nil {
		return "", err
	}
	return r.clone(directory, shallow, submodules, true), nil
}
