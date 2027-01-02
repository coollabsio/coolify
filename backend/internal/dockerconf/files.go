package dockerconf

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"

	"go.laravel.com/crypt"
)

// fileStates prints the number and the state of each path. It is LocalFileVolume::REMOTE_FILE_STATE_SCRIPT.
const fileStates = `i=0
for path in "$@"; do
    i=$((i + 1))
    if [ -L "$path" ]; then
        if [ -f "$path" ]; then state=file; else state=other; fi
    elif [ -f "$path" ]; then
        state=file
    elif [ -d "$path" ]; then
        state=directory
        if entries=$(ls -A "$path" 2>/dev/null); then
            if [ -z "$entries" ]; then state=empty-directory; fi
        fi
    elif [ -e "$path" ]; then
        state=other
    else
        state=missing
    fi
    printf "%s:%s\n" "$i" "$state"
done`

// confinement is LocalFileVolume::REMOTE_PATH_CONFINEMENT_SCRIPT.
const confinement = `resolve() {
    path=$1
    rest=
    case $path in /*) ;; *) return 1 ;; esac
    while [ ! -e "$path" ]; do
        if [ -L "$path" ]; then return 1; fi
        rest=/${path##*/}$rest
        path=${path%/*}
        [ -n "$path" ] || path=/
    done
    case "$rest/" in */./*|*/../*) return 1 ;; esac
    path=$(readlink -f "$path") || return 1
    printf "%s\n" "${path%/}$rest"
}
base=$(resolve "$1") || exit 1
target=$(resolve "$2") || exit 1
case $target in "$base"|"$base"/*) echo OK ;; *) echo NOK ;; esac`

const (
	binaryPlaceholder = "[binary file]"
	largePlaceholder  = "[file too large to display]"
)

// Files writes the content files of one resource on a server.
type Files struct {
	Remote *remote.Runner
	Queue  apiwrite.Dispatcher
	Crypt  *crypt.Encrypter // Reads the content.
	Server *remote.Server
	// Directories are contentBaseDirectories(): the working directory first, then the directory of "./" sources.
	Directories []string
	// Bind is composeBindHostPath(). It gives false for a file that the Compose file does not mount. Nil means that
	// the resource has no Compose file.
	Bind func(ctx context.Context, volume *models.LocalFileVolume) (path string, ok bool, err error)
	// PullRequest is the preview that owns the files, 0 for the resource itself.
	PullRequest int64
}

// target is one content file and its place on the server.
type target struct {
	volume    *models.LocalFileVolume
	path      string
	directory string // The resource directory that contains the path, or empty.
	bind      bool
}

// hasContentToWrite is LocalFileVolume::hasContentToWrite().
func (f Files) hasContentToWrite(volume *models.LocalFileVolume) bool {
	content := volume.Content.Text(f.Crypt)
	return !volume.IsDirectory && !volume.IsHostFile && !volume.IsDetached() && !volume.IsBasedOnGit && content != binaryPlaceholder && content != largePlaceholder
}

func (f Files) target(ctx context.Context, volume *models.LocalFileVolume) (target, error) {
	if f.Bind != nil {
		if host, ok, err := f.Bind(ctx, volume); err != nil || ok {
			t := target{volume: volume, path: host, bind: true}
			if err == nil {
				t.directory = f.containing(host)
			}
			return t, err
		}
	}
	host, directory, err := HostPath(f.Directories, PreviewStoragePath(f.Directories[0], volume, f.PullRequest))
	return target{volume: volume, path: host, directory: directory}, err
}

func (f Files) containing(host string) string {
	for _, directory := range f.Directories {
		if directory, err := NormalizePath(directory); err == nil && (host == directory || strings.HasPrefix(host, directory+"/")) {
			return directory
		}
	}
	return ""
}

func (f Files) run(ctx context.Context, ignore bool, commands ...string) (string, error) {
	out, err := f.Remote.Run(ctx, f.Server, commands, remote.Opts{IgnoreErrors: ignore})
	return out.Text, err
}

var stateLine = regexp.MustCompile(`^(\d+):([a-z-]+)$`)

// states gives the state of each path with one command. A path without a state in the output is "unknown".
func (f Files) states(ctx context.Context, paths ...string) ([]string, error) {
	command := "sh -c " + remote.Quote(fileStates) + " sh"
	states := make([]string, len(paths))
	for i, path := range paths {
		command += " " + remote.Quote(path)
		states[i] = "unknown"
	}
	out, err := f.run(ctx, true, command)
	if err != nil {
		return nil, err
	}
	for line := range strings.SplitSeq(out, "\n") {
		if match := stateLine.FindStringSubmatch(phpvalue.Trim(line)); match != nil {
			if n, err := strconv.Atoi(match[1]); err == nil && n > 0 && n <= len(paths) {
				states[n-1] = match[2]
			}
		}
	}
	return states, nil
}

// Ensure is EnsureContentFilesOnServer: it writes each content file that is missing on the server. log gets a line and
// its stream, stdout or stderr, and never file content.
func (f Files) Ensure(ctx context.Context, volumes []*models.LocalFileVolume, log func(message, stream string)) (written int, err error) {
	var targets []target
	var paths []string
	for _, volume := range volumes {
		if !f.hasContentToWrite(volume) {
			continue
		}
		t, err := f.target(ctx, volume)
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		if err != nil {
			log("Warning: "+plainText(err.Error()), "stderr")
			continue
		}
		targets, paths = append(targets, t), append(paths, t.path)
	}
	if len(targets) == 0 {
		return 0, nil
	}
	states, err := f.states(ctx, paths...)
	if err != nil {
		return 0, err
	}
	var missing []target
	for i, t := range targets {
		mount := phpvalue.OrEmpty(t.volume.MountPath)
		switch states[i] {
		case "missing", "empty-directory":
			missing = append(missing, t)
		case "file":
		case "directory":
			log(fmt.Sprintf("Warning: A directory that is not empty is at %s on the server. Coolify did not write the configuration file for %s. Remove the directory on the server, then start the resource again.", t.path, mount), "stderr")
		case "other":
			log(fmt.Sprintf("Warning: A symbolic link or a special file is at %s on the server. Coolify did not write the configuration file for %s.", t.path, mount), "stderr")
		default:
			log(fmt.Sprintf("Warning: Coolify cannot check the configuration file %s on the server.", t.path), "stderr")
		}
	}
	switch len(missing) {
	case 0:
		return 0, nil
	case 1:
		log("Writing 1 missing configuration file.", "stdout")
	default:
		log(fmt.Sprintf("Writing %d missing configuration files.", len(missing)), "stdout")
	}
	for _, t := range missing {
		err := f.write(ctx, t)
		if ctx.Err() != nil {
			return written, ctx.Err()
		}
		if err != nil {
			log(fmt.Sprintf("Warning: Coolify cannot write the configuration file %s: %s", t.path, plainText(err.Error())), "stderr")
			continue
		}
		written++
	}
	return written, nil
}

var spaces = regexp.MustCompile(`[\s\v]+`)

func plainText(message string) string {
	return phpvalue.Trim(spaces.ReplaceAllString(apiwrite.StripTags(strings.ReplaceAll(message, "<br>", " ")), " "))
}

// confine is resolvedStoragePath(): it refuses a path that a symbolic link takes to another place.
func (f Files) confine(ctx context.Context, t target) error {
	if t.directory != "" {
		return f.AssertConfined(ctx, t.directory, t.path)
	}
	if t.bind {
		return nil
	}
	return f.AssertNoSymlink(ctx, t.path)
}

// AssertConfined is LocalFileVolume::assertRemotePathIsConfined().
func (f Files) AssertConfined(ctx context.Context, directory, path string) error {
	out, err := f.run(ctx, true, "sh -c "+remote.Quote(confinement)+" sh "+remote.Quote(directory)+" "+remote.Quote(path))
	if err == nil && phpvalue.Trim(out) != "OK" {
		err = errors.New("Invalid storage path: resolved path must stay inside the resource configuration directory.")
	}
	return err
}

// AssertNoSymlink is LocalFileVolume::assertRemotePathIsNotSymlink().
func (f Files) AssertNoSymlink(ctx context.Context, path string) error {
	out, err := f.run(ctx, false, "test -L "+remote.Quote(path)+" && echo LINK || echo OK")
	if err == nil && phpvalue.Trim(out) != "OK" {
		err = fmt.Errorf("%s is a symbolic link on the server. Coolify does not write a file through a symbolic link. Remove the link or use another path.", path)
	}
	return err
}

// write is saveStorageOnServer() for a file. A placeholder is not file content: it keeps the file on the server.
func (f Files) write(ctx context.Context, t target) error {
	if err := f.confine(ctx, t); err != nil {
		return err
	}
	states, err := f.states(ctx, t.path)
	if err != nil {
		return err
	}
	quoted := remote.Quote(t.path)
	commands := []string{"mkdir -p " + remote.Quote(path.Dir(t.path)) + " > /dev/null 2>&1 || true"}
	replaces := false
	switch state := states[0]; state {
	case "unknown":
		return fmt.Errorf("Coolify cannot check the file %s on the server.", t.path)
	case "other":
		return fmt.Errorf("A symbolic link or a special file is at %s on the server. Coolify did not write the file.", t.path)
	case "directory", "empty-directory":
		// Docker creates a missing bind source as an empty directory. Files on the server are never deleted.
		if t.directory == "" || state != "empty-directory" {
			return fmt.Errorf("The following file is a directory on the server, but you are trying to mark it as a file: %s<br><br>Please delete the directory on the server or mark it as directory.", t.path)
		}
		replaces = true
		commands = append(commands, "rmdir "+quoted)
	}
	content := t.volume.Content.Text(f.Crypt)
	placeholder := content == binaryPlaceholder || content == largePlaceholder
	switch {
	case placeholder && states[0] == "file":
	case placeholder || content == "":
		commands = append(commands, "touch "+quoted)
	default:
		commands = append(commands, "echo '"+base64.StdEncoding.EncodeToString([]byte(content))+"' | base64 -d | tee "+quoted+" > /dev/null")
	}
	// a+rx does not follow the umask of the server, so a container user that is not root can read the file.
	commands = append(commands, "chmod a+rx "+quoted)
	commands = append(commands, ownership(t.volume, quoted)...)
	if _, err := f.run(ctx, false, commands...); err != nil || !replaces {
		return err
	}
	return f.Queue.Push(ctx, handoff.Job{Class: `App\Events\FileStorageChanged`, Args: handoff.Args{"teamId": f.Server.TeamID}})
}

func ownership(volume *models.LocalFileVolume, quoted string) (commands []string) {
	if owner := phpvalue.OrEmpty(volume.Chown); php.Truthy(owner) {
		commands = append(commands, "chown -- "+remote.Quote(owner)+" "+quoted)
	}
	if mode := phpvalue.OrEmpty(volume.Chmod); php.Truthy(mode) {
		commands = append(commands, "chmod -- "+remote.Quote(mode)+" "+quoted)
	}
	return commands
}
