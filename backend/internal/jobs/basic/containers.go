// Package basic has small live jobs. They are also the examples for new jobs.
package basic

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"app/internal/handoff"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/stopping"
)

func init() {
	live.Register("RemoveContainerJob", removeContainer, live.Options{
		Tries: 3, Timeout: 90 * time.Second, Backoff: []time.Duration{300 * time.Second, 900 * time.Second},
	})
	live.Register("CloseServerDataDirectoryJob", closeDataDirectory, live.Options{
		Timeout: time.Minute, DeleteWhenMissingModels: true,
	})
}

func removeContainer(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		ServerID      int64  `json:"serverId"`
		ContainerName string `json:"containerName"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	server, err := remote.LoadServer(ctx, d.DB, args.ServerID)
	if err != nil {
		return err // PHP loads the server in handle(), so a missing one is an ordinary failure with retries.
	}
	_, err = d.Remote.Run(ctx, server, []string{stopping.RemoveCommandWithTimeout(args.ContainerName)}, remote.Opts{Timeout: 75 * time.Second, DisableMultiplexing: true})
	return err
}

func closeDataDirectory(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct{ Server handoff.ModelRef }
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	server, err := remote.LoadServerWithTrashed(ctx, d.DB, args.Server.ID)
	if errors.Is(err, remote.ErrServerNotFound) {
		return live.ErrMissingModel
	}
	if err != nil {
		return err
	}
	usable := server.Settings.Reachable && server.Settings.Usable && !server.Settings.ForceDisabled && !server.HasPlaceholderIP()
	if server.IsTransferredAway() || !usable || server.IsNonRoot() {
		return nil
	}
	directory := os.Getenv("BASE_CONFIG_PATH")
	if directory == "" {
		directory = "/data/coolify"
	}
	_, err = d.Remote.Run(ctx, server, []string{"mkdir -p " + directory + " && chmod 700 " + directory + " || true"}, remote.Opts{IgnoreErrors: true})
	return err
}
