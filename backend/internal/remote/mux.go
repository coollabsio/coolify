package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
)

// muxDir is fixed in SshMultiplexingHelper::muxSocket(), and Go must use the same sockets. Only tests change it.
var muxDir = "/var/www/html/storage/app/ssh/mux/"

// checkedFor is the time in which commands reuse a master without a new check. Each check starts two ssh processes, and
// a deployment runs many short commands.
const checkedFor = 10 * time.Second

// checkedMaster is the socket file of a master that passed the check.
type checkedMaster struct {
	socket os.FileInfo
	at     time.Time
}

func muxSocket(s *Server) string { return fmt.Sprintf("%smux_%s_%d", muxDir, s.UUID, s.ID) }

func muxLockKey(s *Server) string { return "ssh_mux_lock_" + hostname() + "_" + s.UUID }

func (r *Runner) muxOptions(s *Server) []string {
	return []string{"-o", "ControlMaster=auto", "-o", "ControlPath=" + muxSocket(s), "-o", "ControlPersist=" + r.config.MuxPersistTime}
}

// ensureMaster opens or reuses the multiplexed connection. False means that the command connects directly.
func (r *Runner) ensureMaster(ctx context.Context, s *Server, key privateKey) bool {
	if r.masterReusable(ctx, s, key) {
		return true
	}
	ok := false
	err := r.masterLock(ctx, s, func(ctx context.Context) (err error) {
		if ok = r.masterReusable(ctx, s, key); ok {
			return nil
		}
		check, answered := r.muxControl(ctx, s, "check")
		if ctx.Err() != nil {
			// A check that the context ended says nothing about the master, so its socket stays.
			return ctx.Err()
		}
		if answered && check.Code == 0 {
			r.StopMaster(ctx, s)
		} else if !answered {
			// A wedged master accepts on its socket but never answers. Without the file a new master can bind.
			_ = os.Remove(muxSocket(s))
		}
		ok, err = r.openMaster(ctx, s, key)
		return err
	})
	if err != nil {
		r.Log.WarnContext(ctx, "SSH multiplexing failed, falling back to non-multiplexed connection", "server", s.UUID, "error", Redact(err.Error(), nil, nil))
		return false
	}
	return ok
}

// openMaster runs `true` and exits. Only a master that ControlPersist moves to the background stays.
func (r *Runner) openMaster(ctx context.Context, s *Server, key privateKey) (bool, error) {
	if err := r.assertNotDisabled(ctx, s); err != nil {
		return false, err
	}
	argv := append([]string{"ssh"}, r.muxOptions(s)...)
	argv = append(argv, proxyCommand(s)...)
	common, err := r.commonOptions(ctx, s, key, "-p")
	if err != nil {
		return false, err
	}
	host, err := userAtHost(s)
	if err != nil {
		return false, err
	}
	result, err := execute(ctx, append(append(argv, common...), "--", host, "true"), nil, 60, nil, nil)
	if err != nil {
		return false, err
	}
	r.noticeHostKeyMismatch(ctx, s, result.Stderr)
	return result.Code == 0, nil
}

// masterReusable checks the master, unless it passed the check a moment ago. A master that any process stopped or replaced
// has no socket file or another one, so it is checked again. Retry forgets the check after a failure.
func (r *Runner) masterReusable(ctx context.Context, s *Server, key privateKey) bool {
	path := muxSocket(s)
	// Read the file before the check, so that the result cannot count for a master that replaces this one meanwhile.
	socket, statErr := os.Stat(path)
	if last, ok := r.checked.Load(path); ok && statErr == nil {
		last := last.(checkedMaster)
		if time.Since(last.at) < checkedFor && os.SameFile(last.socket, socket) && last.socket.ModTime().Equal(socket.ModTime()) {
			return true
		}
	}
	check, answered := r.muxControl(ctx, s, "check")
	if !answered || check.Code != 0 || r.config.MuxHealthCheckEnabled && !r.masterHealthy(ctx, s, key) {
		r.checked.Delete(path)
		return false
	}
	if statErr == nil {
		r.checked.Store(path, checkedMaster{socket, time.Now()})
	}
	return true
}

// masterHealthy makes a round trip through the master. A master that refuses new sessions prints a
// mux_client_ error, and ssh then connects directly.
func (r *Runner) masterHealthy(ctx context.Context, s *Server, key privateKey) bool {
	argv := append([]string{"ssh", "-o", "ControlMaster=no", "-o", "ControlPath=" + muxSocket(s)}, proxyCommand(s)...)
	common, err := r.commonOptions(ctx, s, key, "-p")
	if err != nil {
		return false
	}
	host, err := userAtHost(s)
	if err != nil {
		return false
	}
	timeout := max(r.config.MuxHealthCheckTimeout, r.connectionTimeout(s))
	result, err := execute(ctx, append(append(argv, common...), "--", host, `echo "health_check_ok"`), nil, timeout, nil, nil)
	return err == nil && !strings.Contains(result.Stderr, "mux_client_") && result.Code == 0 && strings.Contains(result.Stdout, "health_check_ok")
}

// muxControl returns false when the master does not answer in time.
func (r *Runner) muxControl(ctx context.Context, s *Server, operation string) (Result, bool) {
	host, err := userAtHost(s)
	if err != nil {
		return Result{Code: 255}, true
	}
	argv := append([]string{"ssh", "-F", "/dev/null", "-O", operation, "-o", "ControlPath=" + muxSocket(s)}, proxyCommand(s)...)
	result, err := execute(ctx, append(argv, "--", host), nil, r.config.MuxHealthCheckTimeout, nil, nil)
	return result, err == nil
}

var masterPID = regexp.MustCompile(`pid=(\d+)`)

// StopMaster is removeMuxFile(): the next command connects again with the current user, address and host key.
func (r *Runner) StopMaster(ctx context.Context, s *Server) {
	check, _ := r.muxControl(ctx, s, "check")
	mark := ""
	if match := masterPID.FindStringSubmatch(check.Stdout + check.Stderr); match != nil {
		// The cleanup job of PHP must not kill a master that only finishes its open sessions.
		mark = retirementKey(match[1], muxSocket(s))
		_ = r.Cache.Put(ctx, mark, "1", 0)
	}
	if stop, answered := r.muxControl(ctx, s, "stop"); answered && stop.Code == 0 {
		return
	}
	if mark != "" {
		// Also when ctx ended meanwhile, because the mark has no end.
		_ = r.Cache.Forget(context.WithoutCancel(ctx), mark)
	}
	_ = os.Remove(muxSocket(s))
}

// StopMasterAfterHostKeyChange takes the connection lock, so no process opens a connection with the old settings meanwhile.
func (r *Runner) StopMasterAfterHostKeyChange(ctx context.Context, s *Server) {
	err := r.masterLock(ctx, s, func(ctx context.Context) error {
		r.StopMaster(ctx, s)
		return nil
	})
	if errors.Is(err, ErrLockTimeout) {
		r.StopMaster(ctx, s)
	}
}

// masterLock is the lock around each change of the master. The checks, the stop and the connect in it can together take
// much longer than SSH_MUX_LOCK_TTL, and PHP takes the same lock with that time. So the work ends before the lock does.
func (r *Runner) masterLock(ctx context.Context, s *Server, run func(ctx context.Context) error) error {
	return BlockUntil(ctx, r.Cache, muxLockKey(s), time.Duration(r.config.MuxLockTTL)*time.Second, time.Duration(r.config.MuxLockTimeout)*time.Second, run)
}

func retirementKey(pid, socket string) string {
	scope, err := os.Readlink("/proc/self/ns/pid")
	if err != nil || scope == "" {
		scope = "unknown"
	}
	started := ""
	if stat, err := os.ReadFile("/proc/" + pid + "/stat"); err == nil {
		if i := strings.LastIndexByte(string(stat), ')'); i >= 0 {
			if fields := strings.Fields(string(stat[i+1:])); len(fields) > 19 {
				started = fields[19]
			}
		}
	}
	sum := sha256.Sum256([]byte(hostname() + "|" + scope + "|" + pid + "|" + started + "|" + socket))
	return "ssh_mux_retiring_" + hex.EncodeToString(sum[:])
}
