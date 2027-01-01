// Package containerfiles reads and changes files in the containers of a resource. It ports
// App\Services\ContainerFilesystemService and App\Services\ResourceFileBrowser. The caller authorizes first.
package containerfiles

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/dockerconf"
	"app/internal/phpvalue"
	"app/internal/remote"
)

const (
	// maxInlineWrite is the size of a content that fits into one argument as base64.
	maxInlineWrite = 64 * 1024
	// MaxDownload is the largest file or uncompressed folder that a download streams.
	MaxDownload = 1024 * 1024 * 1024
	maxContent  = 5_242_880
	idleLimit   = 60 * time.Second
)

// capabilities are Linux capability names by bit number.
var capabilities = strings.Fields(`CHOWN DAC_OVERRIDE DAC_READ_SEARCH FOWNER FSETID KILL SETGID SETUID
 SETPCAP LINUX_IMMUTABLE NET_BIND_SERVICE NET_BROADCAST NET_ADMIN NET_RAW
 IPC_LOCK IPC_OWNER SYS_MODULE SYS_RAWIO SYS_CHROOT SYS_PTRACE SYS_PACCT
 SYS_ADMIN SYS_BOOT SYS_NICE SYS_RESOURCE SYS_TIME SYS_TTY_CONFIG MKNOD
 LEASE AUDIT_WRITE AUDIT_CONTROL SETFCAP MAC_OVERRIDE MAC_ADMIN SYSLOG
 WAKE_ALARM BLOCK_SUSPEND AUDIT_READ PERFMON BPF CHECKPOINT_RESTORE`)

// ErrShellUnavailable is ContainerShellUnavailableException.
type ErrShellUnavailable struct{ cause error }

func (e *ErrShellUnavailable) Error() string { return e.cause.Error() }
func (e *ErrShellUnavailable) Unwrap() error { return e.cause }

// Refusal is an error with a message for the user.
type Refusal string

func (r Refusal) Error() string { return string(r) }

// UnsafePath is the error for a path with a character that a shell can run.
type UnsafePath struct{ error }

func safePath(path, label string) error {
	if err := dockerconf.ShellSafePath(path, label); err != nil {
		return UnsafePath{err}
	}
	return nil
}

// ErrNotEditable and ErrUnreadable are the RuntimeExceptions of read().
var (
	ErrNotEditable = error(Refusal("File is not editable (binary or too large)."))
	ErrUnreadable  = error(Refusal("Could not read file."))
	ErrNotFound    = error(Refusal("File not found."))
)

// Filesystem is one container. With Helper, commands run in a short-lived container that shares the PID namespace of the
// target and reaches its files through /proc/1/root, for an image without a shell.
type Filesystem struct {
	Remote    *remote.Runner
	Server    *remote.Server
	Container string
	Helper    bool
	// Image is the helper image with its tag. Only Helper needs it.
	Image string

	identity *identity
}

type identity struct {
	user         string
	groups, caps []string
}

func (f *Filesystem) run(ctx context.Context, command string, seconds int) (string, error) {
	out, err := f.Remote.Run(ctx, f.Server, []string{withTimeout(command, seconds)}, remote.Opts{Timeout: time.Duration(seconds+15) * time.Second})
	return out.Text, err
}

func withTimeout(command string, seconds int) string {
	return "timeout -k 5s " + strconv.Itoa(seconds) + "s " + command
}

func (f *Filesystem) escape(path, label string) (string, error) {
	if err := safePath(path, label); err != nil {
		return "", err
	}
	if f.Helper {
		path = "/proc/1/root" + path
	}
	return remote.Quote(path), nil
}

func (f *Filesystem) shell(ctx context.Context, inner string) (string, error) {
	container := remote.Quote(f.Container)
	if !f.Helper {
		return "docker exec " + container + " sh -c " + remote.Quote(inner), nil
	}
	// The helper gets exactly the user, groups and capabilities of the target process: the kernel requires them to reach
	// /proc/1/root, and nothing more is given. Exit 126 means that the kernel denied the access.
	who, err := f.who(ctx)
	if err != nil {
		return "", err
	}
	options := []string{"--rm", "--pid container:" + container, "--user " + remote.Quote(who.user)}
	for _, group := range who.groups {
		options = append(options, "--group-add "+remote.Quote(group))
	}
	options = append(options, "--cap-drop ALL")
	for _, capability := range who.caps {
		options = append(options, "--cap-add "+capability)
	}
	options = append(options, "--security-opt no-new-privileges", "--network none", "--ipc none", "--read-only", "--log-driver none",
		"--pids-limit 64", "--label coolify.file-browser=true", "--entrypoint ''")
	return "docker run " + strings.Join(options, " ") + " " + remote.Quote(f.Image) + " sh -c " +
		remote.Quote("[ -x /proc/1/root/ ] || exit 126; "+inner), nil
}

func (f *Filesystem) who(ctx context.Context) (*identity, error) {
	if f.identity != nil {
		return f.identity, nil
	}
	out, err := f.Remote.Run(ctx, f.Server, []string{"cat /proc/$(docker inspect --format '{{.State.Pid}}' " + remote.Quote(f.Container) + ")/status"},
		remote.Opts{Timeout: 45 * time.Second})
	if err != nil {
		return nil, err
	}
	f.identity, err = parseStatus(out.Text)
	return f.identity, err
}

var (
	digits    = regexp.MustCompile(`\A[0-9]+\z`)
	hexDigits = regexp.MustCompile(`\A[0-9a-fA-F]{1,16}\z`)
)

func parseStatus(status string) (*identity, error) {
	fields := map[string][]string{}
	for line := range strings.SplitSeq(status, "\n") {
		key, value, _ := strings.Cut(line, ":")
		fields[strings.TrimSpace(key)] = strings.Fields(value)
	}
	at := func(key string, i int) string {
		if len(fields[key]) > i {
			return fields[key][i]
		}
		return ""
	}
	uid, gid, mask := at("Uid", 1), at("Gid", 1), at("CapPrm", 0)
	if !digits.MatchString(uid) || !digits.MatchString(gid) || !hexDigits.MatchString(mask) {
		return nil, Refusal("Could not read the user of the container process.")
	}
	out := &identity{user: uid + ":" + gid}
	for _, group := range fields["Groups"] {
		if digits.MatchString(group) && group != gid {
			out.groups = append(out.groups, group)
		}
	}
	bits, err := strconv.ParseUint(mask, 16, 64)
	if err != nil {
		return nil, err
	}
	for bit, name := range capabilities {
		if bits&(1<<bit) != 0 {
			out.caps = append(out.caps, name)
		}
	}
	return out, nil
}

// Entry is App\Data\FileEntry.
type Entry struct {
	Name, Type          string
	Size, Modified      int64
	Perms, Owner, Group string
}

func (e Entry) directory() bool { return e.Type == "dir" }

// List lists a folder. A docker exec that cannot start a shell gives an *ErrShellUnavailable. Another failure of docker
// exec lists as an empty folder.
func (f *Filesystem) List(ctx context.Context, path string) ([]Entry, error) {
	escaped, err := f.escape(path, "list path")
	if err != nil {
		return nil, err
	}
	// One stat call lists most folders. -prune -exec {} + includes hidden files and cannot overflow the argument limit.
	const format = "%F\t%s\t%Y\t%a\t%U\t%G\t%n"
	raw, err := f.exec(ctx, "command -v find >/dev/null && command -v stat >/dev/null || exit 127; "+
		"cd "+escaped+" 2>/dev/null || exit 0; "+
		`find . ! -name . -prune -exec stat -c "`+format+`" -- {} + 2>/dev/null; exit 0`)
	if failed, ok := errors.AsType[*remote.Error](err); ok {
		if f.Helper || failed.Code == 126 || failed.Code == 127 {
			return nil, &ErrShellUnavailable{err}
		}
		return nil, nil
	}
	if refused, ok := errors.AsType[Refusal](err); ok && f.Helper {
		return nil, &ErrShellUnavailable{refused}
	}
	if err != nil {
		return nil, err
	}
	return parseListing(raw), nil
}

// exec runs a script in the container for at most 30 seconds.
func (f *Filesystem) exec(ctx context.Context, inner string) (string, error) {
	command, err := f.shell(ctx, inner)
	if err != nil {
		return "", err
	}
	return f.run(ctx, command, 30)
}

// ParseListing is parseListing() for callers with another command runner, such as a Node container.
func ParseListing(raw string) []Entry { return parseListing(raw) }

func parseListing(raw string) []Entry {
	entries := []Entry{}
	for line := range strings.SplitSeq(phpvalue.Trim(raw), "\n") {
		parts := strings.SplitN(line, "\t", 7)
		var e Entry
		var kind, size, modified string
		switch len(parts) {
		case 7:
			kind, size, modified, e.Perms, e.Owner, e.Group, e.Name = parts[0], parts[1], parts[2], parts[3], parts[4], parts[5], parts[6]
		case 5:
			kind, size, modified, e.Perms, e.Name = parts[0], parts[1], parts[2], parts[3], parts[4]
		case 4:
			kind, size, modified, e.Name = parts[0], parts[1], parts[2], parts[3]
		default:
			continue
		}
		e.Name = strings.TrimPrefix(e.Name, "./")
		if e.Name == "" || e.Name == "." || e.Name == ".." {
			continue
		}
		e.Type, e.Size, e.Modified = entryType(kind), apiwrite.Int(size), apiwrite.Int(modified)
		e.Perms, e.Owner, e.Group = phpvalue.Trim(e.Perms), phpvalue.Trim(e.Owner), phpvalue.Trim(e.Group)
		entries = append(entries, e)
	}
	slices.SortStableFunc(entries, func(a, b Entry) int {
		if a.directory() != b.directory() {
			if a.directory() {
				return -1
			}
			return 1
		}
		return strings.Compare(phpvalue.ASCIILower(a.Name), phpvalue.ASCIILower(b.Name))
	})
	return entries
}

func entryType(raw string) string {
	t := phpvalue.ASCIILower(phpvalue.Trim(raw))
	switch {
	case t == "dir" || strings.Contains(t, "directory"):
		return "dir"
	case t == "symlink" || strings.Contains(t, "symbolic link"):
		return "symlink"
	}
	return "file"
}

// Read returns an editable text file. The size check, the binary check and the content use one connection.
func (f *Filesystem) Read(ctx context.Context, path string) (string, error) {
	escaped, err := f.escape(path, "read path")
	if err != nil {
		return "", err
	}
	raw, err := f.exec(ctx, "[ -f "+escaped+" ] && [ -r "+escaped+" ] || exit 1; "+
		"sz=$(stat -Lc %s -- "+escaped+") || exit 1; "+
		fmt.Sprintf(`if [ "$sz" -gt %d ]; then echo TOOBIG; exit 0; fi; `, maxContent)+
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
		return "", ErrNotEditable
	}
	content, err := base64.StdEncoding.DecodeString(strings.Map(func(r rune) rune {
		if strings.ContainsRune(" \n\r\t", r) {
			return -1
		}
		return r
	}, phpvalue.Trim(payload)))
	if err != nil || status != "OK" || len(content) > maxContent {
		return "", ErrUnreadable
	}
	// BusyBox grep ignores -I, so a binary file can pass the check on the server.
	if strings.ContainsRune(string(content), 0) {
		return "", ErrNotEditable
	}
	return string(content), nil
}

// Write saves a text file. root is storage_path(): a large content is staged there.
func (f *Filesystem) Write(ctx context.Context, path, content, root string) error {
	if len(content) > maxInlineWrite {
		if err := safePath(path, "write path"); err != nil {
			return err
		}
		directory := filepath.Join(root, "app", "tmp")
		if err := os.MkdirAll(directory, 0o755); err != nil {
			return err
		}
		staged, err := os.CreateTemp(directory, "write-")
		if err != nil {
			return err
		}
		defer os.Remove(staged.Name())
		_, err = staged.WriteString(content)
		// PHP writes the file with the mode 0644, and docker cp keeps the mode.
		if err = errors.Join(err, staged.Chmod(0o644), staged.Close()); err != nil {
			return err
		}
		return f.Upload(ctx, staged.Name(), path)
	}
	return f.change(ctx, path, "write path", func(escaped string) string {
		return "echo " + base64.StdEncoding.EncodeToString([]byte(content)) + " | base64 -d > " + escaped
	})
}

func (f *Filesystem) change(ctx context.Context, path, label string, script func(escaped string) string) error {
	escaped, err := f.escape(path, label)
	if err == nil {
		_, err = f.exec(ctx, script(escaped))
	}
	return err
}

func (f *Filesystem) MakeDirectory(ctx context.Context, path string) error {
	return f.change(ctx, path, "mkdir path", func(p string) string { return "mkdir -p -- " + p })
}

// CreateFile never empties an existing file.
func (f *Filesystem) CreateFile(ctx context.Context, path string) error {
	return f.change(ctx, path, "create file path", func(p string) string { return "[ -e " + p + " ] || : > " + p })
}

var octalMode = regexp.MustCompile(`\A[0-7]{3,4}\n?\z`)

func (f *Filesystem) Chmod(ctx context.Context, path, mode string) error {
	mode = phpvalue.Trim(mode)
	if !octalMode.MatchString(mode) {
		return Refusal("Invalid permission mode. Use octal like 644 or 0755.")
	}
	return f.change(ctx, path, "chmod path", func(p string) string { return "chmod " + mode + " -- " + p })
}

func (f *Filesystem) Rename(ctx context.Context, from, to string) error {
	source, err := f.escape(from, "rename source")
	if err != nil {
		return err
	}
	return f.change(ctx, to, "rename target", func(p string) string { return "mv -- " + source + " " + p })
}

func (f *Filesystem) Delete(ctx context.Context, path string) error {
	return f.change(ctx, path, "delete path", func(p string) string { return "rm -rf -- " + p })
}

// DefaultRoot is the working directory of the container.
func (f *Filesystem) DefaultRoot(ctx context.Context) (string, error) {
	out, err := f.Remote.Run(ctx, f.Server, []string{withTimeout("docker inspect --format '{{.Config.WorkingDir}}' "+remote.Quote(f.Container), 30)},
		remote.Opts{IgnoreErrors: true, Timeout: 45 * time.Second})
	if err != nil || out.Text == "" {
		return "/", err
	}
	return out.Text, nil
}

var stagingDirectory = regexp.MustCompile(`\A/tmp/coolify-upload-[A-Za-z0-9]{10}\z`)

// Upload copies a local file into the container. Its staging directory on the server comes from mktemp, so other users of
// the server cannot read the file or replace it.
func (f *Filesystem) Upload(ctx context.Context, local, path string) (err error) {
	if err := safePath(path, "upload path"); err != nil {
		return err
	}
	out, err := f.Remote.Run(ctx, f.Server, []string{"mktemp -d /tmp/coolify-upload-XXXXXXXXXX"}, remote.Opts{NoSudo: true})
	if err != nil {
		return err
	}
	if !stagingDirectory.MatchString(out.Text) {
		return Refusal("Could not create a temporary upload directory on the server.")
	}
	defer func() {
		_, _ = f.Remote.Run(context.WithoutCancel(ctx), f.Server, []string{"rm -rf " + remote.Quote(out.Text)}, remote.Opts{IgnoreErrors: true})
	}()
	staged := out.Text + "/upload"
	if _, err := f.Remote.Upload(ctx, f.Server, local, staged, remote.Opts{}); err != nil {
		return err
	}
	_, err = f.run(ctx, "docker cp "+remote.Quote(staged)+" "+remote.Quote(f.Container)+":"+remote.Quote(path), 300)
	return err
}

// DownloadInfo tells whether a path is a folder and its size. Only a folder and a regular file can be downloaded: a named
// pipe or a device may never end.
func (f *Filesystem) DownloadInfo(ctx context.Context, path string) (directory bool, size int64, err error) {
	escaped, err := f.escape(path, "download path")
	if err != nil {
		return false, 0, err
	}
	raw, err := f.exec(ctx, "if [ -d "+escaped+` ]; then echo "dir $(du -sk `+escaped+` | cut -f1)"; `+
		"elif [ -f "+escaped+` ]; then echo "file $(stat -L -c %s `+escaped+`)"; fi`)
	if err != nil {
		return false, 0, err
	}
	kind, number, _ := strings.Cut(raw, " ")
	if kind != "dir" && kind != "file" || !digits.MatchString(number) {
		return false, 0, ErrNotFound
	}
	if size = apiwrite.Int(number); kind == "dir" {
		size *= 1024
	}
	return kind == "dir", size, nil
}

func (f *Filesystem) downloadCommand(ctx context.Context, path string, directory bool) (string, error) {
	escaped, err := f.escape(path, "download path")
	if err != nil {
		return "", err
	}
	script := "cat -- " + escaped
	if directory {
		script = "tar czf - -C " + escaped + " ."
	}
	if f.Helper {
		return f.shell(ctx, script)
	}
	return "docker exec " + remote.Quote(f.Container) + " " + script, nil
}

// Stream pipes a file, or a folder as .tar.gz, to w. The target can change after DownloadInfo, so the stream ends when it is
// idle for too long or passes MaxDownload.
func (f *Filesystem) Stream(ctx context.Context, path string, directory bool, w io.Writer) error {
	command, err := f.downloadCommand(ctx, path, directory)
	if err != nil {
		return err
	}
	if f.Server.IsNonRoot() {
		command = remote.SudoLines([]string{command}, f.Server.User)[0]
	}
	_, _, err = f.Remote.Pipe(ctx, f.Server, command, w, remote.PipeOpts{Script: true, Idle: idleLimit, MaxBytes: MaxDownload})
	return err
}
