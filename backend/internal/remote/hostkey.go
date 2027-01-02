package remote

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/phpvalue"
)

// HostKeyChangedMessage replaces the ssh error when enforce mode refuses a changed host key.
const HostKeyChangedMessage = "The SSH host key of this server changed, so Coolify did not connect. An admin must check the new key on the Security page of the server."

const (
	maxScanTimeout     = 30
	maxHeldWarning     = 16384
	hostKeyColumnsRead = `SELECT ssh_host_key, is_ssh_host_key_check_disabled, is_ssh_host_key_check_enforced FROM server_settings WHERE id = $1`
)

var hostKeyWarning = regexp.MustCompile(`\A@+\r?\n@[\s\x0b]+WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED![\s\x0b]+@\r?\n@+\r?\n` +
	`(?:[^@\r\n].*\r?\n){0,20}?Offending .+ key in .+\r?\n(?:  remove with:\r?\n  ssh-keygen .+\r?\n)?` +
	`(?:(?:.+ is disabled to avoid man-in-the-middle attacks\.|UpdateHostkeys is disabled because the host key is not trusted\.)\r?\n)*`)

// StripHostKeyWarning removes the changed host key warning of OpenSSH from the start of stderr. A later
// warning is from a program on the server, such as git, and stays.
func StripHostKeyWarning(output string) string {
	return output[len(hostKeyWarning.FindString(output)):]
}

// warningFilter holds the start of a stderr stream while it can still be the changed host key warning.
type warningFilter struct {
	held   string
	passed bool
}

func (f *warningFilter) next(chunk string, final bool) string {
	if f.passed {
		return chunk
	}
	f.held += chunk
	if !final && mayBeWarning(f.held) {
		return ""
	}
	f.passed = true
	return StripHostKeyWarning(f.held)
}

func mayBeWarning(output string) bool {
	if output == "" {
		return true
	}
	if output[0] != '@' || len(output) > maxHeldWarning {
		return false
	}
	match := hostKeyWarning.FindString(output)
	if match == "" {
		return true
	}
	// The rest of the warning can follow until a complete line arrives that is not part of it.
	rest := output[len(match):]
	return !strings.Contains(rest, "\n") || strings.HasPrefix(rest, "  remove with:")
}

func hostKeyAlias(s *Server) string { return "coolify-" + s.UUID }

// HostKeyMode is "warn", "enforce" or "off". A team can make its server stricter than the instance.
func (r *Runner) HostKeyMode(s *Server) string {
	switch {
	case r.config.HostKeyChecking == "off" || s.Settings.HostKeyDisabled:
		return "off"
	case r.config.HostKeyChecking == "enforce" || s.Settings.HostKeyEnforced:
		return "enforce"
	}
	return "warn"
}

// ProbeAddress tests an unsaved endpoint without reading or replacing the saved endpoint's pin.
func (s *Server) ProbeAddress(ip string, port int) {
	s.IP, s.Port = NormalizeIP(ip), port
	s.Settings.HostKey = sql.NullString{}
	s.addressProbe = true
}

func (r *Runner) hostKeyOptions(ctx context.Context, s *Server) ([]string, error) {
	// A job that loaded the server before an admin changed the host key must not connect with the old settings.
	var key sql.NullString
	var disabled, enforced bool
	switch err := r.DB.QueryRowContext(ctx, hostKeyColumnsRead, s.Settings.ID).Scan(&key, &disabled, &enforced); {
	case err == nil:
		s.Settings.HostKeyDisabled, s.Settings.HostKeyEnforced = disabled, enforced
		if !s.addressProbe {
			s.Settings.HostKey = key
		}
	case !errors.Is(err, sql.ErrNoRows):
		return nil, fmt.Errorf("read host key settings: %w", err)
	}
	if err := r.LearnHostKey(ctx, s, false); err != nil {
		return nil, err
	}
	mode := r.HostKeyMode(s)
	unchecked := []string{"-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null"}
	if mode == "off" {
		return unchecked, nil
	}
	if !phpvalue.Filled(s.Settings.HostKey.String) {
		if mode != "enforce" {
			return unchecked, nil
		}
		message := "SSH connection failed: Coolify could not read the SSH host key of the server"
		if reason, _, _ := r.Cache.Get(ctx, r.scanFailedKey(s)); phpvalue.Filled(reason) {
			return nil, &Error{message + ": " + reason, 255}
		}
		return nil, &Error{message + ".", 255}
	}
	path, err := r.syncKnownHosts(s)
	if err != nil {
		return nil, err
	}
	strict := "no"
	if mode == "enforce" {
		strict = "yes"
	}
	return []string{"-o", "HostKeyAlias=" + hostKeyAlias(s), "-o", "UserKnownHostsFile=" + path, "-o", "StrictHostKeyChecking=" + strict}, nil
}

func (r *Runner) scanFailedKey(s *Server) string {
	return "ssh_host_key_scan_failed_" + r.HostKeyMode(s) + "_" + s.UUID
}

// LearnHostKey pins the key that the server sends on the first connection. After a failed scan it waits
// before it scans again. The connection check passes evenIfUnreachable, commands do not.
func (r *Runner) LearnHostKey(ctx context.Context, s *Server, evenIfUnreachable bool) error {
	mode := r.HostKeyMode(s)
	if mode == "off" || phpvalue.Filled(s.Settings.HostKey.String) {
		return nil
	}
	if s.addressProbe {
		key, reason, err := r.ScanHostKey(ctx, s)
		if err != nil {
			return err
		}
		if key == "" && mode == "enforce" {
			return &Error{"SSH connection failed: Coolify could not read the SSH host key of the server: " + reason, 255}
		}
		s.Settings.HostKey = sql.NullString{String: key, Valid: key != ""}
		return nil
	}
	if _, failed, err := r.Cache.Get(ctx, r.scanFailedKey(s)); err != nil {
		return fmt.Errorf("read host key scan state: %w", err)
	} else if failed || (!evenIfUnreachable && s.Unreachable > 0) {
		return nil
	}
	wait := time.Duration(0)
	if mode == "enforce" {
		wait = time.Duration(r.scanTimeout(s)+5) * time.Second
	}
	err := block(ctx, r.Cache, "ssh_host_key_learn_"+s.UUID, (maxScanTimeout+25)*time.Second, wait, func() error { return r.learn(ctx, s, mode) })
	if errors.Is(err, ErrLockTimeout) {
		if mode == "enforce" {
			_, err = r.loadPinned(ctx, s)
			return err
		}
		return nil
	}
	return err
}

func (r *Runner) learn(ctx context.Context, s *Server, mode string) error {
	if pinned, err := r.loadPinned(ctx, s); pinned || err != nil {
		return err
	}
	key, reason, err := r.ScanHostKey(ctx, s)
	if err != nil {
		return err
	}
	if key == "" {
		retry := 600 * time.Second
		if mode == "enforce" {
			retry = 60 * time.Second
		}
		return r.Cache.Put(ctx, r.scanFailedKey(s), reason, retry)
	}
	source := "tofu"
	if s.Settings.Usable {
		source = "upgrade"
	}
	now := r.Now().UTC().Format(time.DateTime)
	result, err := r.DB.ExecContext(ctx, `UPDATE server_settings SET ssh_host_key = $1, ssh_host_key_source = $2, ssh_host_key_trusted_at = $3,
		ssh_host_key_pending = NULL, updated_at = $3 WHERE id = $4 AND ssh_host_key IS NULL`, key, source, now, s.Settings.ID)
	if err != nil {
		return fmt.Errorf("pin host key: %w", err)
	}
	if count, _ := result.RowsAffected(); count == 0 {
		_, err := r.loadPinned(ctx, s)
		return err
	}
	s.Settings.HostKey = sql.NullString{String: key, Valid: true}
	// An open multiplexed connection was made without the pinned key.
	r.StopMaster(ctx, s)
	return nil
}

func (r *Runner) loadPinned(ctx context.Context, s *Server) (bool, error) {
	var key sql.NullString
	err := r.DB.QueryRowContext(ctx, `SELECT ssh_host_key FROM server_settings WHERE id = $1`, s.Settings.ID).Scan(&key)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("read pinned host key: %w", err)
	}
	if !phpvalue.Filled(key.String) {
		return false, nil
	}
	s.Settings.HostKey = key
	return true, nil
}

func (r *Runner) scanTimeout(s *Server) int { return min(r.connectionTimeout(s), maxScanTimeout) }

// ScanHostKey reads the key that the server sends now. Every login method is off, so the probe offers no
// key and runs no command. The key is "" and reason has the ssh error when the scan failed.
func (r *Runner) ScanHostKey(ctx context.Context, s *Server) (key, reason string, err error) {
	host, err := userAtHost(s)
	if err != nil {
		return "", "", err
	}
	directory := r.sshDir("known_hosts")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return "", "", fmt.Errorf("create known_hosts directory: %w", err)
	}
	r.giveToOwner(directory)
	file := filepath.Join(directory, "scan_"+s.UUID+"_"+randomName())
	defer func() { _, _ = os.Remove(file), os.Remove(file+".old") }()
	argv := append([]string{"ssh"}, proxyCommand(s)...)
	argv = append(argv, "-F", "/dev/null", "-o", "HostKeyAlias="+hostKeyAlias(s),
		"-o", "UserKnownHostsFile="+file, "-o", "GlobalKnownHostsFile=/dev/null",
		"-o", "StrictHostKeyChecking=accept-new", "-o", "BatchMode=yes",
		"-o", "PubkeyAuthentication=no", "-o", "PasswordAuthentication=no", "-o", "KbdInteractiveAuthentication=no",
		"-o", "HostbasedAuthentication=no",
		"-o", "ConnectTimeout="+strconv.Itoa(r.scanTimeout(s)), "-o", "LogLevel=ERROR",
		"-p", strconv.Itoa(s.Port), "--", host, "true")
	result, err := execute(ctx, argv, nil, r.scanTimeout(s)+5, nil, nil)
	if ctx.Err() != nil {
		return "", "", ctx.Err()
	}
	content, _ := os.ReadFile(file)
	key = NormalizeHostKeys(string(content))
	if err != nil {
		return key, "The connection timed out.", nil
	}
	return key, phpvalue.Shorten(phpvalue.Trim(result.Stderr), 300), nil
}

var (
	hostKeyType = regexp.MustCompile(`^(ssh-(ed25519|rsa|dss)|ecdsa-sha2-nistp(256|384|521)|sk-(ssh-ed25519|ecdsa-sha2-nistp256)@openssh\.com)$`)
	newline     = regexp.MustCompile(`\r\n|[\n\x0b\x0c\r]`)
)

// NormalizeHostKeys keeps the valid "type base64" pairs of known_hosts or public key lines.
func NormalizeHostKeys(input string) string {
	var keys []string
	for _, line := range newline.Split(input, -1) {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0][0] == '#' || fields[0][0] == '@' {
			continue
		}
		if !hostKeyType.MatchString(fields[0]) {
			fields = fields[1:]
		}
		if len(fields) < 2 || !hostKeyType.MatchString(fields[0]) || blobType(fields[1]) != fields[0] {
			continue
		}
		if key := fields[0] + " " + fields[1]; !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	return strings.Join(keys, "\n")
}

func blobType(blob string) string {
	data, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(blob, "="))
	if err != nil || len(data) < 4 {
		return ""
	}
	if length := uint64(binary.BigEndian.Uint32(data)); uint64(len(data)) >= 4+length {
		return string(data[4 : 4+length])
	}
	return ""
}

// knownHostsFile is the path and the content of the known_hosts file for one pinned key.
func (r *Runner) knownHostsFile(serverUUID, pinnedKey string) (path, content string) {
	var lines strings.Builder
	for key := range strings.SplitSeq(pinnedKey, "\n") {
		if key != "" && key != "0" {
			fmt.Fprintf(&lines, "coolify-%s %s\n", serverUUID, key)
		}
	}
	sum := sha256.Sum256([]byte(lines.String()))
	return filepath.Join(r.sshDir("known_hosts"), "known_hosts_"+serverUUID+"_"+hex.EncodeToString(sum[:])[:16]), lines.String()
}

func (r *Runner) syncKnownHosts(s *Server) (string, error) {
	path, content := r.knownHostsFile(s.UUID, s.Settings.HostKey.String)
	directory := filepath.Dir(path)
	if current, err := os.ReadFile(path); err != nil || string(current) != content {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			return "", fmt.Errorf("create known_hosts directory: %w", err)
		}
		if err := replaceFile(path, content); err != nil {
			return "", fmt.Errorf("write known_hosts file: %w", err)
		}
	}
	r.giveToOwner(directory, path)
	return path, nil
}

// noticeHostKeyMismatch asks for one connection check when ssh reports a changed key of this server.
// A program on the server can print the same text for its own SSH connection, so the server must be named.
func (r *Runner) noticeHostKeyMismatch(ctx context.Context, s *Server, stderr string) {
	if r.OnHostKeyMismatch == nil ||
		!strings.Contains(stderr, "REMOTE HOST IDENTIFICATION HAS CHANGED") && !strings.Contains(stderr, "Host key verification failed") ||
		!strings.Contains(stderr, hostKeyAlias(s)) && !strings.Contains(stderr, "/known_hosts_"+s.UUID+"_") {
		return
	}
	if first, err := r.Cache.Add(ctx, "ssh_host_key_mismatch_noticed_"+s.UUID, "1", 600*time.Second); err == nil && first {
		r.OnHostKeyMismatch(ctx, s.ID)
	}
}
