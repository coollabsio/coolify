package apiwriteservices

import (
	"encoding/base64"
	"errors"
	"log"
	"os"
	"slices"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/composestore"
	"app/internal/remote"
)

func rejected(message string) error { return apiwrite.InvalidField("docker_compose_raw", message) }

// decodeCompose reads the base64 field and rejects a file that could inject commands.
func decodeCompose(value any) (string, error) {
	const notEncoded = "The docker_compose_raw should be base64 encoded."
	text, ok := value.(string)
	if !ok {
		return "", rejected(notEncoded)
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(text)
	if err != nil || base64.StdEncoding.EncodeToString(raw) != text || !utf8.Valid(raw) {
		return "", rejected(notEncoded)
	}
	return string(raw), validate(string(raw))
}

func validate(source string) error {
	err := compose.Validate(source)
	var refused *compose.Error
	if errors.As(err, &refused) {
		return rejected(refused.Error())
	}
	return err
}

// ensureAccepted is ensureDockerComposeAccepted(): Docker Compose on the server
// reads the parsed file. A server that cannot answer does not block the save.
func ensureAccepted(c *apiwrite.Call, service *apiwrite.Record) error {
	server, err := remote.LoadServer(c.Ctx, c.Tx, apiwrite.Int(service.Raw("server_id")))
	if errors.Is(err, remote.ErrServerNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if !functional(server) {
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
	return &composeRejected{"Docker Compose rejected the file, so Coolify did not save it.\n" + failed.Message}
}

// composeRejected is ComposeRejectedException.
type composeRejected struct{ message string }

func (e *composeRejected) Error() string { return e.message }

// rejection rolls the rows back and gives the 422 for a composeRejected. PHP
// clears the search cache before the rollback.
func rejection(c *apiwrite.Call, err error) (*apiwrite.Response, error) {
	var refused *composeRejected
	if !errors.As(err, &refused) {
		return nil, err
	}
	if err := c.Restart(); err != nil {
		return nil, err
	}
	c.ClearSearchCache(c.P.TeamID)
	errs := apiwrite.NewErrors()
	errs.Add("docker_compose_raw", refused.message)
	return apiwrite.JSON(422, apiwrite.M("message", "Validation failed.", "errors", errs))
}

// functional is isFunctional(): it also removes the SSH socket of a server that
// is not functional.
func functional(server *remote.Server) bool {
	if server.Settings.Reachable && server.Settings.Usable && !server.Settings.ForceDisabled && !server.HasPlaceholderIP() {
		return true
	}
	if os.Remove(remote.MuxSocket(server)) == nil {
		log.Printf("removed the SSH socket of server %d, which is not functional", server.ID)
	}
	return false
}
