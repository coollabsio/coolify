package proxy

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/phpvalue"
	"app/internal/remote"
)

// AcmeBackup is a copy of the certificate store next to it.
type AcmeBackup struct {
	Name, CreatedAt string
	Size            int64
}

const acmeBackupsKept = 10

var (
	backupLine = regexp.MustCompile(`^(\S+) +(\d+)$`)
	backupName = regexp.MustCompile(`^acme\.json\.backup-(\d{8}T\d{6}Z)-[0-9a-f]{8}$`)
	lineBreak  = regexp.MustCompile(`\r\n|[\n\v\f\r]`)
)

const (
	backupNotFound = Refusal("The selected acme.json backup could not be found.")
	onlyTraefik    = Refusal("TLS certificates can only be managed for Traefik proxies.")
)

func (f Files) shell(ctx context.Context, script string) (string, error) {
	output, err := f.Env.Remote.Run(ctx, f.Server.Server, []string{"sh -c " + remote.Quote(script)}, remote.Opts{})
	return output.Text, err
}

// AcmeBackups is ListTraefikAcmeBackups. The newest backup is first.
func (f Files) AcmeBackups(ctx context.Context) ([]AcmeBackup, error) {
	if f.Server.ProxyType() != Traefik {
		return nil, nil
	}
	output, err := f.shell(ctx, `for file in `+remote.Quote(f.acmeDirectory())+`/acme.json.backup-*; do if [ -f "$file" ]; then printf '%s %s\n' "${file##*/}" "$(wc -c < "$file")"; fi; done`)
	if err != nil {
		return nil, err
	}
	var list []AcmeBackup
	for _, line := range lineBreak.Split(output, -1) {
		match := backupLine.FindStringSubmatch(phpvalue.Trim(line))
		if match == nil {
			continue
		}
		name := backupName.FindStringSubmatch(match[1])
		if name == nil {
			continue
		}
		at, err := time.Parse("20060102T150405Z", name[1])
		size, tooLarge := strconv.ParseInt(match[2], 10, 64)
		if err != nil || tooLarge != nil {
			continue
		}
		list = append(list, AcmeBackup{Name: match[1], CreatedAt: at.Format(time.DateTime) + " UTC", Size: size})
	}
	slices.SortStableFunc(list, func(a, b AcmeBackup) int { return strings.Compare(b.Name, a.Name) })
	return list, nil
}

// acmeBackup is ListTraefikAcmeBackups::resolve(): the name comes from the client, so the server must have the file.
func (f Files) acmeBackup(ctx context.Context, name string) error {
	if f.Server.ProxyType() != Traefik {
		return onlyTraefik
	}
	if !backupName.MatchString(name) {
		return backupNotFound
	}
	list, err := f.AcmeBackups(ctx)
	if err == nil && !slices.ContainsFunc(list, func(b AcmeBackup) bool { return b.Name == name }) {
		err = backupNotFound
	}
	return err
}

// backupScript is ListTraefikAcmeBackups::backupCommands(). temporary is a file that a failed script can leave.
func (f Files) backupScript() (script, temporary string) {
	q, directory, suffix := remote.Quote, f.acmeDirectory(), randomHex(4)
	path := directory + "/acme.json"
	temporary = directory + "/.acme.json.backup-" + suffix + ".tmp"
	kept := path + ".backup-" + f.Env.Now().UTC().Format("20060102T150405Z") + "-" + suffix
	return "if [ -f " + q(path) + " ]; then cp -- " + q(path) + " " + q(temporary) + "; chmod 600 " + q(temporary) + "; mv -- " + q(temporary) + " " + q(kept) + "; fi", temporary
}

func (f Files) pruneScript() string {
	directory := remote.Quote(f.acmeDirectory())
	return fmt.Sprintf(`ls -1 -- %s | grep -E %s | sort -r | tail -n +%d | while IFS= read -r name; do rm -f -- %s/"$name"; done`,
		directory, remote.Quote(`^acme\.json\.backup-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}$`), acmeBackupsKept+1, directory)
}

// RestoreAcme is RestoreTraefikAcmeBackup without the change of the server record.
func (f Files) RestoreAcme(ctx context.Context, name string) error {
	if err := f.acmeBackup(ctx, name); err != nil {
		return err
	}
	q, directory := remote.Quote, f.acmeDirectory()
	backup, copied := f.backupScript()
	temporary, source := directory+"/.acme.json.restore-"+randomHex(8)+".tmp", directory+"/"+name
	_, err := f.shell(ctx, strings.Join([]string{
		"set -e",
		"trap " + q("rm -f -- "+q(temporary)+" "+q(copied)) + " EXIT",
		"umask 077",
		"[ -f " + q(source) + " ]",
		"cp -- " + q(source) + " " + q(temporary),
		"chmod 600 " + q(temporary),
		backup,
		"mv -- " + q(temporary) + " " + q(directory+"/acme.json"),
		f.pruneScript(),
	}, "; "))
	return err
}

// DeleteAcmeBackup is DeleteTraefikAcmeBackup.
func (f Files) DeleteAcmeBackup(ctx context.Context, name string) error {
	if err := f.acmeBackup(ctx, name); err != nil {
		return err
	}
	_, err := f.shell(ctx, "rm -f -- "+remote.Quote(f.acmeDirectory()+"/"+name))
	return err
}
