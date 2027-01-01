// Package nodefiles reads and changes files in the containers of a cluster workload. It ports
// App\Services\ContainerFilesystemService for a Node: each command runs through workload.exec.v1 with nodeexec.
package nodefiles

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"app/internal/containerfiles"
	"app/internal/dockerconf"
	"app/internal/nodeexec"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
)

const (
	// MaxWriteSize is ContainerFilesystemService::MAX_NODE_WRITE_SIZE.
	MaxWriteSize = 40 * 1024
	// MaxDownloadSize is ContainerFilesystemService::MAX_NODE_DOWNLOAD_SIZE.
	MaxDownloadSize = 512 * 1024
	// CommandTimeout is ContainerFilesystemService::NODE_COMMAND_TIMEOUT_SECONDS.
	CommandTimeout = 120 * time.Second
	// OutputLimit is RunNodeWorkloadCommand::OUTPUT_LIMIT_BYTES.
	OutputLimit = 1024 * 1024
)

// UnsafePath is a path with a character that a shell can run.
type UnsafePath struct{ Err error }

func (e *UnsafePath) Error() string { return e.Err.Error() }
func (e *UnsafePath) Unwrap() error { return e.Err }

// ShellUnavailable is ContainerShellUnavailableException: the container has no shell or no find and stat.
type ShellUnavailable struct{ Err error }

func (e *ShellUnavailable) Error() string { return e.Err.Error() }
func (e *ShellUnavailable) Unwrap() error { return e.Err }

// ExitError is a RuntimeException of a command that failed, with its exit code.
type ExitError struct {
	Message string
	Code    int
}

func (e *ExitError) Error() string { return e.Message }

// Filesystem is one container on a Node.
type Filesystem struct {
	Node      *models.Node
	Container string
	Now       func() time.Time
}

func (f *Filesystem) escape(path, label string) (string, error) {
	if err := dockerconf.ShellSafePath(path, label); err != nil {
		return "", &UnsafePath{err}
	}
	return remote.Quote(path), nil
}

// run is ContainerFilesystemService::run() for a Node.
func (f *Filesystem) run(ctx context.Context, inner string) (string, error) {
	result, err := nodeexec.Run(ctx, f.Now, f.Node, f.Container, []string{"sh", "-c", inner}, CommandTimeout)
	if err != nil {
		return "", err
	}
	if result.TimedOut {
		return "", errors.New("The command in the container timed out.")
	}
	if result.Truncated {
		return "", errors.New("The output is larger than the " + phpvalue.FormatBytes(OutputLimit) + " that a cluster container returns.")
	}
	if result.ExitCode == nil || *result.ExitCode != 0 {
		message := strings.TrimSpace(result.Error)
		if message == "" {
			message = strings.TrimSpace(string(result.Output))
		}
		if message == "" {
			message = "The command in the container failed."
		}
		code := 0
		if result.ExitCode != nil {
			code = *result.ExitCode
		}
		return "", &ExitError{Message: phpvalue.Shorten(message, 500), Code: code}
	}
	return string(result.Output), nil
}

func (f *Filesystem) change(ctx context.Context, path, label string, script func(escaped string) string) error {
	escaped, err := f.escape(path, label)
	if err != nil {
		return err
	}
	_, err = f.run(ctx, script(escaped))
	return err
}

// List is ContainerFilesystemService::list() for a Node. A command that fails without 126 or 127 lists as an empty folder.
func (f *Filesystem) List(ctx context.Context, path string) ([]containerfiles.Entry, error) {
	escaped, err := f.escape(path, "list path")
	if err != nil {
		return nil, err
	}
	const format = "%F\t%s\t%Y\t%a\t%U\t%G\t%n"
	raw, err := f.run(ctx, "command -v find >/dev/null && command -v stat >/dev/null || exit 127; "+
		"cd "+escaped+" 2>/dev/null || exit 0; "+
		`find . ! -name . -prune -exec stat -c "`+format+`" -- {} + 2>/dev/null; exit 0`)
	if err != nil {
		if failed, ok := errors.AsType[*ExitError](err); ok && (failed.Code == 126 || failed.Code == 127) {
			return nil, &ShellUnavailable{err}
		}
		return []containerfiles.Entry{}, nil
	}
	return containerfiles.ParseListing(raw), nil
}

// Read is ContainerFilesystemService::read() for a Node.
func (f *Filesystem) Read(ctx context.Context, path string) (string, error) {
	escaped, err := f.escape(path, "read path")
	if err != nil {
		return "", err
	}
	raw, err := f.run(ctx, "[ -f "+escaped+" ] && [ -r "+escaped+" ] || exit 1; "+
		"sz=$(stat -Lc %s -- "+escaped+") || exit 1; "+
		fmt.Sprintf(`if [ "$sz" -gt %d ]; then echo TOOBIG; exit 0; fi; `, MaxWriteSize)+
		"if [ -s "+escaped+" ] && ! grep -qI '' -- "+escaped+"; then echo BINARY; exit 0; fi; "+
		"echo OK; base64 -- "+escaped+" || exit 1")
	if err != nil {
		return "", err
	}
	status, payload, found := strings.Cut(raw, "\n")
	if !found {
		status = phpvalue.Trim(status)
	}
	if status == "TOOBIG" || status == "BINARY" {
		return "", containerfiles.ErrNotEditable
	}
	content, err := base64.StdEncoding.DecodeString(strings.Map(func(r rune) rune {
		if strings.ContainsRune(" \n\r\t", r) {
			return -1
		}
		return r
	}, phpvalue.Trim(payload)))
	if err != nil || status != "OK" || len(content) > MaxWriteSize {
		return "", containerfiles.ErrUnreadable
	}
	if strings.ContainsRune(string(content), 0) {
		return "", containerfiles.ErrNotEditable
	}
	return string(content), nil
}

// Write is ContainerFilesystemService::write() for a Node.
func (f *Filesystem) Write(ctx context.Context, path, content string) error {
	if len(content) > MaxWriteSize {
		return errors.New("Files larger than " + phpvalue.FormatBytes(MaxWriteSize) + " cannot be saved in a cluster container.")
	}
	return f.change(ctx, path, "write path", func(escaped string) string {
		return "echo " + base64.StdEncoding.EncodeToString([]byte(content)) + " | base64 -d > " + escaped
	})
}

func (f *Filesystem) MakeDirectory(ctx context.Context, path string) error {
	return f.change(ctx, path, "mkdir path", func(p string) string { return "mkdir -p -- " + p })
}

func (f *Filesystem) CreateFile(ctx context.Context, path string) error {
	return f.change(ctx, path, "create file path", func(p string) string { return "[ -e " + p + " ] || : > " + p })
}

var octalMode = regexp.MustCompile(`\A[0-7]{3,4}\n?\z`)

func (f *Filesystem) Chmod(ctx context.Context, path, mode string) error {
	mode = phpvalue.Trim(mode)
	if !octalMode.MatchString(mode) {
		return containerfiles.Refusal("Invalid permission mode. Use octal like 644 or 0755.")
	}
	return f.change(ctx, path, "chmod path", func(p string) string { return "chmod " + mode + " -- " + p })
}

func (f *Filesystem) Rename(ctx context.Context, from, to string) error {
	source, err := f.escape(from, "rename source")
	if err != nil {
		return err
	}
	target, err := f.escape(to, "rename target")
	if err != nil {
		return err
	}
	_, err = f.run(ctx, "mv -- "+source+" "+target)
	return err
}

func (f *Filesystem) Delete(ctx context.Context, path string) error {
	return f.change(ctx, path, "delete path", func(p string) string { return "rm -rf -- " + p })
}

// DefaultRoot is ContainerFilesystemService::defaultRoot() for a Node: the working directory from pwd.
func (f *Filesystem) DefaultRoot(ctx context.Context) (string, error) {
	raw, err := f.run(ctx, "pwd")
	if err != nil {
		return "", err
	}
	dir := phpvalue.Trim(raw)
	if strings.HasPrefix(dir, "/") {
		return dir, nil
	}
	return "/", nil
}

// Upload is ContainerFilesystemService::upload() for a Node: the content goes in one write command.
func (f *Filesystem) Upload(ctx context.Context, local, path string) error {
	escaped, err := f.escape(path, "upload path")
	if err != nil {
		return err
	}
	info, err := os.Stat(local)
	if err != nil {
		return err
	}
	if info.Size() > MaxWriteSize {
		return errors.New("Files larger than " + phpvalue.FormatBytes(MaxWriteSize) + " cannot be uploaded to a cluster container.")
	}
	content, err := os.ReadFile(local)
	if err != nil {
		return err
	}
	_, err = f.run(ctx, "echo "+base64.StdEncoding.EncodeToString(content)+" | base64 -d > "+escaped)
	return err
}

// DownloadInfo is ContainerFilesystemService::downloadInfo() for a Node.
func (f *Filesystem) DownloadInfo(ctx context.Context, path string) (directory bool, size int64, err error) {
	escaped, err := f.escape(path, "download path")
	if err != nil {
		return false, 0, err
	}
	raw, err := f.run(ctx, "if [ -d "+escaped+` ]; then echo "dir $(du -sk `+escaped+` | cut -f1)"; `+
		"elif [ -f "+escaped+` ]; then echo "file $(stat -L -c %s `+escaped+`)"; fi`)
	if err != nil {
		return false, 0, err
	}
	kind, number, _ := strings.Cut(phpvalue.Trim(raw), " ")
	if (kind != "dir" && kind != "file") || !digits.MatchString(number) {
		return false, 0, containerfiles.ErrNotFound
	}
	size, _ = strconv.ParseInt(number, 10, 64)
	if kind == "dir" {
		size *= 1024
	}
	return kind == "dir", size, nil
}

var digits = regexp.MustCompile(`\A[0-9]+\z`)

// DownloadFromNode is ContainerFilesystemService::downloadFromNode(): the content of a file, or of a folder as
// .tar.gz, base64 in the output of one command, limited to MaxDownloadSize.
func (f *Filesystem) DownloadFromNode(ctx context.Context, path string, directory bool) ([]byte, error) {
	escaped, err := f.escape(path, "download path")
	if err != nil {
		return nil, err
	}
	script := "base64 -- " + escaped
	if directory {
		script = "exec 3>&1; status=$({ { tar czf - -C " + escaped + " .; echo $? >&4; } | base64 >&3; } 4>&1); exit \"$status\""
	}
	raw, err := f.run(ctx, script)
	if err != nil {
		return nil, err
	}
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, raw)
	content, err := base64.StdEncoding.DecodeString(cleaned)
	if err != nil || len(content) > MaxDownloadSize {
		what := "this file"
		if directory {
			what = "this folder"
		}
		return nil, errors.New("Could not download " + what + ". Cluster containers allow downloads up to " + phpvalue.FormatBytes(MaxDownloadSize) + ".")
	}
	return content, nil
}

// Browse lists a folder of a Node container. A container without a shell or find and stat is reported as unavailable.
func (f *Filesystem) Browse(ctx context.Context, path string) (entries []containerfiles.Entry, unavailable bool, err error) {
	entries, err = f.List(ctx, path)
	if err == nil {
		if entries == nil {
			entries = []containerfiles.Entry{}
		}
		return entries, false, nil
	}
	if _, ok := errors.AsType[*ShellUnavailable](err); ok {
		return []containerfiles.Entry{}, true, nil
	}
	return nil, false, err
}
