package stopping

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"app/internal/remote"
)

var engineVersion = regexp.MustCompile(`(\d+)\.(\d+)(?:\.(\d+))?`)

// StopCommand is dockerStopCommand(). containers is a list of quoted names.
func StopCommand(timeout int, containers, dockerVersion string) string {
	flag := "--time"
	if match := engineVersion.FindStringSubmatch(dockerVersion); match != nil {
		// Docker 28 renamed the option.
		if major, err := strconv.Atoi(match[1]); err == nil && major >= 28 {
			flag = "--timeout"
		}
	}
	return fmt.Sprintf("docker stop %s=%d %s", flag, timeout, containers)
}

// RemoveCommand is dockerRemoveCommand(): it also succeeds when the container does not exist.
func RemoveCommand(container string) string {
	return IgnoringError("docker rm -f "+remote.Quote(container), "No such container:")
}

// RemoveTimedOut is the output of RemoveCommandWithTimeout when the container is still there after 60 seconds.
const RemoveTimedOut = "__COOLIFY_CONTAINER_REMOVE_TIMEOUT__"

// RemoveCommandWithTimeout is dockerRemoveCommandWithTimeout().
func RemoveCommandWithTimeout(container string) string {
	return "bash -c " + remote.Quote(fmt.Sprintf(`if command -v timeout >/dev/null 2>&1; then output=$(timeout -k 10s 60s docker rm -f %s 2>&1); exit_code=$?; else output=''; exit_code=124; fi; if [ "$exit_code" -eq 124 ]; then echo '`+RemoveTimedOut+`'; elif [ "$exit_code" -ne 0 ] && printf '%%s' "$output" | grep -q 'No such container:'; then exit 0; elif [ "$exit_code" -ne 0 ]; then printf '%%s\n' "$output" >&2; else printf '%%s\n' "$output"; fi; exit $exit_code`, remote.Quote(container)))
}

// IgnoringError is dockerCommandIgnoringError().
func IgnoringError(command, ignored string) string {
	return "bash -c " + remote.Quote(`{ errors=$({ `+command+`; } 2>&1 1>&3 3>&-); exit_code=$?; } 3>&1; if [ "$exit_code" -ne 0 ] && [ -n "$errors" ] && ! printf '%s\n' "$errors" | grep -Ev `+
		remote.Quote(ignored)+` | grep -q .; then exit 0; fi; if [ -z "$errors" ]; then exit $exit_code; fi; if [ "$exit_code" -ne 0 ]; then printf '%s\n' "$errors" >&2; else printf '%s\n' "$errors"; fi; exit $exit_code`)
}

// OwnerCommands is dockerPsByOwnerCommands(): it lists the containers of an application or a service.
// legacyFilters replace filters for containers without the UUID label.
func OwnerCommands(kind, uuid string, filters, legacyFilters []string, format string) []string {
	list := func(own []string, extra []string) string {
		command := "docker ps -a"
		for _, filter := range append(own, extra...) {
			command += " --filter " + remote.Quote(filter)
		}
		return command + " --format " + remote.Quote(format)
	}
	commands := []string{
		list([]string{"label=coolify." + kind + "Uuid=" + uuid}, filters),
		list([]string{"label=coolify." + kind + "Id", "label=com.docker.compose.project=" + uuid}, legacyFilters),
	}
	if kind == "application" {
		commands = append(commands, list([]string{"label=coolify.applicationId", "name=" + uuid}, legacyFilters))
	}
	return commands
}

// QuoteAll quotes each name for a shell and joins them.
func QuoteAll(names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = remote.Quote(name)
	}
	return strings.Join(quoted, " ")
}
