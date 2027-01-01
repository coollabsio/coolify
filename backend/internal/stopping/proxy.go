package stopping

import (
	"context"
	"errors"
	"time"

	"app/internal/remote"
)

const (
	// Longer than all SSH attempts of a locked command together, so the lock does not end under a running command.
	proxyLock     = 300 * time.Second
	proxyLockWait = 90 * time.Second
	// LockedProxyTimeout is for one attempt of a command that runs while the lock is held.
	LockedProxyTimeout = 60 * time.Second
)

// WhileProxyLocked is StartDatabaseProxy::whileLocked(): it runs change while no other start or stop of the public proxy
// of this database runs, also none of PHP.
func (d Deps) WhileProxyLocked(ctx context.Context, uuid string, change func(ctx context.Context) error) error {
	err := remote.BlockUntil(ctx, d.Cache, "database-proxy:"+uuid, proxyLock, proxyLockWait, change)
	if errors.Is(err, remote.ErrLockTimeout) {
		return &remote.Error{Message: "Another change of the public access of this database is still in progress. Try again later."}
	}
	return err
}
