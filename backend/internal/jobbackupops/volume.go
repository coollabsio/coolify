package jobbackupops

import (
	"cmp"
	"slices"
	"time"

	"app/internal/jobcleanup"
)

// Volume age uses the current time. Unlike database retention, its byte
// budget includes the newest archive but can never evict it by size alone.
func expire(rows []*jobcleanup.Execution, limit jobcleanup.Retention, now time.Time, remove func(*jobcleanup.Execution)) {
	slices.SortFunc(rows, func(a, b *jobcleanup.Execution) int {
		if c := b.Created.Compare(a.Created); c != 0 {
			return c
		}
		return cmp.Compare(b.ID, a.ID)
	})
	var total float64
	for i, e := range rows {
		total += float64(e.Size)
		if (limit.Amount > 0 && i >= limit.Amount) ||
			(limit.Days > 0 && e.Created.Before(now.AddDate(0, 0, -limit.Days))) ||
			(limit.MaxGB > 0 && i > 0 && total > limit.MaxGB*(1<<30)) {
			remove(e)
		}
	}
}

func (f *fixture) retainVolumes(now time.Time) {
	var local []*jobcleanup.Execution
	stores := map[int64][]*jobcleanup.Execution{}
	for i := range f.Executions {
		e := &f.Executions[i]
		if e.Status != "success" {
			continue
		}
		if !e.LocalDeleted {
			local = append(local, e)
		}
		if f.SaveS3 {
			for _, store := range e.Copies {
				stores[store] = append(stores[store], e)
			}
		}
	}
	if !f.LocalUnavailable {
		expire(local, f.Local, now, func(e *jobcleanup.Execution) { e.LocalDeleted = true })
	}
	for store, rows := range stores {
		if slices.Contains(f.FailedStores, store) {
			continue
		}
		expire(rows, f.S3, now, func(e *jobcleanup.Execution) {
			e.Copies = slices.DeleteFunc(e.Copies, func(id int64) bool { return id == store })
		})
	}
	f.Executions = slices.DeleteFunc(f.Executions, func(e jobcleanup.Execution) bool {
		pending := f.Pending[e.ID]
		return e.LocalDeleted && len(e.Copies) == 0 && !pending.Restart && len(pending.Partial) == 0
	})
}
