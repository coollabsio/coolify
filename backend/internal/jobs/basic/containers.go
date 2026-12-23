// Package basic has small live jobs. They are also the examples for new jobs.
package basic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"app/internal/handoff"
	"app/internal/live"
	"app/internal/remote"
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
	_, err = d.Remote.Run(ctx, server, []string{removeCommand(args.ContainerName)}, remote.Opts{Timeout: 75 * time.Second, DisableMultiplexing: true})
	return err
}

// removeCommand is dockerRemoveCommandWithTimeout() of bootstrap/helpers/docker.php.
func removeCommand(container string) string {
	return "bash -c " + remote.Quote(fmt.Sprintf(`if command -v timeout >/dev/null 2>&1; then output=$(timeout -k 10s 60s docker rm -f %s 2>&1); exit_code=$?; else output=''; exit_code=124; fi; if [ "$exit_code" -eq 124 ]; then echo '__COOLIFY_CONTAINER_REMOVE_TIMEOUT__'; elif [ "$exit_code" -ne 0 ] && printf '%%s' "$output" | grep -q 'No such container:'; then exit 0; elif [ "$exit_code" -ne 0 ]; then printf '%%s\n' "$output" >&2; else printf '%%s\n' "$output"; fi; exit $exit_code`, remote.Quote(container)))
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
