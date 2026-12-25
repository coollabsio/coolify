package imagescan

import (
	"context"
	"strconv"

	"app/internal/databaseops"
	"app/internal/handoff"
	"app/internal/serverstate"
)

// HostScanKey marks a requested scan of the packages of a server.
func HostScanKey(server int64) string {
	return "server-host-scan-running:" + strconv.FormatInt(server, 10)
}

// RequestHostScan is ScanHostPackagesJob::dispatchManual(). The mark lasts for the longest wait and the longest run.
func RequestHostScan(ctx context.Context, env *serverstate.Env, server *serverstate.Server) error {
	scanner, err := New(ctx, env.DB, server, env.Root)
	if err != nil {
		return err
	}
	if err := env.Cache.Put(ctx, HostScanKey(server.ID), databaseops.UUID(), 2*scanner.LockTime()); err != nil {
		return err
	}
	return env.Push(ctx, `App\Jobs\ScanHostPackagesJob`, handoff.Args{"server": handoff.Model("Server", server.ID)})
}
