// Package storageprobe is the connection test of App\Models\S3Storage for each storage type: it lists the
// directory, and on SFTP, FTPS and WebDAV it also writes and deletes a small file.
package storageprobe

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/url"
	"regexp"
	"strings"

	"app/internal/outbound"
	"app/internal/phpvalue"
)

// HostKeyMissing is S3Storage::SFTP_HOST_KEY_MISSING_MESSAGE.
const HostKeyMissing = "The SFTP host key of this storage is not saved yet. Validate the connection in the storage settings to save it."

var labels = map[string]string{"s3": "S3", "sftp": "SFTP", "ftps": "FTPS", "webdav": "WebDAV"}

// Label is BackupStorageType::label().
func Label(kind string) string { return labels[kind] }

// Schemes is BackupStorageType::endpointSchemes().
func Schemes(kind string) []string {
	switch kind {
	case "sftp", "ftps":
		return []string{kind}
	}
	return []string{"https", "http"}
}

// Storage is a storage with its decrypted login.
type Storage struct {
	outbound.Storage
	Type string
	// PrivateKey logs in to an SFTP server instead of the password in Secret.
	PrivateKey string
	// HostKey is the saved key of an SFTP server, as "ssh-ed25519 AAAA...". Without one, the test accepts the
	// key that the server presents.
	HostKey string
}

// Rule is the address check of the endpoint.
func (s Storage) Rule() outbound.Rule {
	rule := outbound.Rule{Schemes: Schemes(s.Type)}
	if parsed, ok := phpvalue.ParseURL(s.Endpoint); ok && s.UUID == "minio" && parsed.Host == "coolify-minio" {
		rule.TrustedHosts = []string{"coolify-minio"}
	}
	return rule
}

var controlCharacter = regexp.MustCompile(`[\x00-\x1f\x7f]`)

// HasControlCharacters is S3Storage::hasControlCharacters().
func HasControlCharacters(text string) bool { return controlCharacter.MatchString(text) }

// EndpointPath is the decoded path of an endpoint URL.
func EndpointPath(endpoint string) string {
	parsed, _ := phpvalue.ParseURL(endpoint)
	return rawDecode(parsed.Path)
}

// rawDecode is rawurldecode(): it keeps a % that starts no escape.
func rawDecode(text string) string {
	return escaped.ReplaceAllStringFunc(text, func(part string) string {
		decoded, err := url.PathUnescape(part)
		if err != nil {
			return part
		}
		return decoded
	})
}

var escaped = regexp.MustCompile(`%[0-9A-Fa-f]{2}`)

func (s Storage) basePath() (string, error) {
	path := strings.TrimRight(EndpointPath(s.Endpoint), "/")
	if HasControlCharacters(path) {
		return "", errors.New("The storage path must not contain control characters.")
	}
	return path, nil
}

// server is the host for messages, the address to connect to, and the port.
func (s Storage) server(ctx context.Context, client *outbound.Client) (host, address string, port int, err error) {
	target, err := client.Resolve(ctx, s.Rule(), s.Endpoint)
	if err != nil {
		return "", "", 0, err
	}
	parsed, _ := phpvalue.ParseURL(s.Endpoint)
	host, address = strings.Trim(parsed.Host, "[]"), target.Host
	for i, ip := range target.IPs {
		if i == 0 || ip.Is4() {
			address = ip.String()
		}
		if ip.Is4() {
			break
		}
	}
	return host, address, target.Port, nil
}

// disk is the part of a Flysystem adapter that the test needs. Its errors have the text of the adapter.
type disk interface {
	list() error
	// write creates the base directory and the file.
	write(name string) error
	remove(name string) error
	close()
}

// Run tests a storage that is not of type s3. hostKey is the key that a new SFTP server presented. accept saves it
// before the write test, and an error of it ends the test.
func Run(ctx context.Context, client *outbound.Client, s Storage, accept func(hostKey string) error) error {
	base, err := s.basePath()
	if err != nil {
		return err
	}
	d, err := open(ctx, client, s, base)
	if err != nil {
		return err
	}
	defer d.close()
	if err := d.list(); err != nil {
		return wrap("Unable to list contents for '', shallow listing\n\nReason: ", err)
	}
	if s.Type == "sftp" && s.HostKey == "" {
		if err := accept(d.(*sftpDisk).presented); err != nil {
			return err
		}
	}
	name := ".coolify-write-test-" + strings.ToLower(rand.Text()[:12])
	if err := d.write(name); err != nil {
		directory := `"` + base + `"`
		if base == "" {
			directory = "the login directory"
		}
		return wrap("Coolify cannot write to "+directory+" on the storage: ", err)
	}
	// Some servers allow uploads but not deletes. Backups still work there.
	_ = d.remove(name)
	return ctx.Err()
}

func open(ctx context.Context, client *outbound.Client, s Storage, base string) (fileDisk, error) {
	switch s.Type {
	case "sftp":
		host, address, port, err := s.server(ctx, client)
		if err != nil {
			return nil, err
		}
		return &sftpDisk{&sftpConnection{ctx: ctx, host: host, address: address, port: port, storage: s}, base}, nil
	case "ftps":
		host, address, port, err := s.server(ctx, client)
		if err != nil {
			return nil, err
		}
		return &ftpsDisk{ctx: ctx, host: host, address: address, port: port, user: s.Key, password: s.Secret, base: base}, nil
	case "webdav":
		if _, err := client.Resolve(ctx, s.Rule(), s.Endpoint); err != nil {
			return nil, err
		}
		return &webdavDisk{ctx, client, s}, nil
	}
	return nil, errors.New("unknown storage type")
}

// failure has the message of the outermost exception and the cause that decides the message for the user.
type failure struct {
	message string
	cause   error
}

func (f *failure) Error() string { return f.message }
func (f *failure) Unwrap() error { return f.cause }

func wrap(prefix string, err error) error { return &failure{prefix + err.Error(), err} }

// connectionFailed is SftpConnectionFailed, and hostKeyChanged is SftpHostKeyChanged.
type (
	connectionFailed struct{ message string }
	hostKeyChanged   struct{ host string }
)

func (e *connectionFailed) Error() string { return e.message }
func (e *hostKeyChanged) Error() string {
	return "The SSH host key of the SFTP server " + e.host + " changed. If you expect this change, for example after a reinstall of the server, reset the host key in the storage settings and validate the connection again."
}

// Friendly is S3Storage::toUserFriendlyConnectionException(). It returns the text for the user.
func Friendly(kind string, err error) string {
	if changed, ok := errors.AsType[*hostKeyChanged](err); ok {
		return changed.Error()
	}
	if failed, ok := errors.AsType[*connectionFailed](err); ok {
		return "Could not connect to the " + Label(kind) + " server: " + failed.Error()
	}
	message := strings.ToLower(err.Error())
	for _, part := range []string{"timed out", "timeout", "connection refused", "could not resolve", "curl error 28"} {
		if !strings.Contains(message, part) {
			continue
		}
		if kind == "s3" {
			return "Could not connect to the S3 endpoint within 15 seconds. Please verify the endpoint, bucket, credentials, region, and network/firewall settings."
		}
		return "Could not connect to the " + Label(kind) + " server within 15 seconds. Please verify the host, port, credentials, and network/firewall settings."
	}
	return err.Error()
}

func basicAuth(user, password string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))
}
