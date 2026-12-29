package serverstate

import (
	"context"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/phptime"
)

// OwnerMarkerPath is ServerTransferClaimer::OWNER_MARKER_PATH.
const OwnerMarkerPath = "/data/coolify/transfer/owner.json"

// ClaimedElsewhere is the check of ServerTransferClaimer::releaseIfClaimedElsewhere(). It saves a marker that is not
// trusted as a conflict. An address means that this other instance owns the server now and this one must release it. An
// instance that sent the server to another one, but does not know the result, has no claim of its own.
func (e *Env) ClaimedElsewhere(ctx context.Context, s *Server, markerJSON string) (address string, err error) {
	transfer, migration := s.Metadata.Child("transfer"), s.Metadata.Child("migration")
	claimed := transfer.Get("status") == "claimed"
	sent := !claimed && transfer.Get("status") != "transferred" && migration.Get("export_id") != nil
	if s.ID == 0 || !claimed && !sent {
		return "", nil
	}
	marker := object([]byte(markerJSON))
	claim, _ := marker.Get("claim_id").(string)
	if claim == "" {
		return "", nil
	}
	own := transfer.Child("claim")
	if claim == own.Get("claim_id") {
		if transfer.Get("owner_marker_conflict") == nil {
			return "", nil
		}
		return "", e.recordConflict(ctx, s, nil)
	}
	address, _ = marker.Get("instance_url").(string)
	if scheme, _, _ := strings.Cut(address, "://"); php.ValidURL(address) && (strings.EqualFold(scheme, "http") || strings.EqualFold(scheme, "https")) {
		theirs, isText := marker.Get("claimed_at").(string)
		ours, isOwnText := own.Get("claimed_at").(string)
		if sent {
			ours, isOwnText = migration.Get("started_at").(string)
		}
		if isText && isOwnText {
			a, errA := time.Parse(time.RFC3339, theirs)
			b, errB := time.Parse(time.RFC3339, ours)
			if errA == nil && errB == nil && a.After(b) {
				return strings.TrimRight(address, "/"), nil
			}
		}
	}
	if sent || transfer.Child("owner_marker_conflict").Get("claim_id") == claim {
		return "", nil
	}
	var shown any
	if text, ok := marker.Get("instance_url").(string); ok {
		letters := []rune(text)
		shown = string(letters[:min(len(letters), 255)])
	}
	return "", e.recordConflict(ctx, s, apiwrite.M("claim_id", claim, "instance_url", shown, "seen_at", phptime.ISO(e.Now())))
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
