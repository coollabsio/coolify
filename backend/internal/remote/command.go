package remote

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

func (r *Runner) connectionTimeout(s *Server) int {
	if s.Settings.ConnectionTimeout.Valid && s.Settings.ConnectionTimeout.Int64 > 0 {
		return int(s.Settings.ConnectionTimeout.Int64)
	}
	return r.config.ConnectionTimeout
}

func proxyCommand(s *Server) []string {
	if !s.Settings.CloudflareTunnel {
		return nil
	}
	return []string{"-o", "ProxyCommand=cloudflared access ssh --hostname %h"}
}

// userAtHost refuses values that ssh and scp read as an option.
func userAtHost(s *Server) (string, error) {
	if strings.HasPrefix(s.User, "-") || strings.HasPrefix(s.IP, "-") {
		return "", &Error{Message: `The SSH user and the server IP must not start with "-".`}
	}
	return s.User + "@" + s.IP, nil
}

// assertNotDisabled reads the saved flag too: a job that loaded the server before a transfer finished must stop.
func (r *Runner) assertNotDisabled(ctx context.Context, s *Server) error {
	if s.IsNode {
		return nil
	}
	disabled := s.Settings.ForceDisabled
	if !disabled && !s.Enabling {
		err := r.DB.QueryRowContext(ctx, `SELECT COALESCE(bool_or(force_disabled), false) FROM server_settings WHERE server_id = $1`, s.ID).Scan(&disabled)
		if err != nil {
			return fmt.Errorf("read server state: %w", err)
		}
	}
	if disabled {
		return &Error{Message: "Server is disabled."}
	}
	return nil
}

func limited(seconds int, program string) []string {
	if seconds <= 0 {
		return []string{program}
	}
	return []string{"timeout", strconv.Itoa(seconds), program}
}

func (r *Runner) sshArgv(ctx context.Context, s *Server, command string, noMux bool, timeout int, first ...string) ([]string, error) {
	if err := r.assertNotDisabled(ctx, s); err != nil {
		return nil, err
	}
	key, err := r.loadKey(ctx, s)
	if err != nil {
		return nil, err
	}
	if err := r.syncKeyFile(ctx, key); err != nil {
		return nil, err
	}
	argv := append(limited(timeout, "ssh"), first...)
	if !noMux && r.config.MuxEnabled && r.ensureMaster(ctx, s, key) {
		argv = append(argv, r.muxOptions(s)...)
	}
	argv = append(argv, proxyCommand(s)...)
	common, err := r.commonOptions(ctx, s, key, "-p")
	if err != nil {
		return nil, err
	}
	host, err := userAtHost(s)
	if err != nil {
		return nil, err
	}
	return append(append(argv, common...), "--", host, command), nil
}

var (
	sshSoftware = regexp.MustCompile(`remote software version (\S+)`)
	keyExchange = regexp.MustCompile(`kex: algorithm: (\S+)`)
)

// Probe is probeConnection(): the SSH server software and the key exchange algorithm, "" when unknown.
func (r *Runner) Probe(ctx context.Context, s *Server) (software, algorithm string, err error) {
	argv, err := r.sshArgv(ctx, s, "true", true, r.connectionTimeout(s)+10, "-o", "LogLevel=DEBUG1")
	if err != nil {
		return "", "", err
	}
	result, err := r.execute(ctx, argv, nil, 60, nil, nil)
	if err != nil {
		return "", "", err
	}
	if match := sshSoftware.FindStringSubmatch(result.Stderr); match != nil {
		software = match[1]
	}
	if match := keyExchange.FindStringSubmatch(result.Stderr); match != nil {
		algorithm = match[1]
	}
	return software, algorithm, nil
}

func (r *Runner) scpArgv(ctx context.Context, s *Server, paths func(host string) []string) ([]string, error) {
	if err := r.assertNotDisabled(ctx, s); err != nil {
		return nil, err
	}
	key, err := r.loadKey(ctx, s)
	if err != nil {
		return nil, err
	}
	argv := limited(r.config.CommandTimeout, "scp")
	if s.isIPv6() {
		argv = append(argv, "-6")
	}
	if r.config.MuxEnabled && r.ensureMaster(ctx, s, key) {
		argv = append(argv, r.muxOptions(s)...)
	}
	argv = append(argv, proxyCommand(s)...)
	common, err := r.commonOptions(ctx, s, key, "-P")
	if err != nil {
		return nil, err
	}
	host := s.User + "@[" + s.IP + "]"
	if !s.isIPv6() {
		if host, err = userAtHost(s); err != nil {
			return nil, err
		}
	}
	return append(append(append(argv, common...), "--"), paths(host)...), nil
}

func (r *Runner) commonOptions(ctx context.Context, s *Server, key privateKey, portFlag string) ([]string, error) {
	hostKey, err := r.hostKeyOptions(ctx, s)
	if err != nil {
		return nil, err
	}
	options := append([]string{"-i", key.path}, hostKey...)
	return append(options,
		"-o", "PasswordAuthentication=no",
		"-o", "ConnectTimeout="+strconv.Itoa(r.connectionTimeout(s)),
		"-o", "ServerAliveInterval="+strconv.Itoa(r.config.ServerInterval),
		"-F", "/dev/null", "-o", "IdentitiesOnly=yes",
		"-o", "ClearAllForwardings=yes", "-o", "ForwardAgent=no",
		"-o", "RequestTTY=no",
		"-o", "LogLevel=ERROR",
		portFlag, strconv.Itoa(s.Port)), nil
}
