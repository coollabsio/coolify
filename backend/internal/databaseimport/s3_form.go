package databaseimport

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/backupstorage"
	"app/internal/databaseops"
	"app/internal/live"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/remote"
)

const (
	// S3PartSize is the size of each part except the last one.
	S3PartSize   = 64 * 1024 * 1024
	s3URLTime    = 12 * time.Hour // All parts get their URL at the start of a slow upload of 10 GiB.
	s3MaxPending = 5              // S3 does not sign the size of a part, so this limits what a team can store.

	uploadGone = "The upload was not found. Please upload the file again."
)

// S3Part is a part of an upload and the URL that takes it.
type S3Part struct {
	Number int64  `json:"number"`
	URL    string `json:"url"`
}

var (
	notInKey = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
	xmlText  = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	manyDots = regexp.MustCompile(`\.{2,}`)
)

// objectName keeps the extension and only characters that are safe in a key.
func objectName(file string) string {
	file = strings.TrimRight(file, "/")
	name := manyDots.ReplaceAllString(notInKey.ReplaceAllString(file[strings.LastIndexByte(file, '/')+1:], "-"), ".")
	if name = strings.TrimLeft(name[max(0, len(name)-120):], ".-"); name == "" || name == "0" {
		return "backup"
	}
	return name
}

func depsOf(c *apiwrite.Call) *live.Deps { return (&run{Call: c}).deps() }

// FindS3Upload is DatabaseImportS3Upload::findFor(): the upload for a database in the team of c.P, or nil.
func FindS3Upload(c *apiwrite.Call, database *apiwrite.Record, id string) (*S3Upload, error) {
	upload, err := findUpload(c.P.TeamID, id)
	if err != nil || upload == nil || upload.Resource != database.UUID() {
		return nil, err
	}
	return upload, nil
}

// findUpload is DatabaseImportS3Upload::find().
func findUpload(team int64, id string) (*S3Upload, error) {
	if !uuidPattern.MatchString(id) {
		return nil, nil
	}
	marker := path.Join(s3Markers, strconv.FormatInt(team, 10), id+".json")
	raw, err := os.ReadFile(storage(marker))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return readMarker(marker, raw), nil
}

// save writes the marker. Its new time also starts the day until the cleanup again.
func (s *S3Upload) save() error {
	folder, err := makeFolder(path.Dir(s.marker))
	if err != nil {
		return err
	}
	marker := apiwrite.M("team_id", *s.Team, "upload_id", s.ID, "storage_id", *s.Storage, "key", s.Key, "multipart_upload_id", nil, "resource_uuid", s.Resource, "name", s.Name, "size", s.Size)
	if s.Multipart != "" {
		marker.Set("multipart_upload_id", s.Multipart)
	}
	raw, err := json.Marshal(marker)
	if err != nil {
		return err
	}
	file := path.Join(folder, path.Base(s.marker))
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		return err
	}
	giveToPHP(file)
	return nil
}

// DiscardForm deletes an upload that the form does not need any more. The cleanup tries again after a failure.
func (s *S3Upload) DiscardForm(c *apiwrite.Call) error {
	root, err := os.OpenRoot(storage())
	if err != nil {
		return err
	}
	defer root.Close()
	if err := c.Commit(); err != nil { // Before the requests.
		return err
	}
	s.Discard(c.Ctx, depsOf(c), root)
	return nil
}

// StartS3Upload is DatabaseImportS3Upload::start(). It commits before the request. The browser sends each part to its URL.
func StartS3Upload(c *apiwrite.Call, database *apiwrite.Record, file string, size int64) (*S3Upload, []S3Part, error) {
	storageID, err := UploadStorage(c.Unit)
	if err != nil {
		return nil, nil, err
	}
	if storageID == 0 {
		return nil, nil, fail("Uploads to an S3 storage are not enabled on this instance.")
	}
	if size < 1 || size > maxBytes {
		return nil, nil, fail("The backup file is empty or exceeds the 10 GiB limit.")
	}
	name := objectName(file)
	if extensionOf(file) == "" || extensionOf(name) == "" {
		return nil, nil, fail("Unsupported file type. Allowed extensions: " + strings.Join(listedExtensions, ", "))
	}
	team := strconv.FormatInt(c.P.TeamID, 10)
	pending, err := os.ReadDir(storage(s3Markers, team))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	if len(pending) >= s3MaxPending {
		return nil, nil, fail("Your team has too many uploads that are not imported. Import or remove them, or try again in one day.")
	}
	upload := &S3Upload{Team: &c.P.TeamID, ID: databaseops.UUID(), Storage: &storageID, Resource: database.UUID(), Name: name, Size: size}
	upload.Key = s3Folder + path.Join(team, upload.Resource, upload.ID, name)
	upload.marker = path.Join(s3Markers, team, upload.ID+".json")
	if err := c.Commit(); err != nil {
		return nil, nil, err
	}
	bucket, found, err := upload.storage(c.Ctx, depsOf(c))
	if err == nil && !found {
		err = fail(uploadGone)
	}
	if err != nil {
		return nil, nil, err
	}
	// The cleanup also finds an upload whose multipart ID was not saved.
	if err := upload.save(); err != nil {
		return nil, nil, err
	}
	created, err := c.HTTP.S3(c.Ctx, bucket, "CreateMultipartUpload", upload.Key, []outbound.Pair{{Name: "uploads"}}, nil)
	var multipart struct{ UploadId string }
	if err == nil {
		err = xml.Unmarshal(created.Body, &multipart)
	}
	if err != nil {
		_ = os.Remove(storage(upload.marker))
		return nil, nil, err
	}
	upload.Multipart = multipart.UploadId
	if err := upload.save(); err != nil {
		return nil, nil, err
	}
	parts := make([]S3Part, upload.parts())
	for i := range parts {
		number := int64(i + 1)
		link, err := outbound.PresignURL(bucket, "PUT", upload.Key, []outbound.Pair{{Name: "uploadId", Value: upload.Multipart}, {Name: "partNumber", Value: strconv.FormatInt(number, 10)}}, s3URLTime, time.Now())
		if err != nil {
			return nil, nil, err
		}
		parts[i] = S3Part{number, link}
	}
	return upload, parts, nil
}

func (s *S3Upload) parts() int64 { return (s.Size + S3PartSize - 1) / S3PartSize }

// Complete joins the parts and checks the size of the file. The caller discards the upload after an error.
func (s *S3Upload) Complete(c *apiwrite.Call) error {
	if err := c.Commit(); err != nil {
		return err
	}
	bucket, found, err := s.storage(c.Ctx, depsOf(c))
	if err != nil {
		return err
	}
	if !found || phpvalue.Trim(s.Multipart) == "" {
		return fail(uploadGone)
	}
	type part struct {
		PartNumber int64
		ETag       string
	}
	var (
		parts []part
		id    = outbound.Pair{Name: "uploadId", Value: s.Multipart}
		after string
	)
	for {
		query := []outbound.Pair{id}
		if after != "" {
			query = append([]outbound.Pair{{Name: "part-number-marker", Value: after}}, id)
		}
		response, err := c.HTTP.S3(c.Ctx, bucket, "ListParts", s.Key, query, nil)
		if err != nil {
			return err
		}
		var page struct {
			IsTruncated          bool
			NextPartNumberMarker string
			Part                 []part
		}
		if err := xml.Unmarshal(response.Body, &page); err != nil {
			return err
		}
		parts = append(parts, page.Part...)
		if !page.IsTruncated || page.NextPartNumberMarker == "" || page.NextPartNumberMarker == after {
			break
		}
		after = page.NextPartNumberMarker
	}
	if int64(len(parts)) != s.parts() {
		return fail("The upload is incomplete. Please upload the file again.")
	}
	var body bytes.Buffer
	body.WriteString(xml.Header + `<CompleteMultipartUpload xmlns="http://s3.amazonaws.com/doc/2006-03-01/">`)
	for _, part := range parts {
		fmt.Fprintf(&body, "<Part><PartNumber>%d</PartNumber><ETag>%s</ETag></Part>", part.PartNumber, xmlText.Replace(part.ETag))
	}
	body.WriteString("</CompleteMultipartUpload>\n")
	response, err := c.HTTP.S3WithHeader(c.Ctx, bucket, "CompleteMultipartUpload", s.Key, []outbound.Pair{id}, body.Bytes(), map[string]string{"Content-Type": "application/xml"})
	if err != nil {
		return err
	}
	// S3 can start the answer 200 before it knows the result.
	var result struct {
		XMLName       xml.Name
		Code, Message string
	}
	if xml.Unmarshal(response.Body, &result) == nil && result.XMLName.Local == "Error" {
		return fail("The storage could not join the parts of the upload: " + result.Code + " " + result.Message)
	}
	s.Multipart = ""
	if err := s.save(); err != nil {
		return err
	}
	head, err := c.HTTP.S3(c.Ctx, bucket, "HeadObject", s.Key, nil, nil)
	if err != nil {
		return err
	}
	if size, err := strconv.ParseInt(head.Header.Get("Content-Length"), 10, 64); err != nil || size != s.Size {
		// PHP deletes the object here and once more in the controller.
		return errors.Join(s.DiscardForm(c), fail("The uploaded file has an unexpected size. Please upload it again."))
	}
	return nil
}

// UploadStorage is UploadStorageService::configuredStorage(): the ID of the storage for uploads, or 0.
func UploadStorage(u *apiwrite.Unit) (id int64, err error) {
	err = u.Tx.QueryRowContext(u.Ctx, `SELECT COALESCE((SELECT s.id FROM s3_storages s JOIN instance_settings i ON i.upload_s3_storage_id=s.id WHERE i.id=0 AND s.team_id=0 AND s.is_usable AND s.type='s3'), 0)`).Scan(&id)
	return id, err
}

// fromBrowserUpload downloads an upload in the storage of the instance. That storage belongs to the root team, so the server gets
// only a URL for the one object and never the keys.
func (i *run) fromBrowserUpload() ([]string, error) {
	upload, err := FindS3Upload(i.Call, i.Database, i.uploadID)
	if err != nil {
		return nil, err
	}
	var bucket *backupstorage.Storage
	if upload != nil && phpvalue.Trim(upload.Multipart) == "" {
		storages, err := backupstorage.Load(i.Ctx, i.deps(), "id", "id=$1 AND team_id=0 AND type='s3'", *upload.Storage)
		if err != nil {
			return nil, err
		}
		if len(storages) > 0 {
			bucket = storages[0]
		}
	}
	if bucket == nil {
		return nil, fail("The uploaded file was not found. Please upload it again.")
	}
	if err := i.checkSpace(upload.Size); err != nil {
		return nil, err
	}
	helper, download := "s3-restore-"+i.id, ""
	err = i.startHelper(helper, "--network "+remote.Quote(i.Network)+" --name "+remote.Quote(helper), "Unable to start the S3 restore helper.", func() (err error) {
		transfer := &backupstorage.Transfer{Deps: i.deps(), Storage: bucket, Server: i.Server, Container: helper, Network: i.Network, Image: i.image}
		download, err = transfer.CurlDownload(i.Ctx, upload.Key, helperFile)
		return err
	})
	if err != nil {
		return nil, err
	}
	i.cleanup.Set("uploadTeamId", i.P.TeamID)
	i.cleanup.Set("uploadId", upload.ID)
	// The cleanup deletes the file after the import, and the marker stays for the daily cleanup.
	if err := upload.save(); err != nil {
		return nil, err
	}
	return append([]string{download}, streamFromHelper(helper, i.Container, i.backup())...), nil
}
