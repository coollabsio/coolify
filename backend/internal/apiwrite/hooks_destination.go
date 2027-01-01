package apiwrite

import (
	"context"
	"errors"

	"app/internal/remote"
)

func init() {
	network := func(_ *Unit, _ *Record, value any) (any, error) {
		if !PatternOf("DOCKER_NETWORK_PATTERN").Match(String(value)) {
			return nil, errors.New("invalid Docker network name")
		}
		return String(value), nil
	}
	RegisterMutator("standalone_docker", "network", network)
	RegisterMutator("swarm_docker", "network", network)
	// PHP skips the commands when it runs unit tests, and it ignores their errors.
	RegisterHook("standalone_docker", "created", func(u *Unit, rec *Record) error {
		id, name := Int(rec.Raw("server_id")), String(rec.Raw("network"))
		u.afterRemote(func(ctx context.Context) error {
			server, err := remote.LoadServer(ctx, u.Effects.Writer, id)
			if err != nil {
				return ignoreMissing(err)
			}
			_, _ = u.Remote.Run(ctx, server, []string{remote.NetworkEnsureCommand(name), remote.NetworkConnectCommand(name)}, remote.Opts{IgnoreErrors: true})
			return nil
		})
		return nil
	})
}
