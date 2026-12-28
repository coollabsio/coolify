// Package services creates the services of a Compose file or a template, checks their file with Docker Compose and starts them.
package services

import (
	"errors"
	"log"
	"os"
	"slices"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/composestore"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
)

// Rejected gives the message of Docker Compose that refused a file in EnsureAccepted.
func Rejected(err error) (string, bool) {
	var refused *ComposeRejected
	if errors.As(err, &refused) {
		return refused.Message, true
	}
	return "", false
}

// EnsureAccepted is ensureDockerComposeAccepted(): Docker Compose on the server
// reads the parsed file. A server that cannot answer does not block the save.
func EnsureAccepted(c *apiwrite.Call, service *models.Service) error {
	server, err := remote.LoadServer(c.Ctx, c.Tx, apiwrite.Int(phpvalue.Nullable(service.ServerID)))
	if errors.Is(err, remote.ErrServerNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if !ServerFunctional(server) {
		return nil
	}
	text, err := compose.FileForCheck(phpvalue.OrEmpty(service.DockerCompose))
	if err != nil {
		return nil // PHP ignores every error without an exit code.
	}
	command := "docker compose --project-directory " + remote.Quote(composestore.Workdir(service.UUID)) + " -f - config --no-interpolate --no-path-resolution -q"
	if server.IsNonRoot() {
		command = "sudo " + command
	}
	err = c.Remote.RunWithInput(c.Ctx, server, command, text, remote.Opts{})
	var failed *remote.Error
	if !errors.As(err, &failed) || slices.Contains([]int{0, 124, 255}, failed.Code) {
		return nil
	}
	return &ComposeRejected{"Docker Compose rejected the file, so Coolify did not save it.\n" + failed.Message}
}

// ComposeRejected is ComposeRejectedException.
type ComposeRejected struct{ Message string }

func (e *ComposeRejected) Error() string { return e.Message }

// ServerFunctional is isFunctional(): it also removes the SSH socket of a server that
// is not functional.
func ServerFunctional(server *remote.Server) bool {
	if server.Settings.Reachable && server.Settings.Usable && !server.Settings.ForceDisabled && !server.HasPlaceholderIP() {
		return true
	}
	if os.Remove(remote.MuxSocket(server)) == nil {
		log.Printf("removed the SSH socket of server %d, which is not functional", server.ID)
	}
	return false
}
