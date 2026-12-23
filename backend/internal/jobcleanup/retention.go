package jobcleanup

import (
	"cmp"
	"slices"
	"time"
)

// Schedule uses only backup metadata. A live replica means an uploaded copy
// that has not been deleted. Errors model the result of the synthetic storage.
type Schedule struct {
	Enabled          bool        `json:"enabled"`
	DisableLocal     bool        `json:"disable_local_backup"`
	SaveS3           bool        `json:"save_s3"`
	Active           []string    `json:"active_databases"`
	Local            Retention   `json:"local"`
	S3               Retention   `json:"s3"`
	LocalUnavailable bool        `json:"local_unavailable"`
	MissingStores    []int64     `json:"missing_stores"`
	FailedStores     []int64     `json:"failed_stores"`
	Executions       []Execution `json:"executions"`
}
type Retention struct {
	Amount int     `json:"amount"`
	Days   int     `json:"days"`
	MaxGB  float64 `json:"max_gb"`
}
type Execution struct {
	ID           int64     `json:"id"`
	Database     string    `json:"database_name"`
	Created      time.Time `json:"created_at"`
	Size         int64     `json:"size"`
	Status       string    `json:"status"`
	Filename     string    `json:"filename"`
	LocalDeleted bool      `json:"local_storage_deleted"`
	Copies       []int64   `json:"live_s3_copies"`
}

// Retain applies the local and per-destination retention rules to a synthetic schedule.
func (s *Schedule) Retain() {
	var local []*Execution
	stores := map[int64][]*Execution{}
	for i := range s.Executions {
		e := &s.Executions[i]
		if e.Status != "success" {
			continue
		}
		if !e.LocalDeleted && (!s.DisableLocal || len(e.Copies) > 0) {
			local = append(local, e)
		}
		if s.SaveS3 {
			for _, id := range e.Copies {
				stores[id] = append(stores[id], e)
			}
		}
	}
	if !s.LocalUnavailable {
		for _, e := range s.outside(local, s.Local) {
			e.LocalDeleted = true
		}
	}
	for id, rows := range stores {
		if !slices.Contains(s.MissingStores, id) {
			if slices.Contains(s.FailedStores, id) {
				continue
			}
			rows = s.outside(rows, s.S3)
		}
		for _, e := range rows {
			e.Copies = slices.DeleteFunc(e.Copies, func(store int64) bool { return store == id })
		}
	}
	s.Executions = slices.DeleteFunc(s.Executions, func(e Execution) bool { return e.LocalDeleted && len(e.Copies) == 0 })
}

// Match backupExecutionsOutsideRetention. Active databases use their own
// latest success as the age reference. Inactive ones use the entire schedule.
// The storage budget skips the latest backup of each active database.
func (s *Schedule) outside(rows []*Execution, limit Retention) []*Execution {
	slices.SortFunc(rows, func(a, b *Execution) int {
		if n := b.Created.Compare(a.Created); n != 0 {
			return n
		}
		return cmp.Compare(b.ID, a.ID)
	})
	count := map[string]int{}
	latest := map[string]time.Time{}
	var used float64
	var expired []*Execution
	hasFiles := false
	for i, e := range rows {
		pos, reference := i+1, rows[0].Created
		active := s.Active == nil || slices.Contains(s.Active, e.Database)
		if active {
			count[e.Database]++
			pos = count[e.Database]
			if pos == 1 {
				latest[e.Database] = e.Created
			}
			reference = latest[e.Database]
		}
		if active && pos == 1 {
			continue
		}
		used += float64(e.Size)
		if (limit.Amount > 0 && pos > limit.Amount) ||
			(limit.Days > 0 && e.Created.Before(reference.UTC().AddDate(0, 0, -limit.Days))) ||
			(limit.MaxGB > 0 && used > limit.MaxGB*(1<<30)) {
			expired = append(expired, e)
			hasFiles = hasFiles || e.Filename != ""
		}
	}
	if !hasFiles {
		return nil
	}
	return expired
}
