package proxy

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/compose/yaml"
	"app/internal/dockerconf"
	"app/internal/phpvalue"
	"app/internal/remote"
)

const (
	maxDynamicFile  = 1024 * 1024
	maxDynamicTotal = 5 * maxDynamicFile
	maxDynamicFiles = 100
	dynamicName     = "proxy configuration filename"
)

// DynamicFile is a file in the dynamic directory of the proxy.
type DynamicFile struct{ Name, Content string }

// ManagedDynamicFile tells whether Coolify writes the file itself.
func ManagedDynamicFile(name string) bool {
	return slices.Contains([]string{"coolify.yaml", "Caddyfile", "coolify.caddy", "default_redirect_404.yaml", "default_redirect_404.caddy",
		"default_redirect_503.yaml", "default_redirect_503.caddy"}, name)
}

func (f Files) output(ctx context.Context, command string) (string, error) {
	output, err := f.Env.Remote.Run(ctx, f.Server.Server, []string{command}, remote.Opts{})
	return output.Text, err
}

// DynamicFiles is ListDynamicConfigurations. Without contents it reads only the names. skipped are the names of the files
// above the size limits.
func (f Files) DynamicFiles(ctx context.Context, contents bool) (files []DynamicFile, skipped []string, err error) {
	path := Path(f.Server.ProxyType())
	list, err := f.output(ctx, fmt.Sprintf("mkdir -p %[1]s/dynamic && ls -1 %[1]s/dynamic | head -n %[2]d", path, maxDynamicFiles+1))
	if err != nil {
		return nil, nil, err
	}
	var names []string
	for _, name := range strings.Split(list, "\n") {
		if name != "" && name != "0" {
			names = append(names, phpvalue.Trim(name))
		}
	}
	slices.SortStableFunc(names, phpvalue.Compare)
	if len(names) > maxDynamicFiles {
		names = names[:maxDynamicFiles]
		if contents {
			skipped = append(skipped, "additional files")
		}
	}
	total := 0
	for _, name := range names {
		file := DynamicFile{Name: name}
		if contents {
			if file.Content, err = f.output(ctx, fmt.Sprintf("head -c %d %s", maxDynamicFile+1, remote.Quote(path+"/dynamic/"+name))); err != nil {
				return nil, nil, err
			}
			if len(file.Content) > maxDynamicFile || total+len(file.Content) > maxDynamicTotal {
				skipped = append(skipped, name)
				continue
			}
			total += len(file.Content)
		}
		files = append(files, file)
	}
	return files, skipped, nil
}

var unsafeInName = [][2]string{{" ", "whitespace"}, {"*", "glob wildcard"}, {"?", "glob wildcard"}, {"[", "glob character class"},
	{"]", "glob character class"}, {"~", "tilde expansion"}, {`"`, "double quote"}, {"'", "single quote"}}

// CheckDynamicName is validateFilenameSafe(): the name must be one path component without shell characters.
func CheckDynamicName(name string) error { return CheckFileName(name, dynamicName) }

// CheckFileName is validateFilenameSafe($name, $what).
func CheckFileName(name, what string) error {
	if err := dockerconf.ShellSafePath(name, what); err != nil {
		return Refusal(err.Error())
	}
	switch {
	case strings.Contains(name, "\x00"):
		return Refusal("Invalid " + what + ": contains null byte. Null bytes are not allowed in filenames for security reasons.")
	case strings.ContainsAny(name, `/\`):
		return Refusal("Invalid " + what + `: directory separators ('/' or '\') are not allowed. Provide a plain filename without path components.`)
	case strings.Contains(name, ".."):
		return Refusal("Invalid " + what + ": parent directory sequence ('..') is not allowed.")
	}
	for _, char := range unsafeInName {
		if strings.Contains(name, char[0]) {
			return Refusal(fmt.Sprintf("Invalid %s: contains forbidden character '%s' (%s).", what, char[0], char[1]))
		}
	}
	return nil
}

// DynamicName adds the extension that the proxy reads.
func (f Files) DynamicName(name string) string {
	switch f.Server.ProxyType() {
	case Traefik:
		if !strings.HasSuffix(name, ".yaml") && !strings.HasSuffix(name, ".yml") {
			return name + ".yaml"
		}
	case Caddy:
		if !strings.HasSuffix(name, ".caddy") {
			return name + ".caddy"
		}
	}
	return name
}

// SaveDynamic is SaveDynamicConfiguration. name has its extension. It gives the stored content: YAML gets a normal form.
func (f Files) SaveDynamic(ctx context.Context, name, content string, isNew bool) (string, error) {
	if err := CheckDynamicName(name); err != nil {
		return "", err
	}
	kind := f.Server.ProxyType()
	if kind == Traefik && name == "coolify.yaml" {
		return "", Refusal("File name is reserved.")
	}
	file := remote.Quote(Path(kind) + "/dynamic/" + name)
	if isNew {
		exists, err := f.output(ctx, "test -f "+file+" && echo 1 || echo 0")
		if err != nil {
			return "", err
		}
		if exists == "1" {
			return "", Refusal("File already exists")
		}
	}
	if kind == Traefik {
		document, err := yaml.Parse(content, yaml.DefaultMaxAliases)
		if err != nil {
			return "", err
		}
		content = yaml.Dump(document, yaml.Options{Inline: 10, Indent: 2})
	}
	var previous []byte
	if kind == Caddy && !isNew {
		// Base64 keeps the exact bytes: the output of a command is trimmed.
		encoded, err := f.output(ctx, "base64 -w0 "+file)
		if err != nil {
			return "", err
		}
		previous, _ = base64.StdEncoding.DecodeString(encoded)
	}
	if err := f.writeDynamic(ctx, file, content); err != nil || kind != Caddy {
		return content, err
	}
	return content, f.reloadOrRestore(ctx, file, previous, isNew, content)
}

func (f Files) writeDynamic(ctx context.Context, file, content string) error {
	return f.run(ctx, "echo '"+phpvalue.Base64(content)+"' | base64 -d | tee "+file+" > /dev/null")
}

// reloadOrRestore reloads a running Caddy. Caddy would not start with a file that it rejects, so that file is not kept.
func (f Files) reloadOrRestore(ctx context.Context, file string, previous []byte, isNew bool, content string) error {
	running, err := f.running(ctx)
	if err != nil || !running {
		return err
	}
	rejected := f.reloadCaddy(ctx)
	if rejected == nil {
		return nil
	}
	if isNew {
		err = f.run(ctx, "rm -f "+file)
	} else {
		err = f.writeDynamic(ctx, file, string(previous))
	}
	if err != nil {
		return err
	}
	hint := ""
	if startsWithGlobalOptions(content) {
		hint = " Caddy reads global options only from the first block of the Caddyfile. Add them as labels of the proxy container on the Configuration page, for example caddy.email=you@example.com."
	}
	return Refusal("Caddy rejected the configuration, so it was not saved. " + rejected.Error() + hint)
}

// running is getContainerStatus() === 'running' for the proxy container.
func (f Files) running(ctx context.Context) (bool, error) {
	command := "docker inspect --format '{{json .}}' " + remote.Quote(container)
	if f.Server.IsSwarm() {
		command = "docker service ls --filter " + remote.Quote("name="+container) + " --format '{{json .}}' "
	}
	output, err := f.Env.Remote.Run(ctx, f.Server.Server, []string{"timeout -k 5s 20s " + command}, remote.Opts{IgnoreErrors: true, Timeout: 30 * time.Second})
	if err != nil {
		return false, err
	}
	if !f.Server.IsSwarm() {
		return containerState(output.Text) == "running", nil
	}
	line, _, _ := strings.Cut(output.Text, "\n")
	var service struct{ Replicas string }
	if json.Unmarshal([]byte(line), &service) != nil {
		return false, nil
	}
	active, total, found := strings.Cut(service.Replicas, "/")
	a, _ := strconv.Atoi(active)
	b, _ := strconv.Atoi(total)
	return found && a == b, nil
}

var globalOptions = regexp.MustCompile(`^\{([ \t\n\r\f\v]|$)`)

// startsWithGlobalOptions tells whether the first block of the file has no site address.
func startsWithGlobalOptions(caddyfile string) bool {
	for _, line := range lineBreak.Split(caddyfile, -1) {
		if line = phpvalue.Trim(line); line != "" && !strings.HasPrefix(line, "#") {
			return globalOptions.MatchString(line)
		}
	}
	return false
}

// DeleteDynamic is DeleteDynamicConfiguration. A pipe in the name stands for a dot.
func (f Files) DeleteDynamic(ctx context.Context, name string) error {
	if !f.Env.Functional(f.Server) {
		return Refusal("The server is not validated or not reachable. Validate it first.")
	}
	name = strings.ReplaceAll(name, "|", ".")
	if err := CheckDynamicName(name); err != nil {
		return err
	}
	caddy := f.Server.ProxyType() == Caddy
	if caddy && name == "Caddyfile" {
		return Refusal("Cannot delete Caddyfile.")
	}
	if err := f.run(ctx, "rm -f "+remote.Quote(Path(f.Server.ProxyType())+"/dynamic/"+name)); err != nil || !caddy {
		return err
	}
	return f.reloadCaddy(ctx)
}
