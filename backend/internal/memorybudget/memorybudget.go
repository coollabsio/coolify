// Package memorybudget limits the memory of all large requests together. PHP has a limit for each process and for the number of
// processes. In Go, one process serves all requests, so a few large ones could end it for everybody.
package memorybudget

import "sync/atomic"

const (
	limit = 256 << 20
	// small requests do not count, so they continue to work while large ones use the whole budget.
	small = 1 << 20
	// value is the memory of one decoded JSON value, for each one that phpvalue.JSONSize counts.
	value = 190
)

var used atomic.Int64

// Reservation is the memory of one request. The zero value is ready for use.
type Reservation struct{ size, held int64 }

// Add reserves more bytes, or returns false when the other requests leave too little.
func (r *Reservation) Add(bytes int64) bool {
	r.size += bytes
	if r.size < small {
		return true
	}
	more := r.size - r.held
	if used.Add(more) > limit {
		used.Add(-more)
		return false
	}
	r.held = r.size
	return true
}

// AddValues reserves the memory of decoded JSON values.
func (r *Reservation) AddValues(count int) bool { return r.Add(int64(count) * value) }

// Release gives everything back.
func (r *Reservation) Release() {
	used.Add(-r.held)
	r.size, r.held = 0, 0
}
