package live

import (
	"context"
	"crypto/rand"
	"fmt"
)

// WithNewID gives work outside of the queue its own ID, as Laravel does for a notification that is sent at once.
func WithNewID(ctx context.Context) context.Context {
	var b [16]byte
	rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return context.WithValue(ctx, idKey{}, fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:]))
}
