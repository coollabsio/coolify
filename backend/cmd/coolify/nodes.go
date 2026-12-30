package main

import (
	"context"

	"app/internal/clusternode"
	"app/internal/live"
	"app/internal/nodelink"
	"app/internal/workload"
)

func serveNodes(ctx context.Context, _ []string) error {
	deps, err := live.FromEnv()
	if err != nil {
		return err
	}
	defer deps.Close()
	return nodelink.NewServer(deps.Write, clusternode.Events(deps.Write, workload.StoreStatus)).Serve(ctx)
}
