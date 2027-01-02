package servers

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/dns"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/sshkeys"
	"app/models"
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

// OldKeyNotFound is the exit code of [AddRotatedKey] when ~/.ssh/authorized_keys has no line with the old key.
const OldKeyNotFound = 3

// StopSentinelAndRemoveSSHKey stops Sentinel while SSH access is available, then removes every line with
// the key of the server from ~/.ssh/authorized_keys of the SSH user. It is false
// when another server record for the same host and user still uses the key. Call
// Commit before, because it waits for the server.
func StopSentinelAndRemoveSSHKey(u *apiwrite.Unit, server *models.Server, settings *models.ServerSetting, key *models.PrivateKey) (bool, error) {
	target, err := serverstate.Load(u.Ctx, u.Tx, server.ID)
	if err != nil {
		return false, err
	}
	StopSentinelBeforeDeletion(u.Ctx, u.Remote, target.Server, settings.IsSentinelEnabled)
	if !acceptsKeyEdits(target) {
		return false, errNoCommands
	}
	if key == nil {
		return false, errors.New("The server has no SSH key.")
	}
	body, _ := sshkeys.Body(key.PrivateKey.Text(u.Crypt))
	used, err := UsedOnSameHost(u, server, settings, key.ID, body)
	if err != nil || used {
		return false, err
	}
	err = RemovePublicKey(u.Ctx, u.Remote, target.Server, body, remote.Opts{DisableMultiplexing: true, MaxAttempts: 1})
	return err == nil, err
}

var errNoCommands = errors.New("Coolify does not run commands on this server.")

// acceptsKeyEdits is AuthorizedKeys::canRunOn().
func acceptsKeyEdits(s *serverstate.Server) bool { return !s.IsTransferredAway() && !s.Skip() }

func edit(ctx context.Context, r *remote.Runner, server *remote.Server, o remote.Opts, commands ...string) error {
	o.NoSudo = true
	_, err := r.Run(ctx, server, slices.Concat(lockedEdit, []string{`f="$HOME/.ssh/authorized_keys"`}, commands), o)
	return err
}

// RemovePublicKey removes every line with the public key, also lines that a cloud provider added. The caller checks
// [UsedOnSameHost] before.
func RemovePublicKey(ctx context.Context, r *remote.Runner, server *remote.Server, body string, o remote.Opts) error {
	return edit(ctx, r, server, o,
		`if [ ! -f "$f" ]; then exit 0; fi`,
		`tmp=$(mktemp "$f.cpk-XXXXXX")`,
		`cp -p "$f" "$tmp"`,
		`rc=0`,
		`grep -vF -- `+remote.Quote(body)+` "$f" > "$tmp" || rc=$?`,
		`if [ "$rc" -gt 1 ]; then exit 1; fi`,
		`mv -f "$tmp" "$f"`)
}

// Replacement is a new key that takes the place of an old one in authorized_keys.
type Replacement struct {
	Line    string // The line of the new key, see [KeyLine].
	OldBody string // The type and the data of the old key.
}

// KeyLine is PrivateKey::authorizedKeysLine(). The comment names the instance and the key.
func KeyLine(body, uuid string) string {
	instance := config.Get().ID
	if instance == "" || instance == "0" {
		instance = cmp.Or(config.Get().App.URL, "http://localhost")
	}
	sum := sha256.Sum256([]byte(instance))
	return body + " cpk:" + hex.EncodeToString(sum[:])[:12] + ":" + uuid
}

// AddRotatedKey is AuthorizedKeys::add(): it adds the new key with the options of every line of the old key. The old key
// stays. A [remote.Error] with the code [OldKeyNotFound] means that the file has no line with the old key.
func AddRotatedKey(ctx context.Context, r *remote.Runner, server *remote.Server, key Replacement) error {
	commands := append([]string{`tmp=$(mktemp "$f.cpk-XXXXXX")`},
		key.lines(`"$tmp"`, `{ echo "The old key is not in ~/.ssh/authorized_keys of the SSH user." >&2; exit `+strconv.Itoa(OldKeyNotFound)+`; }`)...)
	return edit(ctx, r, server, remote.Opts{}, append(commands,
		// A last line without a final newline would be joined with the new line.
		`if [ -s "$f" ] && [ -n "$(tail -c1 "$f")" ]; then echo >> "$f"; fi`,
		`while IFS= read -r entry; do grep -qxF -- "$entry" "$f" || printf '%s\n' "$entry" >> "$f"; done < "$tmp"`)...)
}

// UndoRotatedKey is AuthorizedKeys::undoAdd(): it removes only the exact lines that AddRotatedKey wrote. The caller checks
// [UsedOnSameHost] before.
func UndoRotatedKey(ctx context.Context, r *remote.Runner, server *remote.Server, key Replacement) error {
	commands := append([]string{`if [ ! -f "$f" ]; then exit 0; fi`, `tmp=$(mktemp "$f.cpk-XXXXXX")`, `cp -p "$f" "$tmp"`},
		key.lines(`"$tmp.lines"`, "exit 0")...)
	return edit(ctx, r, server, remote.Opts{}, append(commands,
		`rc=0`,
		`grep -vxF -f "$tmp.lines" -- "$f" > "$tmp" || rc=$?`,
		`if [ "$rc" -gt 1 ]; then exit 1; fi`,
		`mv -f "$tmp" "$f"`)...)
}

// rotatedLines tokenizes outside quoted options and never reads the options as shell commands.
const rotatedLines = `function token(    start,c,quoted,escaped) {
    while (substr($0,pos,1) ~ /[ \t]/ && pos <= length($0)) pos++
    start=pos; quoted=0; escaped=0
    while (pos <= length($0)) {
        c=substr($0,pos,1)
        if (escaped) escaped=0
        else if (c == "\\" && quoted) escaped=1
        else if (c == "\"") quoted=!quoted
        else if (!quoted && c ~ /[ \t]/) break
        pos++
    }
    return substr($0,start,pos-start)
}
{
    pos=1
    first=token()
    if (first == "" || substr(first,1,1) == "#") next
    prefix=""
    if (first != type) { prefix=first " "; first=token() }
    data=token()
    if (first == type && data == key) { print prefix replacement; found=1 }
}
END { if (!found) exit 1 }`

// lines writes the lines of the new key to output and runs notFound when the file has no line with the old key.
func (key Replacement) lines(output, notFound string) []string {
	return []string{
		"old=" + remote.Quote(key.OldBody),
		"type=${old%% *}; key=${old#* }",
		`awk -v type="$type" -v key="$key" -v replacement=` + remote.Quote(key.Line) + " " + remote.Quote(rotatedLines) + ` "$f" > ` + output + " || " + notFound,
	}
}

// UsedOnSameHost is AuthorizedKeys::isUsedOnSameHost(). It checks the servers of
// all teams, because removing the key would lock them out.
func UsedOnSameHost(u *apiwrite.Unit, server *models.Server, settings *models.ServerSetting, key int64, body string) (bool, error) {
	fingerprint := sshkeys.BodyFingerprint(body)
	others, err := models.List[models.Server](u.Ctx, "id", `"user"=$1 AND id<>$2 AND (private_key_id=$3 OR private_key_id IN (SELECT id FROM private_keys WHERE fingerprint=$4 OR fingerprint IS NULL))`,
		server.User, server.ID, key, fingerprint)
	if err != nil {
		return false, err
	}
	host, err := hostName(u, server)
	if err != nil {
		return false, err
	}
	hostKeys := hostKeyLines(settings)
	addresses := map[string][]netip.Addr{}
	for _, other := range others {
		if other.PrivateKeyID != key {
			same, err := sameKey(u, other, fingerprint)
			if err != nil {
				return false, err
			}
			if !same {
				continue
			}
		}
		otherSettings, err := models.SettingsOf(u.Ctx, other.ID)
		if err != nil {
			return false, err
		}
		otherHost, err := hostName(u, other)
		if err != nil {
			return false, err
		}
		otherKeys := hostKeyLines(otherSettings)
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

func sameKey(u *apiwrite.Unit, other *models.Server, fingerprint string) (bool, error) {
	key, err := models.Load[models.PrivateKey](u.Ctx, "id=$1", other.PrivateKeyID)
	if err != nil || key == nil || fingerprint == "" {
		return false, err
	}
	stored := phpvalue.OrEmpty(key.Fingerprint)
	if stored == "" {
		stored = sshkeys.Fingerprint(key.PrivateKey.Text(u.Crypt))
	}
	return stored == fingerprint, nil
}

func overlap[T comparable](a, b []T) bool {
	return slices.ContainsFunc(a, func(value T) bool { return slices.Contains(b, value) })
}

func hostName(u *apiwrite.Unit, server *models.Server) (string, error) {
	ip, err := models.Get(u.Ctx, server, "ip")
	return strings.ToLower(strings.TrimRight(remote.NormalizeIP(apiwrite.String(ip)), ".")), err
}

// hostKeyLines are the pinned host keys as "type base64".
func hostKeyLines(settings *models.ServerSetting) []string {
	lines := []string{}
	if settings == nil {
		return lines
	}
	for line := range strings.FieldsFuncSeq(phpvalue.OrEmpty(settings.SSHHostKey), func(r rune) bool { return r == '\n' || r == '\r' }) {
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
	servers, err := models.Value[models.InstanceSettings, *string](u.Ctx, "custom_dns_servers", "id=0")
	if err != nil {
		return nil, err
	}
	resolver, _, _ := strings.Cut(phpvalue.OrEmpty(servers), ",")
	if resolver = strings.TrimSpace(resolver); resolver == "" {
		return nil, nil
	}
	addresses, err := dns.Lookup(u.Ctx, resolver, host, 2*time.Second)
	if err != nil {
		return nil, u.Ctx.Err()
	}
	return addresses, nil
}
