// Package nodebackup backs up the databases and volumes of cluster workloads to S3 through Sentinel. It ports
// DumpNodeDatabase, BackupNodeVolume, ManageNodeDatabaseBackups and ManageNodeVolumeBackups.
package nodebackup

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"app/internal/backupstorage"
	"app/internal/live"
	"app/internal/nodelink"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

const (
	pollSeconds      = 2
	urlWindow        = 32
	urlMinutes       = 60
	progressSeconds  = 10
	maxParts         = 10000
	commandTimeout   = 150 * time.Second
	sendTries        = 5
	s3MaxObjectBytes = 16 << 20
)

// Capabilities are the Sentinel commands that a dump needs (DumpNodeDatabase::CAPABILITIES).
var DumpCapabilities = []string{protocol.CapabilityDatabaseDump, protocol.CapabilityDatabaseRestore}

// VolumeCapabilities are the Sentinel commands that a volume backup needs (decision 0009, amendment 2026-11-30).
var VolumeCapabilities = []string{protocol.CapabilityVolumeBackup}

// Result is the archive that Sentinel stored.
type Result struct {
	Size   int64
	SHA256 string
}

// DumpRequest identifies one database dump on a Node.
type DumpRequest struct {
	NodeUUID      string
	DumpID        string
	ContainerName string
	Engine        string
	Database      string
}

// VolumeBackupRequest identifies one volume backup on a Node.
type VolumeBackupRequest struct {
	NodeUUID           string
	BackupID           string
	VolumeName         string
	StopContainer      string
	StopTimeoutSeconds uint32
}

// RunDump runs database.dump.v1 on the Node and uploads the dump to the S3 storage.
func RunDump(ctx context.Context, d *live.Deps, link nodelink.Link, r DumpRequest, storage *backupstorage.Storage, key string, deadline time.Time, progress func(int64) error) (Result, error) {
	build := func(parts []*controlv1.VolumeBackupPartUrl, abort bool) *controlv1.Command {
		return &controlv1.Command{
			CommandType: protocol.CapabilityDatabaseDump,
			Payload: &controlv1.Command_DatabaseDump{DatabaseDump: &controlv1.DatabaseDumpRequest{
				DumpId: r.DumpID, ContainerName: r.ContainerName, Engine: r.Engine, Database: r.Database, PartUrls: parts, Abort: abort,
			}},
		}
	}
	return upload(ctx, d, link, r.NodeUUID, protocol.CapabilityDatabaseDump, build, storage, key, deadline, progress)
}

// RunVolumeBackup runs volume.backup.v1 on the Node and uploads the archive to the S3 storage.
func RunVolumeBackup(ctx context.Context, d *live.Deps, link nodelink.Link, r VolumeBackupRequest, storage *backupstorage.Storage, key string, deadline time.Time, progress func(int64) error) (Result, error) {
	build := func(parts []*controlv1.VolumeBackupPartUrl, abort bool) *controlv1.Command {
		return &controlv1.Command{
			CommandType: protocol.CapabilityVolumeBackup,
			Payload: &controlv1.Command_VolumeBackup{VolumeBackup: &controlv1.VolumeBackupRequest{
				BackupId: r.BackupID, VolumeName: r.VolumeName, StopContainer: r.StopContainer, StopTimeoutSeconds: r.StopTimeoutSeconds,
				PartUrls: parts, Abort: abort,
			}},
		}
	}
	return upload(ctx, d, link, r.NodeUUID, protocol.CapabilityVolumeBackup, build, storage, key, deadline, progress)
}

type backupState struct {
	State          string
	UsedBytes      uint64
	PartSizeBytes  uint64
	NextPartNumber uint32
	Parts          []backupPart
	BytesDone      uint64
	ArchiveBytes   uint64
	SHA256         string
	Error          string
}

type backupPart struct {
	Number int64
	ETag   string
	Size   int64
}

func upload(ctx context.Context, d *live.Deps, link nodelink.Link, node string, commandType string, build func([]*controlv1.VolumeBackupPartUrl, bool) *controlv1.Command, storage *backupstorage.Storage, key string, deadline time.Time, progress func(int64) error) (Result, error) {
	uploadID, err := createMultipart(ctx, d, storage, key)
	if err != nil {
		return Result{}, err
	}
	result, err := func() (Result, error) {
		state, err := poll(ctx, d, link, node, commandType, build, storage, key, uploadID, 1)
		if err != nil {
			return Result{}, err
		}
		written := d.Now()
		for state.State == "running" {
			if !d.Now().Before(deadline) {
				return Result{}, errors.New("The backup did not finish within the timeout of the schedule.")
			}
			if err := phpvalue.Sleep(ctx, pollSeconds*time.Second); err != nil {
				return Result{}, err
			}
			state, err = poll(ctx, d, link, node, commandType, build, storage, key, uploadID, state.NextPartNumber)
			if err != nil {
				return Result{}, err
			}
			if progress != nil && !d.Now().Before(written.Add(progressSeconds*time.Second)) {
				if err := progress(int64(state.BytesDone)); err != nil {
					return Result{}, err
				}
				written = d.Now()
			}
		}
		if state.State == "failed" {
			reason := "no reason reported."
			if state.Error != "" {
				reason = state.Error
			}
			return Result{}, errors.New("Sentinel could not finish the backup: " + reason)
		}
		parts, err := checkedParts(state)
		if err != nil {
			return Result{}, err
		}
		if err := completeMultipart(ctx, d, storage, key, uploadID, parts); err != nil {
			return Result{}, err
		}
		head, err := d.HTTP.S3(ctx, storage.Storage, "HeadObject", key, nil, nil)
		if err != nil {
			return Result{}, err
		}
		stored, err := strconv.ParseInt(head.Header.Get("Content-Length"), 10, 64)
		if err != nil || stored != int64(state.ArchiveBytes) {
			return Result{}, fmt.Errorf("S3 stored %d bytes, but Sentinel uploaded %d.", stored, state.ArchiveBytes)
		}
		return Result{Size: int64(state.ArchiveBytes), SHA256: state.SHA256}, nil
	}()
	if err == nil {
		return result, nil
	}
	abort(context.WithoutCancel(ctx), d, link, node, commandType, build, storage, key, uploadID)
	return Result{}, errors.New(RedactURLs(err.Error()))
}

func checkedParts(state backupState) ([]backupPart, error) {
	parts := append([]backupPart(nil), state.Parts...)
	for i := range parts {
		for j := i + 1; j < len(parts); j++ {
			if parts[j].Number < parts[i].Number {
				parts[i], parts[j] = parts[j], parts[i]
			}
		}
	}
	var total int64
	for i, part := range parts {
		if part.Number != int64(i+1) {
			return nil, errors.New("Sentinel reported an incomplete backup.")
		}
		total += part.Size
	}
	if int64(len(parts)) == 0 || total != int64(state.ArchiveBytes) || !sha256Pattern.MatchString(state.SHA256) {
		return nil, errors.New("Sentinel reported an incomplete backup.")
	}
	return parts, nil
}

var sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
var presignedURL = regexp.MustCompile(`(?i)https?://\S*[?&]X-Amz-\S*`)

// RedactURLs replaces presigned URLs in text that is stored or shown (BackupNodeVolume::redactUrls()).
func RedactURLs(text string) string { return presignedURL.ReplaceAllString(text, "[presigned URL]") }

func poll(ctx context.Context, d *live.Deps, link nodelink.Link, node, commandType string, build func([]*controlv1.VolumeBackupPartUrl, bool) *controlv1.Command, storage *backupstorage.Storage, key, uploadID string, nextPart uint32) (backupState, error) {
	var parts []*controlv1.VolumeBackupPartUrl
	if nextPart > 0 {
		last := min(uint32(maxParts), nextPart+urlWindow-1)
		for number := nextPart; number <= last; number++ {
			link, err := outbound.PresignURL(storage.Storage, "PUT", key, []outbound.Pair{{Name: "partNumber", Value: strconv.FormatUint(uint64(number), 10)}, {Name: "uploadId", Value: uploadID}}, urlMinutes*time.Minute, time.Now())
			if err != nil {
				return backupState{}, err
			}
			parts = append(parts, &controlv1.VolumeBackupPartUrl{PartNumber: number, Url: link})
		}
	}
	return send(ctx, link, node, commandType, build(parts, false))
}

// send gives one command to the Node. A lost connection does not stop the backup on the Node, and the same request reads its state again.
func send(ctx context.Context, link nodelink.Link, node, commandType string, command *controlv1.Command) (backupState, error) {
	for try := 1; ; try++ {
		state, err := sendOnce(ctx, link, node, commandType, command)
		if !errors.Is(err, nodelink.ErrOutcomeUnknown) || try == sendTries {
			return state, err
		}
		if err := phpvalue.Sleep(ctx, pollSeconds*time.Second); err != nil {
			return backupState{}, err
		}
		command.CommandId = ""
	}
}

func sendOnce(ctx context.Context, link nodelink.Link, node, commandType string, command *controlv1.Command) (backupState, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	result, err := nodelink.Send(ctx, link, node, command)
	if err != nil {
		if errors.Is(err, nodelink.ErrUnsupported) {
			return backupState{}, errors.New("The server does not support " + commandType + ". Upgrade Sentinel and try again.")
		}
		return backupState{}, err
	}
	answer := result.GetVolumeBackup()
	if commandType == protocol.CapabilityDatabaseDump {
		answer = result.GetDatabaseDump()
	}
	if result.GetCommandId() != command.CommandId || answer == nil {
		return backupState{}, errors.New("Sentinel returned an invalid backup state.")
	}
	state := backupState{
		State: answer.GetState(), UsedBytes: answer.GetUsedBytes(), PartSizeBytes: answer.GetPartSizeBytes(), NextPartNumber: answer.GetNextPartNumber(),
		BytesDone: answer.GetBytesDone(), ArchiveBytes: answer.GetArchiveBytes(), SHA256: answer.GetSha256(), Error: answer.GetError(),
	}
	if state.State != "running" && state.State != "succeeded" && state.State != "failed" || state.NextPartNumber > maxParts+1 ||
		len(answer.GetParts()) > maxParts || len(state.Error) > 4000 || len(state.SHA256) > 64 {
		return backupState{}, errors.New("Sentinel returned an invalid backup state.")
	}
	for _, part := range answer.GetParts() {
		if part.GetPartNumber() < 1 || part.GetPartNumber() > maxParts || part.GetEtag() == "" || len(part.GetEtag()) > 256 {
			return backupState{}, errors.New("Sentinel returned an invalid backup state.")
		}
		state.Parts = append(state.Parts, backupPart{Number: int64(part.GetPartNumber()), ETag: part.GetEtag(), Size: int64(part.GetSizeBytes())})
	}
	return state, nil
}

func createMultipart(ctx context.Context, d *live.Deps, storage *backupstorage.Storage, key string) (string, error) {
	response, err := d.HTTP.S3WithHeader(ctx, storage.Storage, "CreateMultipartUpload", key, []outbound.Pair{{Name: "uploads"}}, nil, map[string]string{"Content-Type": "application/zstd"})
	if err != nil {
		return "", err
	}
	var created struct{ UploadId string }
	if err := xml.Unmarshal(response.Body, &created); err != nil || created.UploadId == "" {
		return "", errors.New("The storage did not return an upload ID.")
	}
	return created.UploadId, nil
}

var xmlText = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")

func completeMultipart(ctx context.Context, d *live.Deps, storage *backupstorage.Storage, key, uploadID string, parts []backupPart) error {
	var body bytes.Buffer
	body.WriteString(xml.Header + `<CompleteMultipartUpload xmlns="http://s3.amazonaws.com/doc/2006-03-01/">`)
	for _, part := range parts {
		fmt.Fprintf(&body, "<Part><PartNumber>%d</PartNumber><ETag>%s</ETag></Part>", part.Number, xmlText.Replace(part.ETag))
	}
	body.WriteString("</CompleteMultipartUpload>\n")
	response, err := d.HTTP.S3WithHeader(ctx, storage.Storage, "CompleteMultipartUpload", key, []outbound.Pair{{Name: "uploadId", Value: uploadID}}, body.Bytes(), map[string]string{"Content-Type": "application/xml"})
	if err != nil {
		return err
	}
	var failure struct {
		XMLName xml.Name
		Code    string
		Message string
	}
	if xml.Unmarshal(response.Body, &failure) == nil && failure.XMLName.Local == "Error" {
		return errors.New("The storage could not join the parts of the upload: " + failure.Code + " " + failure.Message)
	}
	return nil
}

func abort(ctx context.Context, d *live.Deps, link nodelink.Link, node, commandType string, build func([]*controlv1.VolumeBackupPartUrl, bool) *controlv1.Command, storage *backupstorage.Storage, key, uploadID string) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	_, _ = send(ctx, link, node, commandType, build(nil, true))
	_, _ = d.HTTP.S3(ctx, storage.Storage, "AbortMultipartUpload", key, []outbound.Pair{{Name: "uploadId", Value: uploadID}}, nil)
}

// abortUploads aborts every unfinished multipart upload of key in the storage.
func abortUploads(ctx context.Context, d *live.Deps, storage *backupstorage.Storage, key string) {
	if storage.Unreadable {
		return
	}
	link, err := outbound.PresignURL(storage.Storage, "GET", "", []outbound.Pair{{Name: "uploads", Value: ""}, {Name: "prefix", Value: key}}, time.Minute, time.Now())
	if err != nil {
		return
	}
	trusted := []string(nil)
	if storage.UUID == "minio" && endpointHost(storage.Endpoint) == "coolify-minio" {
		trusted = []string{"coolify-minio"}
	}
	response, err := d.HTTP.Do(ctx, outbound.Request{Method: "GET", URL: link, Rule: &outbound.Rule{TrustedHosts: trusted}, Redirects: outbound.NoRedirects,
		Timeout: 15 * time.Second, ConnectTimeout: 15 * time.Second, SkipTLSVerify: storage.SkipTLSVerify, MaxBytes: s3MaxObjectBytes})
	if err != nil || !response.Successful() {
		return
	}
	var list struct {
		Uploads []struct {
			Key      string
			UploadId string
		} `xml:"Upload"`
	}
	if xml.Unmarshal(response.Body, &list) != nil {
		return
	}
	for _, upload := range list.Uploads {
		if upload.Key != key || upload.UploadId == "" {
			continue
		}
		_, _ = d.HTTP.S3(ctx, storage.Storage, "AbortMultipartUpload", key, []outbound.Pair{{Name: "uploadId", Value: upload.UploadId}}, nil)
	}
}

func endpointHost(endpoint string) string {
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return ""
	}
	return parsed.Hostname()
}
