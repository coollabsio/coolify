// Package connectioncheck tests the SSH connection and Docker of a server.
package connectioncheck

import (
	"context"
	"log"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/servertransfer"
	"app/models"
)

const (
	sshAttempts   = 2
	sshTimeout    = 10 * time.Second
	sshRetryDelay = 3 * time.Second
	dockerTimeout = 15 * time.Second
	probeCommand  = "cat " + serverstate.OwnerMarkerPath + " 2>/dev/null || true; ls -la / > /dev/null"
)

type check struct {
	*serverstate.Env
	server         *serverstate.Server
	stderr         string
	marker         string
	hostKeyChanged bool
}

// Run is ServerConnectionCheckJob::handle(): it tests SSH and Docker, and stores the result. A failure is a result of the
// check; the error is only that of the context.
func Run(ctx context.Context, env *serverstate.Env, server *serverstate.Server) error {
	if server.HasPlaceholderIP() {
		return nil
	}
	err := (&check{Env: env, server: server}).run(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		// An error here says nothing about the server.
		log.Printf("live: the connection check of server %d stopped, its state stays as it is", server.ID)
	}
	return nil
}

func (c *check) setState(ctx context.Context, reachable, usable bool) error {
	was := c.server.Settings
	if was.Reachable != reachable || was.Usable != usable {
		log.Printf("live: server %d is reachable=%t usable=%t, before reachable=%t usable=%t", c.server.ID, reachable, usable, was.Reachable, was.Usable)
	}
	return c.UpdateSettings(ctx, c.server, apiwrite.M("is_reachable", reachable, "is_usable", usable))
}

func (c *check) run(ctx context.Context) error {
	s := c.server
	wasReachable := s.Settings.Reachable
	wasNotified, err := c.Throttled(ctx, s.ID, `Server\Unreachable`)
	if err != nil {
		return err
	}
	if s.Settings.ForceDisabled {
		return c.setState(ctx, false, false)
	}
	enforced := c.Remote.HostKeyMode(s.Server) == "enforce"
	if enforced {
		// Enforce mode cannot connect without the key, so the check reads the key also of an unreachable server.
		if err := c.Remote.LearnHostKey(ctx, s.Server, true); err != nil {
			return err
		}
	}
	reachable, err := c.connect(ctx)
	if err != nil {
		return err
	}
	if c.hostKeyChanged {
		if c.hostKeyChanged, err = c.RecordHostKeyMismatch(ctx, s, c.stderr); err != nil {
			return err
		}
	}
	if !reachable && c.hostKeyChanged && enforced {
		// In enforce mode a changed host key blocks every connection: stop without the retry threshold.
		return c.setState(ctx, false, false)
	}
	if !reachable {
		if s.Unreachable, err = c.CountUnreachable(ctx, s.ID); err != nil || s.Unreachable < serverstate.UnreachableThreshold {
			return err
		}
		if err := c.setState(ctx, false, false); err != nil || wasNotified {
			return err
		}
		return c.ReachabilityChanged(ctx, s.ID)
	}
	if owner, err := c.ClaimedElsewhere(ctx, s, c.marker); err != nil {
		return err
	} else if owner != "" {
		return c.release(ctx, owner)
	}
	// Warn mode connects without a pinned key. Commands do not scan an unreachable server, so learn the key now.
	if err := c.Remote.LearnHostKey(ctx, s.Server, true); err != nil {
		return err
	}
	usable, err := c.docker(ctx)
	if err != nil {
		return err
	}
	if err := c.setState(ctx, true, usable); err != nil {
		return err
	}
	if s.Unreachable > 0 {
		if err := c.Save(ctx, c.DB, s, apiwrite.M("unreachable_count", 0), nil); err != nil {
			return err
		}
	}
	if !wasReachable || wasNotified {
		return c.ReachabilityChanged(ctx, s.ID)
	}
	return nil
}

// release stops the management of a server that another Coolify instance has claimed.
func (c *check) release(ctx context.Context, owner string) error {
	if err := c.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		server, err := models.Load[models.Server](u.Ctx, "id=$1", c.server.ID)
		if err != nil || server == nil {
			return err
		}
		return servertransfer.Release(u, server, owner)
	}); err != nil {
		return err
	}
	log.Printf("live: another Coolify instance claimed server %d; this instance stopped managing it", c.server.ID)
	return c.Notify(ctx, c.server.TeamID, `Internal\GeneralNotification`, handoff.Args{
		"message": "Server '" + c.server.Name + "' is now managed by " + owner + ". This instance stopped managing it.", "success": false,
	})
}

// connect tries the SSH login again once, which absorbs a short network problem.
func (c *check) connect(ctx context.Context) (bool, error) {
	for attempt := range sshAttempts {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return false, ctx.Err()
			case <-time.After(sshRetryDelay):
			}
		}
		result, err := c.Remote.RunOnce(ctx, c.server.Server, []string{probeCommand}, sshTimeout, true)
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if err != nil {
			continue // A timeout or an unusable key: the server is not reachable for Coolify.
		}
		c.stderr = result.Stderr
		c.hostKeyChanged = strings.Contains(c.stderr, "REMOTE HOST IDENTIFICATION HAS CHANGED") || strings.Contains(c.stderr, "Host key verification failed")
		if result.Code == 0 {
			c.marker = strings.TrimSpace(result.Stdout)
			return true, nil
		}
		if c.hostKeyChanged {
			return false, nil
		}
	}
	return false, nil
}

// docker reports whether the Docker Engine answers, and saves the versions of Docker and Compose.
func (c *check) docker(ctx context.Context) (bool, error) {
	output, err := c.dockerCommand(ctx, "docker version --format json")
	if err != nil || output == "" {
		return false, err
	}
	version, usable := serverstate.DockerVersion(output)
	if version != "" {
		if err := c.RememberVersion(ctx, c.server, "docker", version); err != nil {
			return false, err
		}
	}
	if output, err = c.dockerCommand(ctx, "docker compose version --short"); err != nil {
		return false, err
	}
	if version := serverstate.ParseVersion(output); version != "" {
		if err := c.RememberVersion(ctx, c.server, "compose", version); err != nil {
			return false, err
		}
	}
	return usable, nil
}

// dockerCommand returns "" when the command fails. It uses the shared connection, because the probe proved a fresh
// login already and each login opens a session on the server.
func (c *check) dockerCommand(ctx context.Context, command string) (string, error) {
	result, err := c.Remote.RunOnce(ctx, c.server.Server, []string{"timeout -k 5s 10s " + command}, dockerTimeout, false)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil || result.Code != 0 {
		return "", nil
	}
	return remote.SanitizeUTF8(strings.TrimSpace(result.Stdout)), nil
}
