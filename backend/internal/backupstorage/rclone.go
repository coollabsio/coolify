package backupstorage

import (
	"cmp"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"app/internal/config"
	"app/internal/live"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/storageprobe"
	"app/models"
)

const (
	rclonePin    = "rclone/rclone:1.75.2@sha256:2687085f718d3c628f7fdfb77c52a1d344332aed543110bb88088f2c70d43eb5"
	rcloneConfig = "/tmp/rclone.conf"
	rcloneRemote = "storage"
	// rcloneKey is the fixed key of `rclone obscure`.
	rcloneKey = "9c935b48730a554d6bfd7c63c886a92bd390198eb8128afbf4de162b8b95f638"

	rcloneLifetime = 24 * time.Hour
	rcloneMargin   = 5 * time.Minute
)

// RcloneImage is RcloneTransfer::image(). The default image follows the registry setting of the instance.
func RcloneImage(ctx context.Context, d *live.Deps) (string, error) {
	images := config.Get().Images
	registry := images.Registry
	image := cmp.Or(images.Rclone, registry+"/"+rclonePin)
	rest, isDefault := strings.CutPrefix(image, registry+"/rclone/rclone:")
	if !isDefault {
		return image, nil
	}
	configured, err := models.Value[models.InstanceSettings, string](d.Write.Context(ctx), "docker_registry_url", "id=0 AND docker_registry_url NOT IN ('','0')")
	if errors.Is(err, sql.ErrNoRows) {
		configured, err = "docker.io", nil
	}
	return configured + "/rclone/rclone:" + rest, err
}

// Rclone is App\Services\RcloneTransfer: it copies files between a server and an SFTP, FTPS or WebDAV storage in a
// container on the server.
type Rclone struct{ *Transfer }

// Start runs the container with the host files (host path and container path), and writes the config of the storage to
// it. The container ends itself after the timeout, also when the job cannot remove it. 0 means no timeout.
func (r Rclone) Start(ctx context.Context, files [][2]string, timeout time.Duration) error {
	image, err := RcloneImage(ctx, r.Deps)
	if err != nil {
		return err
	}
	options := ""
	for _, file := range files {
		options += " " + FileMount(file[0], file[1])
	}
	if r.Network != "" {
		options += " --network " + remote.Quote(r.Network)
	}
	lifetime := rcloneLifetime
	if timeout > 0 {
		lifetime = timeout + rcloneMargin
	}
	if _, err := r.run(ctx, remote.Opts{Timeout: timeout}, r.RemoveCommand(), "docker run -d --rm --name "+remote.Quote(r.Container)+" --label coolify.type=rclone"+options+
		" --entrypoint sleep "+remote.Quote(image)+" "+strconv.Itoa(int(lifetime.Seconds()))+" >/dev/null"); err != nil {
		return err
	}
	config, err := r.Storage.rcloneConfig()
	if err != nil {
		return err
	}
	// The config goes through stdin, so the password is in no command line.
	command := r.sudo() + "docker exec -i " + remote.Quote(r.Container) + " sh -c " + remote.Quote("umask 077 && cat > "+rcloneConfig)
	return r.Remote.RunWithInput(ctx, r.Server, command, config, remote.Opts{DisableMultiplexing: true})
}

// Upload copies a file to the same path below the base path. rclone writes "<name>.<8 hex digits>.partial" first, so
// after a failure this deletes the partial files of this file, and no other file.
func (r Rclone) Upload(ctx context.Context, file string, timeout time.Duration) error {
	target, err := r.Storage.rclonePath(file)
	if err != nil {
		return err
	}
	_, err = r.run(ctx, remote.Opts{Timeout: timeout}, r.command("copyto", file, target))
	if err == nil || ctx.Err() != nil {
		return err
	}
	directory, name := rcloneRemote+":", strings.TrimPrefix(target, rcloneRemote+":")
	if i := strings.LastIndex(target, "/"); i >= 0 {
		directory, name = target[:i], target[i+1:]
	}
	partial := "/" + globCharacters.Replace(name) + "." + strings.Repeat("[0-9a-f]", 8) + ".partial"
	r.run(ctx, remote.Opts{IgnoreErrors: true},
		// An upload that timed out can still run in the container.
		"docker exec "+remote.Quote(r.Container)+" pkill -x rclone >/dev/null 2>&1 || true",
		r.command("delete", directory, "--max-depth", "1", "--include", partial))
	return err
}

var globCharacters = strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`, "]", `\]`, "{", `\{`, "}", `\}`)

// DownloadCommand downloads a file to target in the container.
func (r Rclone) DownloadCommand(file, target string) (string, error) {
	source, err := r.Storage.rclonePath(file)
	return r.command("copyto", source, target), err
}

func (r Rclone) RemoveCommand() string {
	return "docker rm -f " + remote.Quote(r.Container) + " >/dev/null 2>&1 || true"
}

func (r Rclone) command(arguments ...string) string {
	command := "docker exec " + remote.Quote(r.Container) + " rclone --config " + rcloneConfig + " --contimeout 15s"
	for _, argument := range arguments {
		command += " " + remote.Quote(argument)
	}
	return command
}

// rclonePath is rcloneRemotePath(): the file keeps its full local path below the base path or the base URL.
func (s *Storage) rclonePath(file string) (string, error) {
	file = strings.TrimLeft(file, "/")
	if s.Type != "webdav" {
		base, err := s.basePath()
		if err != nil {
			return "", err
		}
		if base != "" {
			file = base + "/" + file
		}
	}
	return rcloneRemote + ":" + file, nil
}

func (s *Storage) basePath() (string, error) {
	base := strings.TrimRight(storageprobe.EndpointPath(s.Endpoint), "/")
	if storageprobe.HasControlCharacters(base) {
		return "", errors.New("The storage path must not contain control characters.")
	}
	return base, nil
}

func (s *Storage) rcloneConfig() (string, error) {
	if s.keyError != nil {
		return "", s.keyError
	}
	endpoint, _ := phpvalue.ParseURL(s.Endpoint)
	host := strings.Trim(endpoint.Host, "[]")
	port := func(usual int) string {
		if endpoint.Port != 0 {
			usual = endpoint.Port
		}
		return strconv.Itoa(usual)
	}
	var options [][2]string
	switch s.Type {
	case "sftp":
		if s.hostKey == "" {
			return "", errors.New(storageprobe.HostKeyMissing)
		}
		// host_keys makes rclone refuse another host key, and offer only the algorithm of the saved key.
		options = [][2]string{{"type", "sftp"}, {"host", host}, {"port", port(22)}, {"shell_type", "none"}, {"host_keys", s.hostKey}}
	case "ftps":
		options = [][2]string{{"type", "ftp"}, {"host", host}, {"port", port(21)}, {"explicit_tls", "true"}}
	case "webdav":
		options = [][2]string{{"type", "webdav"}, {"url", s.Endpoint}, {"vendor", "other"}}
	default:
		return "", errors.New("S3 storages use the MinIO client.")
	}
	options = append(options, [2]string{"user", s.Key})
	if s.privateKey != "" {
		// rclone reads key_pem from one line, with \n for each line break.
		key := strings.Trim(strings.ReplaceAll(s.privateKey, "\r\n", "\n"), " \t\n\r\x00\v")
		options = append(options, [2]string{"key_pem", strings.ReplaceAll(key, "\n", `\n`)})
	} else {
		password, err := obscure(s.Secret)
		if err != nil {
			return "", err
		}
		options = append(options, [2]string{"pass", password})
	}
	config := "[" + rcloneRemote + "]\n"
	for _, option := range options {
		if storageprobe.HasControlCharacters(option[1]) {
			return "", fmt.Errorf("The storage %s must not contain control characters.", option[0])
		}
		config += option[0] + " = " + option[1] + "\n"
	}
	return config, nil
}

// obscure is `rclone obscure`: AES-CTR with a fixed key and a random IV.
func obscure(value string) (string, error) {
	key, err := hex.DecodeString(rcloneKey)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	out := make([]byte, aes.BlockSize+len(value))
	if _, err := rand.Read(out[:aes.BlockSize]); err != nil {
		return "", err
	}
	cipher.NewCTR(block, out[:aes.BlockSize]).XORKeyStream(out[aes.BlockSize:], []byte(value))
	return base64.RawURLEncoding.EncodeToString(out), nil
}
