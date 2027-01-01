package remote

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

type localProcess struct {
	pid, parent string
	age         int
	args        string
}

var (
	muxFileName     = regexp.MustCompile(`^mux_(.+)_(\d+)$`)
	processLine     = regexp.MustCompile(`(?m)^\s*(\d+)\s+(\d+)\s+(\d+)\s+(.*)$`)
	sshProcess      = regexp.MustCompile(`(^|/)ssh[\s:]`)
	oldStyleMaster  = regexp.MustCompile(`(^|/)ssh -fN`)
	cloudflaredText = "cloudflared access ssh"
)

// CleanupMux is App\Jobs\CleanupStaleMultiplexedConnections. The sockets and processes are local to one node, so the
// scheduler of each node must call it. It is no queued job. The schedule of PHP
// skips it while multiplexing is off. PHP looks for the files of deleted servers a second time,
// which finds nothing new.
func (r *Runner) CleanupMux(ctx context.Context) error {
	if !r.config.MuxEnabled {
		return nil
	}
	if err := r.cleanupMuxFiles(ctx); err != nil {
		return err
	}
	if err := r.cleanupMasters(ctx); err != nil {
		return err
	}
	return r.cleanupTunnels(ctx)
}

func (r *Runner) cleanupMuxFiles(ctx context.Context) error {
	entries, err := os.ReadDir(r.sshDir("mux"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		exists, err := r.ownsMuxFile(ctx, entry.Name())
		if err != nil {
			return err
		}
		if !exists {
			r.removeMuxFile(ctx, entry.Name(), "server_not_found")
		} else if check, answered := r.socketControl(ctx, muxDir+entry.Name(), "check"); !answered || check.Code != 0 {
			r.removeMuxFile(ctx, entry.Name(), "connection_check_failed")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runner) ownsMuxFile(ctx context.Context, name string) (bool, error) {
	match := muxFileName.FindStringSubmatch(name)
	if match == nil {
		return false, nil
	}
	id, err := strconv.ParseInt(match[2], 10, 64)
	if err != nil || strconv.FormatInt(id, 10) != match[2] {
		return false, nil
	}
	err = r.DB.QueryRowContext(ctx, `SELECT id FROM servers WHERE id = $1 AND uuid = $2 AND deleted_at IS NULL`, id, match[1]).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// socketControl is SshMultiplexingHelper::runMuxSocketCommand(). False means that the master did not answer in time.
func (r *Runner) socketControl(ctx context.Context, socket, operation string) (Result, bool) {
	result, err := execute(ctx, []string{"ssh", "-F", "/dev/null", "-O", operation, "-o", "ControlPath=" + socket, "localhost"}, nil, r.config.MuxHealthCheckTimeout, nil, nil)
	return result, err == nil
}

func (r *Runner) removeMuxFile(ctx context.Context, name, reason string) {
	if !r.config.MuxOrphanReap {
		r.Log.InfoContext(ctx, "Stale mux file detected (dry-run, not removed)", "file", name, "reason", reason)
		return
	}
	socket := muxDir + name
	check, _ := r.socketControl(ctx, socket, "check")
	mark := ""
	if match := masterPID.FindStringSubmatch(check.Stdout + check.Stderr); match != nil {
		mark = retirementKey(match[1], socket)
		_ = r.Cache.Put(ctx, mark, "1", 0)
	}
	if stop, answered := r.socketControl(ctx, socket, "stop"); mark != "" && (!answered || stop.Code != 0) {
		_ = r.Cache.Forget(ctx, mark)
	}
	_ = os.Remove(filepath.Join(r.sshDir("mux"), name))
	r.Log.InfoContext(ctx, "Removed stale mux file", "file", name, "reason", reason)
}

// cleanupMasters kills the masters that do not own their socket. ControlPersist never ends them. A socket that exists
// but does not name its owner protects all its processes.
func (r *Runner) cleanupMasters(ctx context.Context) error {
	processes, err := listProcesses(ctx)
	if err != nil {
		return err
	}
	path := regexp.QuoteMeta(r.sshDir("mux")) + `/\S+`
	titled, option := regexp.MustCompile(`^ssh: (`+path+`) \[mux\]`), regexp.MustCompile(`ControlPath=(`+path+`)`)
	type owner struct {
		pid   string
		known bool
	}
	owners := map[string]owner{}
	for _, p := range processes {
		match := titled.FindStringSubmatch(p.args)
		if match == nil && oldStyleMaster.MatchString(p.args) {
			match = option.FindStringSubmatch(p.args)
		}
		if match == nil || p.age < r.config.MuxOrphanMinAge {
			continue
		}
		socket := match[1]
		if _, retiring, err := r.Cache.Get(ctx, retirementKey(p.pid, socket)); err != nil {
			return err
		} else if retiring {
			continue
		}
		current, checked := owners[socket]
		if !checked {
			if _, err := os.Stat(socket); err != nil {
				current.known = true
			} else if check, answered := r.socketControl(ctx, socket, "check"); answered {
				if match := masterPID.FindStringSubmatch(check.Stdout + check.Stderr); match != nil {
					current = owner{match[1], true}
				}
			}
			owners[socket] = current
		}
		if current.known && current.pid != p.pid {
			// A former master deletes its socket path on SIGTERM, also when a new master owns the path.
			r.reap(ctx, "ssh", p, syscall.SIGKILL)
		}
	}
	return nil
}

// cleanupTunnels ends the `cloudflared access ssh` processes without an ssh at the other end of their stdin. The parent
// is not enough, because `ssh -f` forks after it connects.
func (r *Runner) cleanupTunnels(ctx context.Context) error {
	processes, err := listProcesses(ctx)
	if err != nil {
		return err
	}
	clients := map[string]bool{}
	for _, p := range processes {
		if sshProcess.MatchString(p.args) {
			clients[p.pid] = true
		}
	}
	for _, p := range processes {
		if !clients[p.pid] && strings.Contains(p.args, cloudflaredText) && p.age >= r.config.MuxOrphanMinAge && !clients[p.parent] && !stdinHeld(p.pid, clients) {
			r.reap(ctx, "cloudflared", p, syscall.SIGTERM)
		}
	}
	return nil
}

// stdinHeld counts an unreadable stdin as held.
func stdinHeld(pid string, holders map[string]bool) bool {
	stdin, err := os.Readlink("/proc/" + pid + "/fd/0")
	if err != nil || !strings.HasPrefix(stdin, "pipe:") {
		return true
	}
	for holder := range holders {
		files, _ := os.ReadDir("/proc/" + holder + "/fd")
		for _, file := range files {
			if target, err := os.Readlink("/proc/" + holder + "/fd/" + file.Name()); err == nil && target == stdin {
				return true
			}
		}
	}
	return false
}

func (r *Runner) reap(ctx context.Context, kind string, p localProcess, signal syscall.Signal) {
	if !r.config.MuxOrphanReap {
		r.Log.InfoContext(ctx, "Orphaned "+kind+" process detected (dry-run, not killed)", "pid", p.pid, "etimes", p.age, "command", p.args)
		return
	}
	pid, err := strconv.Atoi(p.pid)
	if err != nil || pid <= 1 {
		return
	}
	_ = syscall.Kill(pid, signal)
	r.Log.InfoContext(ctx, "Killed orphaned "+kind+" process", "pid", p.pid, "etimes", p.age, "command", p.args)
}

func listProcesses(ctx context.Context) ([]localProcess, error) {
	result, err := execute(ctx, []string{"ps", "-ww", "-eo", "pid=,ppid=,etimes=,args="}, nil, 60, nil, nil)
	if err != nil || result.Code != 0 {
		return nil, err
	}
	var processes []localProcess
	for _, match := range processLine.FindAllStringSubmatch(result.Stdout, -1) {
		age, _ := strconv.Atoi(match[3])
		processes = append(processes, localProcess{match[1], match[2], age, match[4]})
	}
	return processes, nil
}
