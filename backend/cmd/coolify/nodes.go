package main

import (
	"context"
	"errors"

	"app/internal/clusternode"
	"app/internal/live"
	"app/internal/nodelink"
	"app/internal/nodetrust"
	"app/internal/workload"
)

func serveNodes(ctx context.Context, _ []string) error {
	deps, err := live.FromEnv()
	if err != nil {
		return err
	}
	defer deps.Close()
	events := clusternode.Events(deps.Write, workload.StoreStatus)
	connected := events.Connected
	events.Connected = func(ctx context.Context, node string, set nodelink.Set) error {
		return errors.Join(connected(ctx, node, set), nodetrust.OnConnected(ctx, deps.Write, node))
	}
	server := nodelink.NewServer(deps.Write, events)
	nodetrust.ReloadCertificate = server.ReloadCertificate
	return server.Serve(ctx)
}
