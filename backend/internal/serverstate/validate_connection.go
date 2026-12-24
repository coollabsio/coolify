package serverstate

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/remote"
)

// ValidateConnection is Server::validateConnection(). It tests a fresh SSH login once and saves whether the server is
// reachable. problem is "" when the login works, and err means that the state could not be read or saved.
func (e *Env) ValidateConnection(ctx context.Context, s *Server) (problem string, err error) {
	return e.validate(ctx, s, false)
}

// KeyWorks tests a login with another key. A failure does not make the server unreachable, because its own key still works.
func (e *Env) KeyWorks(ctx context.Context, s *Server, privateKeyID int64) (bool, error) {
	base, probe := *s.Server, *s
	base.PrivateKeyID = sql.NullInt64{Int64: privateKeyID, Valid: true}
	probe.Server = &base
	problem, err := e.validate(ctx, &probe, true)
	s.Settings = base.Settings
	return problem == "", err
}

func (e *Env) validate(ctx context.Context, s *Server, justCheckingNewKey bool) (problem string, err error) {
	// A validation enables a disabled self-hosted server again, but only when the connection works.
	enabling := s.Settings.ForceDisabled && !e.Cloud && !s.IsTransferredAway() && !s.HasPlaceholderIP()
	if enabling {
		if err := e.forceDisabled(ctx, s, false); err != nil {
			return "", err
		}
	}
	if s.Skip() {
		return "Server skipped.", nil
	}
	failure := e.login(ctx, s)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if failure == nil {
		return "", e.connected(ctx, s)
	}
	if enabling {
		if err := e.forceDisabled(ctx, s, true); err != nil {
			return "", err
		}
		if err := e.Remote.DeleteServerKey(s.UUID); err != nil {
			return "", err
		}
	}
	problem = failure.Error()
	if problem == remote.HostKeyChangedMessage {
		if changed, err := e.RecordHostKeyMismatch(ctx, s, ""); err != nil {
			return "", err
		} else if !changed {
			problem = "SSH host key verification failed, but the server still sends the trusted host key."
		}
	}
	if justCheckingNewKey {
		return problem, nil
	}
	return problem, e.setReachable(ctx, s, false)
}

func (e *Env) login(ctx context.Context, s *Server) error {
	// Enforce mode cannot connect without the key, so it reads the key first. Warn mode learns it after the connection.
	if e.Remote.HostKeyMode(s.Server) == "enforce" {
		if err := e.Remote.LearnHostKey(ctx, s.Server, true); err != nil {
			return err
		}
	}
	// One attempt only: retries would repeat failed logins on a host that may not belong to the user.
	if _, err := e.Remote.Run(ctx, s.Server, []string{"ls /"}, remote.Opts{DisableMultiplexing: true, MaxAttempts: 1}); err != nil {
		return err
	}
	return e.Remote.LearnHostKey(ctx, s.Server, true)
}

func (e *Env) connected(ctx context.Context, s *Server) error {
	if err := e.refundValidation(ctx, s); err != nil {
		return err
	}
	if s.Unreachable > 0 {
		if _, err := e.DB.ExecContext(ctx, "UPDATE servers SET unreachable_count = 0, updated_at = $2 WHERE id = $1 AND deleted_at IS NULL", s.ID, e.stamp()); err != nil {
			return err
		}
		s.Unreachable = 0
	}
	return e.setReachable(ctx, s, true)
}

func (e *Env) setReachable(ctx context.Context, s *Server, reachable bool) error {
	if s.Settings.Reachable == reachable {
		return nil
	}
	if err := e.UpdateSettings(ctx, s, apiwrite.M("is_reachable", reachable)); err != nil {
		return err
	}
	return e.ReachabilityChanged(ctx, s.ID)
}

func (e *Env) forceDisabled(ctx context.Context, s *Server, disabled bool) error {
	if err := e.UpdateSettings(ctx, s, apiwrite.M("force_disabled", disabled)); err != nil {
		return err
	}
	s.Settings.ForceDisabled = disabled
	return nil
}

// refundValidation gives a successful connection its attempt of Server::throttleValidation() back.
func (e *Env) refundValidation(ctx context.Context, s *Server) error {
	if !e.Cloud {
		return nil
	}
	var seconds int64
	if err := e.DB.QueryRowContext(ctx, "SELECT server_validation_rate_limit_seconds FROM instance_settings WHERE id = 0").Scan(&seconds); err != nil {
		return err
	}
	window := time.Duration(seconds) * time.Second
	for _, key := range []string{"server-validation:ip:" + strings.ToLower(remote.NormalizeIP(s.IP)), fmt.Sprintf("server-validation:team:%d", s.TeamID)} {
		if attempts, _, err := e.Cache.Get(ctx, key); err != nil {
			return err
		} else if apiwrite.Int(attempts) <= 0 {
			continue
		}
		if _, err := e.Cache.Add(ctx, key+":timer", fmt.Sprint(e.Now().Add(window).Unix()), window); err != nil {
			return err
		}
		if _, err := e.Cache.Add(ctx, key, "0", window); err != nil {
			return err
		}
		if err := e.Cache.Values.Decr(ctx, e.Cache.Prefix+key).Err(); err != nil {
			return err
		}
	}
	return nil
}
