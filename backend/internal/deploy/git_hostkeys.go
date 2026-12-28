package deploy

import (
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/gitclone"
	"app/internal/phptime"
)

// The deployment page looks for this text.
const hostKeyHint = "The Git host sent an SSH host key that is not the saved or published key. This can be an attack. Ask the administrator of the Git host if the key changed. Then open Source > SSH host keys, click Fetch current host key, and accept the key only if its fingerprint is the same as the fingerprint from the administrator. For GitHub and Bitbucket Cloud, Fetch current host key also reads the keys that they publish. For GitLab.com, compare the fingerprint with the keys on docs.gitlab.com."

var unreachable = regexp.MustCompile(`ssh: connect to host \S+ port \d+: |ssh: Could not resolve hostname |Could not resolve host: |Failed to connect to \S+ port \d+`)

// withGitHints explains an error of the connection to the Git host. The hint is here and not in the handler of a failed
// deployment, because a git command of the build can fail in the same way.
func (d *deployment) withGitHints(run func()) {
	e := attempt(run)
	if e == nil {
		return
	}
	if strings.Contains(e.message, "Host key verification failed") {
		d.warn(hostKeyHint)
	} else if unreachable.MatchString(e.message) {
		where := "in the Docker network " + d.destination.Text("network") + " on the server " + d.server.Name
		if d.useBuildServer {
			where = "on the build server " + d.server.Name
		}
		d.warn("%s", "The deployment helper container "+where+" cannot connect to the Git host. The helper container can reach different hosts than the server itself, so a Docker Compose file can load (Coolify reads it on the server) while the clone fails. Check that the firewall of the server and of the Git host accept connections from Docker networks to the Git host and port, and that the Git host name resolves to an address that the container can reach (Docker containers do not use the /etc/hosts file of the server).")
	}
	throw(e)
}

func (d *deployment) savedKnownHosts() []string {
	if d.knownHosts != nil {
		return gitclone.SavedHostKeys(*d.knownHosts)
	}
	return gitclone.SavedHostKeys(d.application.Text("git_ssh_known_hosts"))
}

// hostAndKeyType is the start of a known_hosts line. An application has one key for it.
func hostAndKeyType(line string) string {
	fields := strings.SplitN(line, " ", 3)
	return strings.Join(fields[:min(2, len(fields))], " ")
}

func trusts(lines []string, line string) bool {
	return slices.ContainsFunc(lines, func(saved string) bool { return hostAndKeyType(saved) == hostAndKeyType(line) })
}

// saveKnownHosts is save_git_ssh_known_hosts(): it saves the host keys that SSH accepted on first use, so that later
// deployments reject a changed key.
func (d *deployment) saveKnownHosts() {
	delete(d.saved, "git_ssh_known_hosts")
	d.run(command{text: d.inHelper("cat " + gitclone.KnownHostsFile(d.uuid)), hidden: true, ignoreErrors: true, save: "git_ssh_known_hosts"})
	provider, err := gitclone.ProviderHostKeys(d.ctx, d.env.Cache)
	d.check(err)
	saved := d.savedKnownHosts()
	accepted := slices.DeleteFunc(gitclone.SavedHostKeys(d.saved["git_ssh_known_hosts"]), func(line string) bool {
		return slices.Contains(provider, line) || trusts(saved, line)
	})
	if len(accepted) == 0 {
		return
	}
	var added, refused []string
	d.tx(func(u *apiwrite.Unit) error {
		added, refused = nil, nil
		// Two first deployments can accept different keys at the same time. The key that was saved first stays.
		var text string
		if err := u.Tx.QueryRowContext(u.Ctx, "SELECT coalesce(git_ssh_known_hosts,'') FROM applications WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", d.application.ID()).Scan(&text); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		current := gitclone.SavedHostKeys(text)
		for _, line := range accepted {
			switch {
			case slices.Contains(current, line):
			case trusts(current, line):
				refused = append(refused, line)
			default:
				added = append(added, line)
			}
		}
		merged := strings.Join(slices.Concat(current, added), "\n")
		d.knownHosts = &merged
		if len(added) == 0 {
			return nil
		}
		_, err := u.Tx.ExecContext(u.Ctx, "UPDATE applications SET git_ssh_known_hosts=$2,updated_at=$3 WHERE id=$1 AND deleted_at IS NULL", d.application.ID(), merged, phptime.DateTime(u.Now()))
		return err
	})
	name := func(line string) string {
		host, kind, _ := strings.Cut(hostAndKeyType(line), " ")
		return host + " (" + kind + ")"
	}
	for _, line := range added {
		d.line("%s", "Saved the SSH host key of "+name(line)+". Later deployments accept only this key. You can see or remove it under Source.")
	}
	for _, line := range refused {
		d.warn("%s", "Coolify did not save the SSH host key of "+name(line)+". Another deployment saved a different key of this type at the same time. Later deployments accept only the saved key.")
	}
}
