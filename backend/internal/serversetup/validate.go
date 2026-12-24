// Package serversetup checks that a server can run Coolify resources, and installs what is missing. It ports the
// validation methods of App\Models\Server, and InstallPrerequisites and InstallDocker of App\Actions\Server.
package serversetup

import (
	"context"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/remote"
	"app/internal/serverstate"
)

const (
	requiredDocker = 24 // constants.docker.minimum_required_version

	// UnsupportedSystem is Server::UNSUPPORTED_OS_MESSAGE.
	UnsupportedSystem = `Server OS type is not supported. See the <a target="_blank" class="underline" href="https://coolify.io/docs/start-with-self-hosted#2-supported-operating-systems">supported operating systems</a>. Amazon Linux 2 reached its end of life: use Amazon Linux 2023.`
)

// systems is SUPPORTED_OS. The systems of one group install packages in the same way.
var systems = []string{
	"ubuntu debian raspbian pop",
	"centos fedora rhel ol rocky amzn almalinux",
	"sles opensuse-leap opensuse-tumbleweed",
	"arch",
	"alpine",
}

// Setup is one server.
type Setup struct {
	Env    *serverstate.Env
	Server *serverstate.Server
	// Started gets the ID of the activity of an installation. It can be nil.
	Started func(activity int64)
}

func (s Setup) run(ctx context.Context, ignore bool, commands ...string) (remote.Output, error) {
	return s.Env.Remote.Run(ctx, s.Server.Server, commands, remote.Opts{IgnoreErrors: ignore})
}

// System is validateOS(): the group of the operating system, or "" when Coolify does not support it.
func (s Setup) System(ctx context.Context) (string, error) {
	out, err := s.run(ctx, false, "cat /etc/os-release")
	if err != nil {
		return "", err
	}
	return systemOf(out.Text), nil
}

func systemOf(release string) string {
	values := map[string]string{}
	for line := range strings.SplitSeq(release, "\n") {
		line = php.TrimSpace(line)
		name, value, found := strings.Cut(line, "=")
		if !found {
			value = line
		}
		values[name] = strings.NewReplacer(`"`, "", "'", "").Replace(php.Lower(value))
	}
	// Amazon Linux 2 has yum and no dnf.
	if values["ID"] == "amzn" && values["VERSION_ID"] == "2" {
		return ""
	}
	for _, id := range append([]string{values["ID"]}, strings.Split(values["ID_LIKE"], " ")...) {
		if id == "" || id == "0" {
			continue
		}
		var groups []string
		for _, group := range systems {
			if strings.Contains(group, id) {
				groups = append(groups, group)
			}
		}
		if len(groups) == 1 {
			return groups[0]
		}
	}
	return ""
}

// MissingCommands is validatePrerequisites().
func (s Setup) MissingCommands(ctx context.Context) (missing []string, err error) {
	for _, name := range []string{"git", "curl", "jq"} {
		out, err := s.run(ctx, true, "command -v "+name)
		if err != nil {
			return nil, err
		}
		if out.Text == "" || out.Text == "0" {
			missing = append(missing, name)
		}
	}
	return missing, nil
}

func (s Setup) usable(ctx context.Context, usable bool) error {
	return s.Env.UpdateSettings(ctx, s.Server, apiwrite.M("is_usable", usable))
}

// HasDocker is validateDockerEngine(). It also creates the network of the default destination.
func (s Setup) HasDocker(ctx context.Context) (bool, error) {
	out, err := s.Env.Remote.Run(ctx, s.Server.Server, []string{"command -v docker"}, remote.Opts{IgnoreErrors: true, NoSudo: true})
	if err != nil {
		return false, err
	}
	if !out.Null {
		_, err = s.run(ctx, false, "docker version")
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if out.Null || err != nil {
		return false, s.usable(ctx, false)
	}
	if err := s.usable(ctx, true); err != nil || s.Server.IsBuild() {
		return true, err
	}
	_, err = s.run(ctx, true, remote.NetworkEnsureCommand("coolify"))
	return true, err
}

// HasCompose is validateDockerCompose().
func (s Setup) HasCompose(ctx context.Context) (bool, error) {
	out, err := s.run(ctx, true, "docker compose version")
	if err != nil {
		return false, err
	}
	return !out.Null, s.usable(ctx, !out.Null)
}

// CheckVersion is validateDockerEngineVersion(). problem is dockerEngineVersionError(), and "" for a supported version.
func (s Setup) CheckVersion(ctx context.Context) (problem string, err error) {
	out, err := s.run(ctx, true, "docker version --format json")
	if err != nil {
		return "", err
	}
	version, _ := serverstate.DockerVersion(out.Text)
	if err := s.Env.RememberVersion(ctx, s.Server, "docker", version); err != nil {
		return "", err
	}
	if out, err = s.run(ctx, true, "docker compose version --short"); err != nil {
		return "", err
	}
	if err := s.Env.RememberVersion(ctx, s.Server, "compose", out.Text); err != nil {
		return "", err
	}
	major, _, _ := strings.Cut(version, ".")
	if number, _ := strconv.Atoi(major); number < requiredDocker {
		return s.versionProblem(version), s.usable(ctx, false)
	}
	if !s.Server.IsNonRoot() {
		directory := os.Getenv("BASE_CONFIG_PATH")
		if directory == "" {
			directory = "/data/coolify"
		}
		if _, err := s.run(ctx, true, "mkdir -p "+directory+" && chmod 700 "+directory+" || true"); err != nil {
			return "", err
		}
	}
	if err := s.Env.UpdateSettings(ctx, s.Server, apiwrite.M("is_reachable", true, "is_usable", true)); err != nil {
		return "", err
	}
	return "", s.Env.ReachabilityChanged(ctx, s.Server.ID)
}

func (s Setup) versionProblem(version string) string {
	if version != "" {
		return "Docker Engine " + version + ` is installed, but Coolify needs version 24 or newer. Please upgrade Docker: <a target="_blank" class="underline" href="https://docs.docker.com/engine/install/#server">documentation</a>.`
	}
	command := "docker version --format json"
	if s.Server.IsNonRoot() {
		command = "sudo " + command
	}
	return "Coolify could not read the Docker Engine version. Run \"" + command + "\" on the server as the " + EscapeHTML(s.Server.User) +
		" user. It must exit without an error and print only JSON. Text from shell startup files (for example ~/.bashrc) breaks the output."
}

// EscapeHTML is htmlspecialchars() with ENT_QUOTES.
func EscapeHTML(text string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#039;").Replace(text)
}

var link = regexp.MustCompile(`<a [^>]*`)

// CleanLogs is the mutator of servers.validation_logs: it hides secrets and gives the HTML that Purify saves. All markup
// in the text comes from this package, and other text is escaped with EscapeHTML.
func CleanLogs(text string) string {
	text = link.ReplaceAllString(remote.Redact(text, nil, nil), `$0 rel="noreferrer noopener"`)
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n", "&quot;", `"`, "&#039;", "'").Replace(text)
	return strings.Map(func(r rune) rune {
		if r < ' ' && r != '\n' && r != '\t' || r == 0x7f {
			return -1
		}
		return r
	}, text)
}

const describe = `echo "---PRETTY_NAME---" && grep PRETTY_NAME /etc/os-release | cut -d= -f2 | tr -d '"' && echo "---ARCH---" && uname -m && echo "---KERNEL---" && uname -r && echo "---CPUS---" && nproc && echo "---MEMORY---" && free -b | awk '/Mem:/{print $2}' && echo "---UPTIME_SINCE---" && uptime -s && echo "---DOCKER---" && (docker version --format '{{.Server.Version}}' 2>/dev/null || true) && echo "---COMPOSE---" && (docker compose version --short 2>/dev/null || true) && echo "---GPUS---" && (nvidia-smi --query-gpu=index,uuid,memory.total,name --format=csv,noheader,nounits 2>/dev/null || true) && echo "---NVIDIA_TOOLKIT---" && (command -v nvidia-container-runtime-hook nvidia-ctk 2>/dev/null || true)`

// SaveMetadata is gatherServerMetadata(): it saves the system, the hardware and the Docker versions of the server.
func (s Setup) SaveMetadata(ctx context.Context) error {
	if !s.Env.Functional(s.Server) {
		return nil
	}
	out, err := s.run(ctx, true, describe)
	if err != nil || out.Text == "" || out.Text == "0" {
		return err
	}
	sections := map[string][]string{}
	last := map[string]string{}
	current := ""
	for line := range strings.SplitSeq(out.Text, "\n") {
		line = php.TrimSpace(line)
		if name, found := strings.CutPrefix(line, "---"); found && strings.HasSuffix(name, "---") && len(name) > 3 && !strings.ContainsAny(name[:len(name)-3], "- ") {
			current = name[:len(name)-3]
		} else if current != "" {
			last[current] = line
			if line != "" {
				sections[current] = append(sections[current], line)
			}
		}
	}
	text := func(name string, fallback any) any {
		if value, found := last[name]; found {
			return value
		}
		return fallback
	}
	fields := apiwrite.M(
		"os", text("PRETTY_NAME", "Unknown"), "arch", text("ARCH", "Unknown"), "kernel", text("KERNEL", "Unknown"),
		"cpus", php.Int(last["CPUS"]), "memory_bytes", php.Int(last["MEMORY"]), "uptime_since", text("UPTIME_SINCE", nil),
		"gpus", gpus(sections["GPUS"]), "nvidia_container_toolkit", len(sections["NVIDIA_TOOLKIT"]) > 0,
		"collected_at", s.Env.Now().UTC().Format("2006-01-02T15:04:05-07:00"),
	)
	if software, algorithm, err := s.Env.Remote.Probe(ctx, s.Server.Server); err == nil {
		fields.Set("ssh_server_software", orNil(software))
		fields.Set("ssh_key_exchange", orNil(algorithm))
	} else if ctx.Err() != nil {
		return ctx.Err()
	}
	// The transfer state is in the same column.
	if err := s.Env.ChangeMetadata(ctx, s.Server, func(metadata *apiwrite.Map) {
		for _, name := range fields.Keys() {
			metadata.Set(name, fields.Get(name))
		}
	}); err != nil {
		return err
	}
	for _, tool := range []string{"docker", "compose"} {
		if version := serverstate.ParseVersion(last[strings.ToUpper(tool)]); version != "" {
			if err := s.Env.RememberVersion(ctx, s.Server, tool, version); err != nil {
				return err
			}
		}
	}
	return nil
}

func orNil(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// gpus is parseNvidiaSmiGpus(). The name is the last column, because it can contain commas.
func gpus(lines []string) []any {
	found := []any{}
	for _, line := range lines {
		columns := strings.SplitN(line, ",", 4)
		for i := range columns {
			columns[i] = php.TrimSpace(columns[i])
		}
		if len(columns) != 4 || columns[0] == "" || slices.ContainsFunc([]byte(columns[0]), func(c byte) bool { return c < '0' || c > '9' }) {
			continue
		}
		found = append(found, apiwrite.M("index", columns[0], "uuid", columns[1], "memory_mb", php.Int(columns[2]), "name", columns[3]))
	}
	return found
}

// Retry is the delay before the next validation, which checks what this one installs.
const Retry = 30 * time.Second
