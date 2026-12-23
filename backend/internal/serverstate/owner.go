package serverstate

import (
	"context"
	"net/url"
	"strings"
	"time"

	"app/internal/apiwrite"
)

// OwnerMarkerPath is ServerTransferClaimer::OWNER_MARKER_PATH.
const OwnerMarkerPath = "/data/coolify/transfer/owner.json"

// ClaimedElsewhere is the check of ServerTransferClaimer::releaseIfClaimedElsewhere(). It saves a marker that is not
// trusted as a conflict. True means that another instance owns the server now and this one must release it, which only
// PHP can do yet.
func (e *Env) ClaimedElsewhere(ctx context.Context, s *Server, markerJSON string) (bool, error) {
	transfer := s.Metadata.Child("transfer")
	if s.ID == 0 || transfer.Get("status") != "claimed" {
		return false, nil
	}
	marker := object([]byte(markerJSON))
	claim, _ := marker.Get("claim_id").(string)
	if claim == "" {
		return false, nil
	}
	own := transfer.Child("claim")
	if claim == own.Get("claim_id") {
		if transfer.Get("owner_marker_conflict") == nil {
			return false, nil
		}
		return false, e.recordConflict(ctx, s, nil)
	}
	address, _ := marker.Get("instance_url").(string)
	if parsed, err := url.Parse(address); err == nil && parsed.Host != "" && (strings.EqualFold(parsed.Scheme, "http") || strings.EqualFold(parsed.Scheme, "https")) {
		theirs, isText := marker.Get("claimed_at").(string)
		ours, isOwnText := own.Get("claimed_at").(string)
		if isText && isOwnText {
			a, errA := time.Parse(time.RFC3339, theirs)
			b, errB := time.Parse(time.RFC3339, ours)
			if errA != nil || errB != nil || a.After(b) {
				return true, nil // PHP also decides about a time in another format.
			}
		}
	}
	if transfer.Child("owner_marker_conflict").Get("claim_id") == claim {
		return false, nil
	}
	var shown any
	if text, ok := marker.Get("instance_url").(string); ok {
		letters := []rune(text)
		shown = string(letters[:min(len(letters), 255)])
	}
	return false, e.recordConflict(ctx, s, apiwrite.M("claim_id", claim, "instance_url", shown, "seen_at", e.Now().UTC().Format("2006-01-02T15:04:05-07:00")))
}

func (e *Env) recordConflict(ctx context.Context, s *Server, conflict *apiwrite.Map) error {
	return e.ChangeMetadata(ctx, s, func(metadata *apiwrite.Map) {
		var value any
		if conflict != nil {
			value = conflict
		}
		metadata.SetPath("transfer.owner_marker_conflict", value)
	})
}

// ChangeMetadata changes server_metadata in a locked row, because transfers and checks write different parts of it.
func (e *Env) ChangeMetadata(ctx context.Context, s *Server, change func(metadata *apiwrite.Map)) error {
	tx, err := e.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var raw []byte
	if err := tx.QueryRowContext(ctx, `SELECT server_metadata FROM servers WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, s.ID).Scan(&raw); err != nil {
		return err
	}
	metadata := object(raw)
	if metadata == nil {
		metadata = apiwrite.M()
	}
	change(metadata)
	if err := e.Save(ctx, tx, s, apiwrite.M("server_metadata", metadata), nil); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.Metadata = metadata
	return nil
}
