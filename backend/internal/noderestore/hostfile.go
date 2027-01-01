package noderestore

import (
	"context"
	"errors"
	"math"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/databaseimport"
	"app/internal/nodelink"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

const hostFileHeadBytes = 1 << 20

// checkHostPath allows only users with write access on the whole team, because the path can name any file on the server.
func checkHostPath(file string, mayUseTeamCredentials bool) error {
	if !mayUseTeamCredentials {
		return fail(http.StatusForbidden, "Only users with write access on the whole team can import a file from the server.")
	}
	if len(file) < 2 || len(file) > 4096 || !path.IsAbs(file) || path.Clean(file) != file || strings.ContainsRune(file, 0) {
		return fail(http.StatusUnprocessableEntity, "Enter the absolute path of a file on the server, such as /root/backup.sql.gz.")
	}
	return nil
}

// InspectHostFile checks a file on the server of the database and returns its size. Sentinel sends only the first MiB. Do not call it
// in a transaction, because it waits for the server.
func InspectHostFile(ctx context.Context, s *apiwrite.Service, link nodelink.Link, w *models.NodeWorkload, file string, mayUseTeamCredentials bool) (FileInfo, int64, error) {
	if err := checkHostPath(file, mayUseTeamCredentials); err != nil {
		return FileInfo{}, 0, err
	}
	node, err := NodeImport(s.Context(ctx), w)
	if err != nil {
		return FileInfo{}, 0, err
	}
	if err := ensureCapability(node, HostFileCapability); err != nil {
		return FileInfo{}, 0, err
	}
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	result, err := nodelink.Send(callCtx, link, node.UUID, &controlv1.Command{
		CommandType: protocol.CapabilityDatabaseImportHostFile,
		Payload:     &controlv1.Command_DatabaseImportInspect{DatabaseImportInspect: &controlv1.DatabaseImportInspectRequest{Path: file}},
	})
	if failure, ok := errors.AsType[*nodelink.Failure](err); ok {
		return FileInfo{}, 0, fail(http.StatusUnprocessableEntity, "%s", Redact(failure.Message))
	}
	if err != nil {
		if ctx.Err() != nil {
			return FileInfo{}, 0, ctx.Err()
		}
		return FileInfo{}, 0, fail(http.StatusBadGateway, "Coolify cannot reach the server.")
	}
	answer := result.GetDatabaseImportInspect()
	if answer == nil || len(answer.GetHead()) == 0 || len(answer.GetHead()) > hostFileHeadBytes || answer.GetSizeBytes() == 0 || answer.GetSizeBytes() > math.MaxInt64 {
		return FileInfo{}, 0, fail(http.StatusBadGateway, "Sentinel returned an invalid answer for the file. Try again.")
	}
	directory, err := databaseimport.MakeFolder("upload/imports", strconv.FormatInt(w.TeamID, 10), w.UUID, "host-"+randomHex(6))
	if err != nil {
		return FileInfo{}, 0, err
	}
	defer os.RemoveAll(directory)
	prefix := filepath.Join(directory, "prefix")
	if err := os.WriteFile(prefix, answer.GetHead(), 0o600); err != nil {
		return FileInfo{}, 0, err
	}
	info, err := Inspect(w, prefix)
	return info, int64(answer.GetSizeBytes()), err
}
