package clustermovedata

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/databaseimport"
	"app/internal/nodebackup"
	"app/internal/nodelink"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

const (
	volumeImportSeconds = 3 * 3600
	pollSeconds         = 2
)

var (
	cloneName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	tempDir   = regexp.MustCompile(`^/var/tmp/coolify-clone\.[A-Za-z0-9]{10}$`)
)

func randomHex(bytes int) string {
	raw := make([]byte, bytes)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}

func hashFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// DeleteArchives deletes the volume archives of a move that a stopped worker left on the Coolify host.
func DeleteArchives(move *models.ClusterMove) {
	if move == nil {
		return
	}
	matches, _ := filepath.Glob(filepath.Join(databaseimport.StoragePath("upload/imports"), "move-"+move.UUID+"-*.tar.gz"))
	for _, path := range matches {
		_ = os.Remove(path)
	}
}

// CopyVolumes copies each v4 source into its Node volume. It may run two times: a first copy while the
// resource runs, and a second one after it stops. progress receives a line for the move log and may be nil.
func CopyVolumes(ctx context.Context, s *apiwrite.Service, move *models.ClusterMove, server *models.Server, pairs []VolumePair, progress func(string)) error {
	if move == nil || server == nil {
		return errors.New("the move or its v4 server no longer exists")
	}
	remoteServer, err := remote.LoadServer(s.Context(ctx), s.DB, server.ID)
	if err != nil {
		return err
	}
	for _, pair := range pairs {
		volume := pair.Volume
		if volume == nil {
			return errors.New("The cluster volume has no server.")
		}
		node := pair.Node
		if node == nil {
			if volume.NodeID == nil {
				return fmt.Errorf("The cluster volume %s has no server.", volume.Name)
			}
			node, err = models.First[models.Node](s.Context(ctx), "", "id=$1", *volume.NodeID)
			if err != nil {
				return err
			}
		}
		if node == nil {
			return fmt.Errorf("The cluster volume %s has no server.", volume.Name)
		}
		if progress != nil {
			progress("Copying " + pair.Source.Name + " to " + volume.Name + ".")
		}
		if err := copyVolume(ctx, s, move, remoteServer, pair.Source, volume, node); err != nil {
			return err
		}
	}
	return nil
}

func copyVolume(ctx context.Context, s *apiwrite.Service, move *models.ClusterMove, server *remote.Server, source VolumeSource, volume *models.NodeVolume, node *models.Node) error {
	folder, err := databaseimport.MakeFolder("upload/imports")
	if err != nil {
		return err
	}
	archive := filepath.Join(folder, "move-"+move.UUID+"-"+volume.UUID+".tar.gz")
	defer os.Remove(archive)
	directory, err := createCloneDirectory(ctx, s, server, "move-"+move.UUID)
	if err != nil {
		return err
	}
	defer removeCloneDirectory(ctx, s, server, directory)

	mount := remote.Quote(source.Source + ":/source:ro")
	clone := remote.Quote(directory + ":/clone")
	command := "docker run --rm -v " + mount + " -v " + clone + " alpine sh -c 'cd /source && tar czf /clone/volume.tar.gz .'"
	if _, err := s.Remote.Run(ctx, server, []string{command}, remote.Opts{}); err != nil {
		return err
	}
	if _, err := s.Remote.Download(ctx, server, directory+"/volume.tar.gz", archive, remote.Opts{}); err != nil {
		return err
	}
	info, err := os.Stat(archive)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("The data of %s did not arrive on the Coolify host.", source.MountPath)
	}
	size := info.Size()
	sum, err := hashFile(archive)
	if err != nil {
		return err
	}
	transferID := "move-" + randomHex(16)
	archiveName := filepath.Base(archive)
	link := clusternode.Link()
	if err := link.Offer(ctx, node.UUID, transferID, archiveName); err != nil {
		return errors.New("Coolify could not prepare the file for the server. Try again.")
	}
	request := &controlv1.VolumeRestoreRequest{
		RestoreId:    "move-" + randomHex(12),
		Step:         "download",
		VolumeName:   nodebackup.PodmanName(volume),
		Sha256:       sum,
		ArchiveBytes: uint64(max(0, size)),
		TransferId:   transferID,
		Compression:  "gzip",
	}
	return pollImport(ctx, s, link, node.UUID, request)
}

func pollImport(ctx context.Context, s *apiwrite.Service, link nodelink.Link, node string, request *controlv1.VolumeRestoreRequest) error {
	deadline := nowOf(s).Add(volumeImportSeconds * time.Second)
	connectionErrors := 0
	for {
		if !nowOf(s).Before(deadline) {
			return errors.New("The data copy to the server did not finish in time.")
		}
		command := &controlv1.Command{
			CommandType: protocol.CapabilityVolumeImport,
			Payload:     &controlv1.Command_VolumeRestore{VolumeRestore: request},
		}
		callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		result, err := nodelink.Send(callCtx, link, node, command)
		cancel()
		if err != nil {
			if errors.Is(err, nodelink.ErrUnsupported) {
				return errors.New("The server does not support volume.import. Upgrade Sentinel and try again.")
			}
			var failure *nodelink.Failure
			if errors.As(err, &failure) {
				message := strings.TrimSpace(failure.Message)
				if message == "" {
					message = "Sentinel refused the command without a reason."
				}
				return errors.New(nodebackup.RedactURLs(message))
			}
			if isConnectionError(err) {
				connectionErrors++
				if connectionErrors >= 5 {
					return errors.New("Coolify cannot reach the server.")
				}
				if err := phpvalue.Sleep(ctx, pollSeconds*time.Second); err != nil {
					return err
				}
				continue
			}
			return errors.New(nodebackup.RedactURLs(err.Error()))
		}
		connectionErrors = 0
		if result.GetCommandId() != command.GetCommandId() {
			return errors.New("Sentinel returned an invalid volume import state.")
		}
		answer := result.GetVolumeRestore()
		if answer == nil || answer.State != "running" && answer.State != "succeeded" && answer.State != "failed" || len(answer.Error) > 4000 {
			return errors.New("Sentinel returned an invalid volume import state.")
		}
		switch answer.State {
		case "succeeded":
			return nil
		case "failed":
			reason := nodebackup.RedactURLs(answer.Error)
			if reason == "" {
				reason = "Sentinel reported no reason."
			}
			return errors.New("The server could not write the data of the volume: " + reason)
		}
		if err := phpvalue.Sleep(ctx, pollSeconds*time.Second); err != nil {
			return err
		}
	}
}

func isConnectionError(err error) bool {
	return errors.Is(err, nodelink.ErrOffline) || errors.Is(err, nodelink.ErrDisconnected) ||
		errors.Is(err, nodelink.ErrOutcomeUnknown) || errors.Is(err, context.DeadlineExceeded)
}

func createCloneDirectory(ctx context.Context, s *apiwrite.Service, server *remote.Server, name string) (string, error) {
	if !server.IsNonRoot() {
		if !cloneName.MatchString(name) {
			return "", fmt.Errorf("Could not create a clone directory on server %s: the name is not a valid directory name.", server.Name)
		}
		base := "/data/coolify/clone"
		directory := base + "/" + name
		commands := []string{
			"mkdir -p " + remote.Quote(base),
			"chmod 700 " + remote.Quote(base),
			"mkdir -p " + remote.Quote(directory),
			"chmod 700 " + remote.Quote(directory),
		}
		if _, err := s.Remote.Run(ctx, server, commands, remote.Opts{}); err != nil {
			return "", err
		}
		return directory, nil
	}
	output, err := s.Remote.Run(ctx, server, []string{"mktemp -d /var/tmp/coolify-clone.XXXXXXXXXX"}, remote.Opts{})
	if err != nil {
		return "", err
	}
	directory := strings.TrimSpace(output.Text)
	if !tempDir.MatchString(directory) {
		return "", fmt.Errorf("Could not create a temporary clone directory on server %s.", server.Name)
	}
	commands := []string{
		"chown " + remote.Quote(server.User) + " " + remote.Quote(directory),
		"chmod 700 " + remote.Quote(directory),
	}
	if _, err := s.Remote.Run(ctx, server, commands, remote.Opts{}); err != nil {
		removeCloneDirectory(ctx, s, server, directory)
		return "", err
	}
	return directory, nil
}

func removeCloneDirectory(ctx context.Context, s *apiwrite.Service, server *remote.Server, directory string) {
	if directory == "" {
		return
	}
	_, _ = s.Remote.Run(ctx, server, []string{"rm -rf " + remote.Quote(directory)}, remote.Opts{IgnoreErrors: true})
}
