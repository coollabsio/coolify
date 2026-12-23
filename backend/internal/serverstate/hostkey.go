package serverstate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
)

var fingerprint = regexp.MustCompile(`SHA256:[A-Za-z0-9+/]+`)

func subset(values, of []string) bool {
	return !slices.ContainsFunc(values, func(value string) bool { return !slices.Contains(of, value) })
}

func digest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// RecordHostKeyMismatch is Server::recordHostKeyMismatch(). It returns true when the server sends a key that is not
// pinned, and saves that key as pending. The model comment in PHP explains the limits on scans and reports.
func (e *Env) RecordHostKeyMismatch(ctx context.Context, s *Server, stderr string) (bool, error) {
	pending := s.PendingHostKey.String
	isPending := strings.TrimSpace(pending) != ""
	if shown := fingerprint.FindAllString(stderr, -1); isPending && len(shown) > 0 {
		var known []string
		for _, line := range apiwrite.HostKeyFingerprints(pending) {
			key, _, _ := strings.Cut(line.(string), " ")
			known = append(known, key)
		}
		if subset(shown, known) {
			return true, nil
		}
	}
	scanned := "ssh_host_key_mismatch_scanned_" + s.UUID + "_" + digest(s.Settings.HostKey.String)
	if isPending {
		if _, found, err := e.Cache.Get(ctx, scanned); err != nil || found {
			return found, err
		}
	}
	key, _, err := e.Remote.ScanHostKey(ctx, s.Server)
	if err != nil {
		return false, err
	}
	if err := e.Cache.Put(ctx, scanned, "1", 10*time.Minute); err != nil {
		return false, err
	}
	if key == "" || subset(strings.Split(key, "\n"), strings.Split(s.Settings.HostKey.String, "\n")) {
		return false, nil
	}
	if s.PendingHostKey == (sql.NullString{String: key, Valid: true}) {
		return true, nil
	}
	if err := e.UpdateSettings(ctx, s, apiwrite.M("ssh_host_key_pending", key)); err != nil {
		return false, err
	}
	if first, err := e.Cache.Add(ctx, "ssh_host_key_reported_"+s.UUID+"_"+digest(key), "1", 24*time.Hour); err != nil || !first {
		return true, err
	}
	err = e.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		return u.Audit("server.ssh_host_key_changed", apiwrite.M("team_id", s.TeamID, "server_uuid", s.UUID, "server_name", s.Name,
			"fingerprints", apiwrite.HostKeyFingerprints(key)), "warning")
	})
	if err != nil {
		return true, err
	}
	if first, err := e.Cache.Add(ctx, "ssh_host_key_changed_notified_"+s.UUID, "1", time.Hour); err != nil || !first {
		return true, err
	}
	return true, e.Notify(ctx, s.TeamID, `Server\HostKeyChanged`, handoff.Args{"server": handoff.Model("Server", s.ID)})
}
