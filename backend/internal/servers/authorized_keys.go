package servers

import (
	"errors"
	"slices"
	"strings"
	"time"

	"app/internal/apikeys"
	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/remote"
	"app/internal/serverstate"
	"net/netip"
)

// lockedEdit takes the lock that all edits of authorized_keys share, as in
// AuthorizedKeys::runLocked().
var lockedEdit = []string{
	`if [ ! -d "$HOME/.ssh" ]; then mkdir -p "$HOME/.ssh" && chmod 700 "$HOME/.ssh"; fi`,
	`lock="$HOME/.ssh/.coolify-authorized-keys.lock"`,
	`stale() { [ -n "$(find "$1" -maxdepth 0 -mmin +10 2>/dev/null)" ]; }`,
	`if stale "$lock.break"; then rm -f "$lock.break"; fi`,
	`if stale "$lock" && (set -C; : > "$lock.break") 2>/dev/null; then`,
	`if stale "$lock"; then rm -rf "$lock"; fi`,
	`rm -f "$lock.break"`,
	`fi`,
	`attempt=0`,
	`free=0`,
	`until err=$( (set -C; : > "$lock") 2>&1 ); do`,
	`if [ ! -e "$lock" ]; then`,
	`free=$((free + 1))`,
	`if [ "$free" -ge 3 ]; then echo "Cannot create the lock file in ~/.ssh of the SSH user: $err" >&2; exit 1; fi`,
	`continue`,
	`fi`,
	`attempt=$((attempt + 1))`,
	`if [ "$attempt" -ge 30 ]; then echo "Another authorized_keys edit is running; try again later." >&2; exit 1; fi`,
	`sleep 1`,
	`done`,
	`tmp=""`,
	`trap '[ -z "$tmp" ] || rm -f "$tmp" "$tmp.lines"; rm -f "$lock"' EXIT`,
	`trap 'exit 1' HUP INT TERM`,
}

// RemoveAuthorizedKey is AuthorizedKeys::remove(): it removes every line with
// the key of the server from ~/.ssh/authorized_keys of the SSH user. It is false
// when another server record for the same host and user still uses the key. Call
// Commit before, because it waits for the server.
func RemoveAuthorizedKey(u *apiwrite.Unit, server, settings, key *apiwrite.Record) (bool, error) {
	target, err := serverstate.Load(u.Ctx, u.Tx, server.ID())
	if err != nil {
		return false, err
	}
	if apiwrite.TransferredAway(server) || apiwrite.Bool(settings.Get("force_disabled")) || target.HasPlaceholderIP() {
		return false, errors.New("Coolify does not run commands on this server.")
	}
	if key == nil {
		return false, errors.New("The server has no SSH key.")
	}
	body, _ := apikeys.Body(key.Text("private_key"))
	used, err := usedOnSameHost(u, server, settings, key.ID(), body)
	if err != nil || used {
		return false, err
	}
	commands := append(slices.Clone(lockedEdit),
		`f="$HOME/.ssh/authorized_keys"`,
		`if [ ! -f "$f" ]; then exit 0; fi`,
		`tmp=$(mktemp "$f.cpk-XXXXXX")`,
		`cp -p "$f" "$tmp"`,
		`rc=0`,
		`grep -vF -- `+remote.Quote(body)+` "$f" > "$tmp" || rc=$?`,
		`if [ "$rc" -gt 1 ]; then exit 1; fi`,
		`mv -f "$tmp" "$f"`,
	)
	_, err = u.Remote.Run(u.Ctx, target.Server, commands, remote.Opts{NoSudo: true, DisableMultiplexing: true, MaxAttempts: 1})
	return err == nil, err
}

// usedOnSameHost is AuthorizedKeys::isUsedOnSameHost(). It checks the servers of
// all teams, because removing the key would lock them out.
func usedOnSameHost(u *apiwrite.Unit, server, settings *apiwrite.Record, key int64, body string) (bool, error) {
	fingerprint := apikeys.BodyFingerprint(body)
	others, err := u.List("server", "id", `"user"=$1 AND id<>$2 AND (private_key_id=$3 OR private_key_id IN (SELECT id FROM private_keys WHERE fingerprint=$4 OR fingerprint IS NULL))`,
		server.Raw("user"), server.ID(), key, fingerprint)
	if err != nil {
		return false, err
	}
	host, hostKeys := hostName(server), hostKeyLines(settings)
	addresses := map[string][]netip.Addr{}
	for _, other := range others {
		if apiwrite.Int(other.Raw("private_key_id")) != key {
			same, err := sameKey(u, other, fingerprint)
			if err != nil {
				return false, err
			}
			if !same {
				continue
			}
		}
		otherSettings, err := u.ServerSettings(other.ID())
		if err != nil {
			return false, err
		}
		otherHost, otherKeys := hostName(other), hostKeyLines(otherSettings)
		// Two addresses of one machine show the same host key. Without a pinned host
		// key on both records, it is not known that these are different machines.
		if host == otherHost || len(hostKeys) == 0 || len(otherKeys) == 0 || overlap(hostKeys, otherKeys) {
			return true, nil
		}
		for _, name := range []string{host, otherHost} {
			if _, ok := addresses[name]; !ok {
				if addresses[name], err = hostAddresses(u, name); err != nil {
					return false, err
				}
			}
		}
		// An unresolved name cannot prove that these are different machines.
		if len(addresses[host]) == 0 || len(addresses[otherHost]) == 0 || overlap(addresses[host], addresses[otherHost]) {
			return true, nil
		}
	}
	return false, nil
}

func sameKey(u *apiwrite.Unit, other *apiwrite.Record, fingerprint string) (bool, error) {
	key, err := u.Load("private_key", "id=$1", other.Raw("private_key_id"))
	if err != nil || key == nil || fingerprint == "" {
		return false, err
	}
	stored := key.Text("fingerprint")
	if stored == "" {
		stored = apikeys.Fingerprint(key.Text("private_key"))
	}
	return stored == fingerprint, nil
}

func overlap[T comparable](a, b []T) bool {
	return slices.ContainsFunc(a, func(value T) bool { return slices.Contains(b, value) })
}

func hostName(server *apiwrite.Record) string {
	return strings.ToLower(strings.TrimRight(remote.NormalizeIP(apiwrite.ServerIP(server)), "."))
}

// hostKeyLines are the pinned host keys as "type base64".
func hostKeyLines(settings *apiwrite.Record) []string {
	lines := []string{}
	if settings == nil {
		return lines
	}
	for line := range strings.FieldsFuncSeq(settings.Text("ssh_host_key"), func(r rune) bool { return r == '\n' || r == '\r' }) {
		if fields := strings.Fields(line); len(fields) > 0 {
			lines = append(lines, strings.Join(fields[:min(2, len(fields))], " "))
		}
	}
	return lines
}

func hostAddresses(u *apiwrite.Unit, host string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil && ip.Zone() == "" {
		return []netip.Addr{ip}, nil
	}
	var servers string
	if err := u.Tx.QueryRowContext(u.Ctx, "SELECT coalesce(custom_dns_servers,'') FROM instance_settings WHERE id=0").Scan(&servers); err != nil {
		return nil, err
	}
	resolver, _, _ := strings.Cut(servers, ",")
	if resolver = strings.TrimSpace(resolver); resolver == "" {
		return nil, nil
	}
	addresses, err := dns.Lookup(u.Ctx, resolver, host, 2*time.Second)
	if err != nil {
		return nil, u.Ctx.Err()
	}
	return addresses, nil
}
