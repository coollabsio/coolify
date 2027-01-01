package stopping

import (
	"context"
	"errors"
	"regexp"
	"time"

	"app/internal/remote"
	"app/internal/serverstate"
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

var folderName = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// RemoveProxyFolders is DeleteService::removeProxyFolders(): it removes the files of the public proxy of each database of a
// service, and then the folder of the database when it is empty, because that folder can hold directories of the user. A
// failure stops nothing.
func (d Deps) RemoveProxyFolders(ctx context.Context, s *serverstate.Server, serviceUUID string, uuids ...string) {
	var commands []string
	for _, uuid := range uuids {
		if uuid == "0" || !folderName.MatchString(uuid) {
			continue
		}
		folder := "/data/coolify/databases/" + uuid
		commands = append(commands, "sh -c "+remote.Quote("rm -rf "+remote.Quote(folder+"/proxy")+" && { rmdir "+remote.Quote(folder)+" 2>/dev/null || true; }"))
	}
	if len(commands) == 0 {
		return
	}
	if _, err := d.Remote.Run(ctx, s.Server, commands, remote.Opts{}); err != nil {
		d.Remote.Log.Warn("Could not remove the proxy files of a service database.",
			"service_uuid", serviceUUID, "database_uuids", uuids, "server_uuid", s.UUID, "error", remote.Redact(err.Error(), nil, nil))
	}
}
