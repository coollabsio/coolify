// Package memorybudget limits the memory of all large requests together. PHP has a limit for each process and for the number of
// processes. In Go, one process serves all requests, so a few large ones could end it for everybody.
package memorybudget

import (
	"context"
	"sync/atomic"
)

const (
	// Limit is the memory of all large requests. One reservation of this size waits for all others.
	Limit = 256 << 20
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
	if used.Add(more) > Limit {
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

type coveredKey struct{}

// Covered marks a request whose caller holds a reservation for it, so that the API does not count its body again.
func Covered(ctx context.Context) context.Context { return context.WithValue(ctx, coveredKey{}, true) }

// IsCovered tells whether the request has this mark.
func IsCovered(ctx context.Context) bool { return ctx.Value(coveredKey{}) != nil }
