package models

import "time"

// Days that the stopped v4 resource stays after a move to a cluster (decision 0041). The longer time is for a move whose
// domains the v4 proxy still forwards.
const (
	ClusterMoveKeepDays    = 7
	ClusterMoveMaxKeepDays = 30
)

// HasActiveForward tells if the v4 proxy still forwards the domains of the move.
func (m *ClusterMove) HasActiveForward() bool {
	return m.ForwardStartedAt != nil && m.ForwardEndedAt == nil
}

// DeletesAt is the time when Coolify deletes the v4 resource. It is nil for a move that did not complete.
func (m *ClusterMove) DeletesAt() *time.Time {
	if m.Status != "completed" {
		return nil
	}
	if m.PurgeAfter == nil || !m.HasActiveForward() {
		return m.PurgeAfter
	}
	completed := m.PurgeAfter.AddDate(0, 0, -ClusterMoveKeepDays)
	if m.CompletedAt != nil {
		completed = *m.CompletedAt
	}
	if last := completed.AddDate(0, 0, ClusterMoveMaxKeepDays); last.After(*m.PurgeAfter) {
		return &last
	}
	return m.PurgeAfter
}
