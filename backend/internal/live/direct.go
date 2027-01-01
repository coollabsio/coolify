package live

import (
	"context"

	"app/internal/phpvalue"
)

// WithNewID gives work outside of the queue its own ID, as Laravel does for a notification that is sent at once.
func WithNewID(ctx context.Context) context.Context {
	return context.WithValue(ctx, idKey{}, phpvalue.UUID())
}
