package storages

import (
	"context"
	"errors"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/dockerconf"
	"app/internal/remote"
	"app/models"
)

// Deployment is what a running deployment knows about the storages of its application.
type Deployment struct {
	PullRequest int64 // The preview whose copies it uses, 0 for the application.
	// The files that resolve a source with a variable. "" uses the files of the last deployment.
	ComposeFile, ProjectDirectory, EnvFile string
}

// ForDeployment gives the commands for all file storages of an application during a deployment. It reads the
// application again, because the storages use the saved Compose file, and not the one of a pull request. The result
// needs no transaction.
func ForDeployment(u *apiwrite.Unit, application int64, server *remote.Server, in Deployment) (dockerconf.Files, error) {
	app, err := one(u, "application", application)
	if err == nil && app == nil {
		err = errors.New("the application does not exist")
	}
	if err != nil {
		return dockerconf.Files{}, err
	}
	owner := New(u, nil, app, app)
	past, err := owner.history(server.ID)
	if err != nil {
		return dockerconf.Files{}, err
	}
	runner := u.Remote
	return dockerconf.Files{
		Remote: runner, Queue: u.Queue, Crypt: u.Crypt, Server: server, Directories: owner.Directories(), PullRequest: in.PullRequest,
		Bind: func(ctx context.Context, volume *models.LocalFileVolume) (string, bool, error) {
			f := New(nil, volume, app, app)
			if !f.UsesBindSource() {
				return "", false, nil
			}
			source := f.FsPath
			if err := compose.CheckBindSource(source); err != nil {
				return "", true, err
			}
			if strings.Contains(source, "$") {
				path, err := f.resolveBind(ctx, runner, server, past, in)
				return path, true, err
			}
			path, err := dockerconf.BindPath(dockerconf.PreviewStoragePath(Workdir(app), volume, in.PullRequest))
			if err == nil && (path == "/" || !strings.HasPrefix(path, "/")) {
				err = errors.New("Invalid storage path: the bind source must be an absolute path below the root directory.")
			}
			return path, true, err
		},
	}, nil
}
