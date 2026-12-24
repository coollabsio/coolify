package dockerconf

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/handoff"
	"app/internal/remote"
)

const maxContentSize = 5_242_880 // LocalFileVolume::MAX_CONTENT_SIZE

// Save is LocalFileVolume::saveStorageOnServer() for one server and a storage that waits for its first write. When the
// server has a file at the path of a directory, adopted is the content of that file. The caller then stores the storage
// as a file.
func (f Files) Save(ctx context.Context, volume *apiwrite.Record) (adopted *string, err error) {
	if apiwrite.Bool(volume.Raw("is_host_file")) || volume.Raw("compose_status") == "detached" {
		return nil, nil
	}
	t, err := f.target(ctx, volume)
	if err != nil {
		return nil, err
	}
	directory := apiwrite.Bool(volume.Raw("is_directory"))
	content := volume.Text("content")
	placeholder := content == binaryPlaceholder || content == largePlaceholder
	if !directory && !placeholder {
		return nil, f.write(ctx, t)
	}
	if t.directory != "" || !directory {
		if err := f.confine(ctx, t); err != nil {
			return nil, err
		}
	}
	states, err := f.states(ctx, t.path)
	if err != nil {
		return nil, err
	}
	quoted := remote.Quote(t.path)
	var commands []string
	if directory {
		commands = []string{"mkdir -p " + quoted + " > /dev/null 2>&1 || true", "mkdir -p " + remote.Quote(f.Directories[0]) + " > /dev/null 2>&1 || true"}
	}
	commands = append(commands, "mkdir -p "+remote.Quote(path.Dir(t.path))+" > /dev/null 2>&1 || true")
	switch state := states[0]; {
	case state == "unknown":
		return nil, fmt.Errorf("Coolify cannot check the file %s on the server.", t.path)
	case directory && state == "file":
		text, err := f.read(ctx, quoted)
		if err != nil {
			return nil, err
		}
		return &text, f.Queue.Push(ctx, handoff.Job{Class: `App\Events\FileStorageChanged`, Args: handoff.Args{"teamId": f.Server.TeamID}})
	case directory && (state == "directory" || state == "empty-directory"):
	case directory:
		commands = append(commands, "mkdir -p "+quoted+" > /dev/null 2>&1 || true")
	case state != "file" && state != "missing":
		// A placeholder has no content that Coolify can write in the place of a directory.
		return nil, f.write(ctx, t)
	default:
		if state != "file" {
			commands = append(commands, "touch "+quoted)
		}
		commands = append(commands, "chmod a+rx "+quoted)
		commands = append(commands, ownership(volume, quoted)...)
	}
	_, err = f.run(ctx, false, commands...)
	return nil, err
}

var unprintable = regexp.MustCompile(`[\x00-\x08\x0B\x0C\x0E-\x1F]`)

// read gives the content of a file, or a placeholder for a large or a binary file.
func (f Files) read(ctx context.Context, quoted string) (string, error) {
	size, err := f.run(ctx, true, "stat -c%s "+quoted+" 2>/dev/null")
	if err != nil {
		return "", err
	}
	if n, _ := strconv.Atoi(php.TrimSpace(size)); n > maxContentSize {
		return largePlaceholder, nil
	}
	// The limit also holds for a file that grows after the check.
	text, err := f.run(ctx, true, fmt.Sprintf("head -c %d %s", maxContentSize+1, quoted))
	switch {
	case err != nil:
		return "", err
	case len(text) > maxContentSize:
		return largePlaceholder, nil
	case unprintable.MatchString(text):
		return binaryPlaceholder, nil
	}
	return text, nil
}

var unsafeBind = regexp.MustCompile("[\x00-\x1F\x7F`|&;<>]|\\$\\(")

// BindPath is normalizeUnixPath() for a bind source of a Compose file, which can contain more characters.
func BindPath(source string) (string, error) {
	if unsafeBind.MatchString(source) {
		return "", errors.New("Invalid path: unsafe resolved bind source.")
	}
	return normalize(source)
}

// ServiceBind is composeBindHostPath() for the storages of the named part of a service. directory holds the Compose
// file and the .env file. Only a source with a variable needs Docker Compose, the parser resolved the others.
func (f Files) ServiceBind(ctx context.Context, project, service, source, target string) (string, error) {
	directory := f.Directories[0]
	host := StoragePath(directory, source)
	if strings.Contains(source, "$") {
		output, err := f.run(ctx, false, "docker compose --project-directory "+remote.Quote(directory)+" --project-name "+remote.Quote(project)+
			" -f "+remote.Quote(directory+"/docker-compose.yml")+" --env-file "+remote.Quote(directory+"/.env")+" config --format json")
		if err != nil {
			return "", err
		}
		if host, err = compose.BindSource(output, service, target); err != nil {
			return "", err
		}
	}
	host, err := BindPath(host)
	if err == nil && (host == "/" || !strings.HasPrefix(host, "/")) {
		err = errors.New("Invalid storage path: the bind source must be an absolute path below the root directory.")
	}
	return host, err
}
