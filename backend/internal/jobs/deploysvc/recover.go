package deploysvc

import (
	"context"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/dockerconf"
	"app/internal/live"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/stopping"
	"app/models"
)

// StartStopped creates and starts the containers of a service that a failed stop removed, with the Compose file of the
// last start. The containers that still run stay as they are.
func StartStopped(ctx context.Context, d *live.Deps, id int64) error {
	s := &start{Deps: d}
	if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		if s.service, err = models.Lock[models.Service](u.Ctx, id); err != nil {
			return err
		}
		if s.service == nil {
			return live.ErrMissingModel
		}
		return u.Tx.QueryRowContext(ctx, `SELECT coalesce(d.network, w.network) FROM services r`+apiwrite.DestinationJoins+` WHERE r.id=$1`, id).Scan(&s.network)
	}); err != nil {
		return err
	}
	id = 0
	if s.service.ServerID != nil {
		id = *s.service.ServerID
	}
	server, err := stopping.LoadServer(ctx, d.DB, id, false)
	if err != nil {
		return err
	}
	if s.server = server; server == nil {
		return stopping.ErrNoServer
	}
	workdir := composestore.Workdir(s.service.UUID)
	command := dockerconf.DockerConfigPrefix(s.server.Server.Server) + "docker compose --project-directory " + workdir + " -f " + workdir + "/docker-compose.yml --project-name " + s.service.UUID
	if !s.connects() {
		s.add(command + " up -d --no-recreate < /dev/null")
	} else {
		s.add(command + " up -d --no-recreate --no-start < /dev/null")
		services := compose.Services(phpvalue.OrEmpty(s.service.DockerCompose))
		for _, key := range services.Keys() {
			if err := s.connect(php.String(key), services.Get(key)); err != nil {
				return err
			}
		}
		s.add(command + " start < /dev/null")
	}
	_, err = d.Remote.Run(ctx, s.server.Server.Server, s.commands, remote.Opts{})
	return err
}
