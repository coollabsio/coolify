package dbstart

import (
	"fmt"
	"strconv"
	"strings"
)

// These scripts are data for the fake transport. Match LocalFileVolume's
// POSIX probes so that unresolved paths and special files never receive writes.
const fileStateScript = `i=0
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

const confinementScript = `resolve() {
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

type certificateFile struct {
	name, mode, content string
}

// GoldenNormalizer numbers PEM blocks in order of appearance. The server
// files are prepared immediately and the shared CA is written in the later
// start batch. Never generate or load actual key material for a simulation.
func (p *plan) prepareTLS() error {
	const cert = "<pem:CERTIFICATE:1>\n"
	const key = "<pem:PRIVATE_KEY:1>\n"
	files := []certificateFile{{"server.crt", "644", cert}, {"server.key", "600", key}}
	mount := "/etc/" + p.kind + "/certs/"
	switch p.kind {
	case "mysql", "mariadb":
		mount = "/etc/mysql/certs/"
	case "postgresql":
		mount = "/var/lib/postgresql/certs/"
	case "mongodb":
		mount = "/etc/mongo/certs/"
		files = []certificateFile{{"server.pem", "600", cert + "\n" + key}}
	case "redis", "keydb", "dragonfly":
	default:
		return fmt.Errorf("unsupported TLS engine %q", p.kind)
	}

	dir := p.dir + "/ssl"
	paths := make([]string, len(files))
	for i, file := range files {
		paths[i] = dir + "/" + file.name
		p.volumes = append(p.volumes, paths[i]+":"+mount+file.name)
	}
	const caDir = "/data/coolify/ssl"
	const ca = caDir + "/coolify-ca.crt"
	p.commands = append(p.commands,
		"echo 'Setting up SSL for this database.'",
		"mkdir -p "+dir,
		"mkdir -p "+caDir,
		"chown 9999:root "+caDir,
		"chmod 700 "+caDir,
		"find "+caDir+" -mindepth 1 -maxdepth 1 -name coolify-ca.crt -type d -exec rm -rf {} +",
	)
	// The golden harness runs ServerStorageSaveJob synchronously on creation.
	// EnsureContentFilesOnServer probes the files again before Compose starts.
	for i, path := range paths {
		if err := p.saveCertificate(dir, path, files[i]); err != nil {
			return err
		}
	}
	states := p.fileStates(paths...)
	var missing []int
	for i, state := range states {
		switch state {
		case "missing", "empty-directory":
			missing = append(missing, i)
		case "file":
		default:
			return fmt.Errorf("cannot safely prepare certificate file %s", files[i].name)
		}
	}
	p.write(ca, "<pem:CERTIFICATE:2>\n")
	p.commands = append(p.commands,
		"chmod 644 "+ca,
		"echo 'No SSL certificate found, generating new SSL certificate for this database.'",
	)
	switch len(missing) {
	case 0:
		return nil
	case 1:
		p.commands = append(p.commands, "echo 'Writing 1 missing configuration file.'")
	default:
		p.commands = append(p.commands, fmt.Sprintf("echo 'Writing %d missing configuration files.'", len(missing)))
	}
	for _, i := range missing {
		if err := p.saveCertificate(dir, paths[i], files[i]); err != nil {
			return err
		}
	}
	return nil
}

func (p *plan) saveCertificate(dir, path string, file certificateFile) error {
	escaped := shellQuote(path)
	if !p.confined(path) {
		return fmt.Errorf("unconfined certificate file %s", file.name)
	}
	// Recheck each path at write time, after the bulk probe.
	lines := []string{"mkdir -p " + shellQuote(dir) + " > /dev/null 2>&1 || true"}
	switch p.fileStates(path)[0] {
	case "missing", "file":
	case "empty-directory":
		lines = append(lines, "rmdir "+escaped)
	default:
		return fmt.Errorf("cannot safely write certificate file: %s", file.name)
	}
	lines = append(lines,
		"echo '<file "+path+">' | base64 -d | tee "+escaped+" > /dev/null",
		"chmod a+rx "+escaped,
		"chmod -- "+shellQuote(file.mode)+" "+escaped,
	)
	if p.batch(lines...).ExitCode != 0 {
		return fmt.Errorf("cannot write certificate file %s", file.name)
	}
	p.transport.WriteFile(p.host, path, file.content)
	return nil
}

func (p *plan) confined(path string) bool {
	check := p.batch("sh -c " + shellQuote(confinementScript) + " sh " + shellQuote(p.dir) + " " + shellQuote(path))
	return check.ExitCode == 0 && strings.TrimSpace(check.Stdout) == "OK"
}

func (p *plan) fileStates(paths ...string) []string {
	states := make([]string, len(paths))
	cmd := "sh -c " + shellQuote(fileStateScript) + " sh"
	for _, path := range paths {
		cmd += " " + shellQuote(path)
	}
	reply := p.batch(cmd)
	if reply.ExitCode != 0 {
		return states
	}
	for line := range strings.SplitSeq(reply.Stdout, "\n") {
		number, state, ok := strings.Cut(strings.TrimSpace(line), ":")
		i, err := strconv.Atoi(number)
		if ok && err == nil && i > 0 && i <= len(paths) {
			states[i-1] = state
		}
	}
	return states
}
