package services

import (
	"errors"
	"log"
	"os"
	"slices"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/composestore"
	"app/internal/remote"
)

// EnsureAccepted is ensureDockerComposeAccepted() for a page.
func EnsureAccepted(c *apiwrite.Call, service *apiwrite.Record) error {
	return CheckAccepted(c, service)
}

// Rejected gives the message of Docker Compose that refused a file in EnsureAccepted.
func Rejected(err error) (string, bool) {
	var refused *ComposeRejected
	if errors.As(err, &refused) {
		return refused.Message, true
	}
	return "", false
}

// CheckAccepted is ensureDockerComposeAccepted(): Docker Compose on the server
// reads the parsed file. A server that cannot answer does not block the save.
func CheckAccepted(c *apiwrite.Call, service *apiwrite.Record) error {
	server, err := remote.LoadServer(c.Ctx, c.Tx, apiwrite.Int(service.Raw("server_id")))
	if errors.Is(err, remote.ErrServerNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if !ServerFunctional(server) {
		return nil
	}
	text, err := compose.FileForCheck(service.Text("docker_compose"))
	if err != nil {
		return nil // PHP ignores every error without an exit code.
	}
	command := "docker compose --project-directory " + remote.Quote(composestore.Workdir(service)) + " -f - config --no-interpolate --no-path-resolution -q"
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
