package backupstorage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/live"
	"app/internal/outbound"
	"app/internal/remote"
	"app/internal/storageprobe"
)

const (
	// ChecksumOption makes mc send Content-MD5, which a bucket with Object Lock needs.
	ChecksumOption = " --checksum=MD5"
	// ChecksumRequired is in the error of an upload without a checksum.
	ChecksumRequired = "content-md5 or x-amz-checksum"
	// TimeoutCode is the exit code of a command that ran out of time.
	TimeoutCode = 124

	probeAttempts    = 3
	probeTimeout     = 5
	probeDelay       = 5
	probeUnreachable = "unreachable"
	statTimeout      = 60 * time.Second
	curlConfig       = "/tmp/s3-transfer.curl"
	curlURLTime      = 24 * time.Hour
	mebibyte         = 1024 * 1024
	minPartSize      = 16 * mebibyte
	maxPartsOfOne    = 1000
)

var retryDelays = []time.Duration{10 * time.Second, 30 * time.Second}

// Transfer moves files of one storage with a helper container on a server.
type Transfer struct {
	*live.Deps
	Storage   *Storage
	Server    *remote.Server
	Container string
	Image     string
	Network   string // Empty for the default network of Docker.
	// Resolve is the --resolve option of mc. PinAddress sets it.
	Resolve string
}

func (t *Transfer) run(ctx context.Context, o remote.Opts, commands ...string) (remote.Output, error) {
	o.DisableMultiplexing = true
	return t.Remote.Run(ctx, t.Server, commands, o)
}

// EnvOptions are the docker run options of the helper container.
func (s *Storage) EnvOptions() string {
	options := "-e " + remote.Quote("MC_REGION="+s.Region)
	if s.SkipTLSVerify {
		options += " -e MC_INSECURE=true"
	}
	return options
}

// UsesCurl reports an endpoint with a path, which mc does not accept.
func (s *Storage) UsesCurl() bool {
	endpoint, err := url.Parse(s.Endpoint)
	return s.IsS3() && err == nil && strings.Trim(endpoint.Path, "/") != ""
}

// PartSizeOption makes mc upload a file in at most 1000 parts.
func PartSizeOption(size int64) string {
	parts := (size + maxPartsOfOne*mebibyte - 1) / (maxPartsOfOne * mebibyte)
	return "-e MC_UPLOAD_MULTIPART_SIZE=" + strconv.FormatInt(max(minPartSize, parts*mebibyte), 10)
}

// S3Unreachable contains only the address that the server could not reach.
type S3Unreachable struct {
	Host string
	Port int
}

func (e *S3Unreachable) Error() string {
	return fmt.Sprintf("The server cannot connect to the S3 storage at %s:%d. Check the network and the firewall between them.", e.Host, e.Port)
}

// PinAddress is minioClientResolveOptions(): mc connects only to a checked address of the endpoint. A container on the
// network finds the first one that answers. mc waits without an error when none does, so this fails instead. A container
// with an HTTP proxy can reach the storage without a direct connection, and a probe that did not run says nothing: both
// use the first address.
func (t *Transfer) PinAddress(ctx context.Context) error {
	host, port, ips, err := t.HTTP.StorageTarget(ctx, t.Storage.Storage)
	if err != nil {
		return err
	}
	t.Resolve = ""
	addresses := ips
	if len(ips) == 0 {
		addresses = []string{strings.Trim(host, "[]")}
	}
	quoted := make([]string, len(addresses))
	for i, address := range addresses {
		quoted[i] = remote.Quote(address)
	}
	probe := fmt.Sprintf(`for attempt in {1..%d}; do for ip in %s; do if timeout %d bash -c "exec 3<>/dev/tcp/$ip/%d" 2>/dev/null; then echo "$ip"; exit 0; fi; done;`+
		` if [ -n "$HTTP_PROXY$HTTPS_PROXY$http_proxy$https_proxy" ]; then exit 0; fi; sleep %d; done; echo %s`,
		probeAttempts, strings.Join(quoted, " "), probeTimeout, port, probeDelay, probeUnreachable)
	command := "docker run --rm"
	if t.Network != "" {
		command += " --network " + remote.Quote(t.Network)
	}
	timeout := time.Duration(probeAttempts*(len(addresses)*probeTimeout+probeDelay)+60) * time.Second
	out, err := t.run(ctx, remote.Opts{IgnoreErrors: true, Timeout: timeout}, command+" "+remote.Quote(t.Image)+" bash -c "+remote.Quote(probe))
	if err != nil {
		return err
	}
	if out.Text == probeUnreachable {
		return &S3Unreachable{Host: host, Port: port}
	}
	if len(ips) == 0 {
		return nil
	}
	chosen := ips[0]
	if slices.Contains(ips, out.Text) {
		chosen = out.Text
	}
	t.Resolve = " --resolve " + remote.Quote(fmt.Sprintf("%s:%d=%s", host, port, chosen))
	return nil
}

func (t *Transfer) sudo() string {
	if t.Server.IsNonRoot() {
		return "sudo "
	}
	return ""
}

// SetAlias sets the alias "temporary" of mc in the helper container. The keys go through stdin, so they are in no command line.
func (t *Transfer) SetAlias(ctx context.Context) error { return t.setAlias(ctx, "temporary") }

func (t *Transfer) setAlias(ctx context.Context, name string) error {
	pathStyle := ""
	if !t.Storage.PathStyle {
		pathStyle = " --path off"
	}
	command := t.sudo() + "docker exec -i " + remote.Quote(t.Container) + " mc alias set" + t.Resolve + " --api S3v4" + pathStyle + " " + name + " " + remote.Quote(t.Storage.Endpoint) + " >/dev/null"
	return t.Remote.RunWithInput(ctx, t.Server, command, t.Storage.Key+"\n"+t.Storage.Secret+"\n", remote.Opts{DisableMultiplexing: true})
}

// curl writes the config of a transfer with a presigned URL into the helper container and returns the command that runs it.
func (t *Transfer) curl(ctx context.Context, target string, options ...string) (string, error) {
	host, port, ips, err := t.HTTP.StorageTarget(ctx, t.Storage.Storage)
	if err != nil {
		return "", err
	}
	lines := append([]string{"url = " + curlValue(target), "silent", "show-error", "connect-timeout = 10"}, options...)
	if len(ips) > 0 {
		for i, ip := range ips {
			if strings.Contains(ip, ":") {
				ips[i] = "[" + ip + "]"
			}
		}
		lines = append(lines, "resolve = "+curlValue(fmt.Sprintf("%s:%d:%s", host, port, strings.Join(ips, ","))))
	}
	if t.Storage.SkipTLSVerify {
		lines = append(lines, "insecure")
	}
	command := t.sudo() + "docker exec -i " + remote.Quote(t.Container) + " sh -c " + remote.Quote("umask 077 && cat > "+curlConfig)
	if err := t.Remote.RunWithInput(ctx, t.Server, command, strings.Join(lines, "\n")+"\n", remote.Opts{DisableMultiplexing: true}); err != nil {
		return "", err
	}
	return "docker exec " + remote.Quote(t.Container) + " curl --config " + curlConfig, nil
}

// CurlDownload is prepareCurlDownload(): it returns the command that downloads an object to target in the container.
func (t *Transfer) CurlDownload(ctx context.Context, key, target string) (string, error) {
	link, err := outbound.PresignURL(t.Storage.Storage, "GET", key, nil, curlURLTime, time.Now())
	if err != nil {
		return "", err
	}
	return t.curl(ctx, link, "output = "+curlValue(target), "fail")
}

func curlValue(value string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value) + `"`
}

// UploadFile uploads a file that is mounted in the helper container. The object keeps the path of the file. container is the
// name as it goes into the command, and timeout gives the time that is left for each attempt.
func (t *Transfer) UploadFile(ctx context.Context, file string, size int64, container string, timeout func() (time.Duration, error)) error {
	var command func(checksum string) string
	uploaded := func() bool { return false }
	if t.Storage.UsesCurl() {
		target, err := outbound.PresignURL(t.Storage.Storage, "PUT", file, nil, curlURLTime, time.Now())
		if err != nil {
			return err
		}
		// An S3 error is an XML body. On stderr it becomes the error message of the backup.
		upload, err := t.curl(ctx, target, "upload-file = "+curlValue(file), "fail-with-body", `output = "/dev/stderr"`)
		if err != nil {
			return err
		}
		command = func(string) string { return upload }
	} else {
		if err := t.PinAddress(ctx); err != nil {
			return err
		}
		if err := t.SetAlias(ctx); err != nil {
			return err
		}
		command = func(checksum string) string {
			return "docker exec " + PartSizeOption(size) + " " + container + " mc cp" + t.Resolve + checksum + " " + remote.Quote(file) + " " + remote.Quote("temporary/"+t.Storage.Bucket+path.Dir(file)+"/")
		}
		uploaded = func() bool { return t.HasObject(ctx, file, size) }
	}
	return retryUpload(ctx, t.HTTP.Sleep, uploaded, func(checksum string) error {
		left, err := timeout()
		if err != nil {
			return err
		}
		_, err = t.run(ctx, remote.Opts{Timeout: left}, command(checksum))
		return err
	})
}

// retryUpload is retryMinioClientUpload(). An upload can fail after the object is complete, so each failure checks the bucket.
func retryUpload(ctx context.Context, sleep func(context.Context, time.Duration) error, uploaded func() bool, upload func(checksum string) error) error {
	checksum, delays := "", retryDelays
	for {
		err := upload(checksum)
		if err == nil || ctx.Err() == nil && uploaded() {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if checksum == "" && strings.Contains(strings.ToLower(err.Error()), ChecksumRequired) {
			checksum = ChecksumOption
			continue
		}
		if len(delays) == 0 || Code(err) == TimeoutCode {
			return err
		}
		if err := sleep(ctx, delays[0]); err != nil {
			return err
		}
		delays = delays[1:]
		if uploaded() {
			return nil
		}
	}
}

// HasObject reports an object of this size in the bucket. An error counts as false.
func (t *Transfer) HasObject(ctx context.Context, key string, size int64) bool {
	out, err := t.run(ctx, remote.Opts{IgnoreErrors: true, Timeout: statTimeout, MaxAttempts: 1},
		"docker exec "+remote.Quote(t.Container)+" mc stat --json"+t.Resolve+" "+remote.Quote("temporary/"+t.Storage.Bucket+"/"+strings.TrimLeft(key, "/")))
	if err != nil {
		return false
	}
	var stat struct {
		Status, Type string
		Size         json.Number
	}
	return json.Unmarshal([]byte(out.Text), &stat) == nil && stat.Status == "success" && stat.Type == "file" && stat.Size.String() == strconv.FormatInt(size, 10)
}

// Code is the exit code of a failed remote command, or 0.
func Code(err error) int {
	if failure, ok := errors.AsType[*remote.Error](err); ok {
		return failure.Code
	}
	return 0
}

// FileMount is dockerReadOnlyFileMountOption(): a missing file fails and does not become a directory.
func FileMount(source, target string) string {
	return "--mount " + remote.Quote("type=bind,source="+source+",target="+target+",readonly")
}

// deleteError has the text that PHP shows. Its cause names the reason.
type deleteError struct {
	message string
	cause   error
}

func (e *deleteError) Error() string { return e.message }
func (e *deleteError) Unwrap() error { return e.cause }

// Reason is the text of an error that DeleteCopies gives for the user.
func Reason(err error) (text string, ok bool) {
	if failure := (*deleteError)(nil); errors.As(err, &failure) {
		return failure.message, true
	}
	return ErrNoStorage.Error(), errors.Is(err, ErrNoStorage)
}

// DeleteObjects is deleteBackupsS3(): it removes files from the storage. A file that is gone counts as removed.
func (s *Storage) DeleteObjects(ctx context.Context, d *live.Deps, files []string) error {
	if !s.IsS3() {
		return s.deleteFiles(ctx, d, files)
	}
	message := "One or more S3 backup files could not be deleted."
	if s.Unreadable {
		return &deleteError{message, errors.New("The payload is invalid.")}
	}
	for _, file := range files {
		if _, err := d.HTTP.S3(ctx, s.Storage, "DeleteObject", strings.TrimLeft(file, "/"), nil, nil); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return &deleteError{message, err}
		}
	}
	return nil
}

func (s *Storage) deleteFiles(ctx context.Context, d *live.Deps, files []string) error {
	storage, err := s.Files(ctx, d)
	if err == nil {
		defer storage.Close()
		err = storage.Delete(ctx, files)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return &deleteError{"One or more backup files could not be deleted from the " + storageprobe.Label(s.Type) + " storage.", err}
	}
	return nil
}
