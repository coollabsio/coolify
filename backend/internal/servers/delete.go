package servers

import (
	"cmp"
	"fmt"
	"log"
	"os"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/stopping"

	// The model events of the resources that DeleteArchive deletes.
	_ "app/internal/application"
	_ "app/internal/composestore"
)

// Env gives the shared server code the connections of a request.
func Env(u *apiwrite.Unit) (*serverstate.Env, error) {
	cache, err := u.Cache()
	if err != nil {
		return nil, err
	}
	redis, ok := cache.(remote.RedisCache)
	if !ok {
		return nil, fmt.Errorf("no Redis cache")
	}
	return &serverstate.Env{DB: u.Effects.Writer, Cache: redis, Remote: u.Remote, Queue: u.Queue, Write: u.Service, Now: u.Now, Cloud: u.Cloud,
		Version: os.Getenv("COOLIFY_VERSION"), Root: cmp.Or(os.Getenv("COOLIFY_ROOT"), ".."), Storage: remote.ConfigFromEnv().StorageDir}, nil
}

// DetachAdditionalApplications is $server->detachAdditionalApplications(). It
// removes the server from the applications whose main destination is another
// server. The rows written before are saved when it stops containers.
func DetachAdditionalApplications(u *apiwrite.Unit, server *apiwrite.Record, actor *access.Principal, stopContainers bool) error {
	list, err := Resources(u, server.ID(), actor)
	if err != nil {
		return err
	}
	main := map[int64]bool{}
	for _, r := range list {
		if r.Kind == "application" && !r.Additional {
			main[r.ID] = true
		}
	}
	ids := []int64{}
	for _, r := range list {
		if r.Additional && !main[r.ID] {
			ids = append(ids, r.ID)
		}
	}
	if stopContainers && len(ids) > 0 {
		if err := u.Commit(); err != nil {
			return err
		}
		env, err := Env(u)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err := stopOnServer(u, stopping.Deps{Env: env}, id, server.ID()); err != nil {
				if u.Ctx.Err() != nil {
					return err
				}
				log.Printf("could not stop the containers of application %d on the deleted server %d", id, server.ID())
			}
		}
	}
	_, err = u.Tx.ExecContext(u.Ctx, "DELETE FROM additional_destinations WHERE server_id=$1 AND application_id=ANY($2)", server.ID(), ids)
	return err
}

// stopOnServer is StopApplicationOneServer.
func stopOnServer(u *apiwrite.Unit, d stopping.Deps, application, server int64) error {
	app, err := stopping.LoadApplication(u.Ctx, d, application)
	if err != nil || app == nil {
		return err
	}
	if app.Server == nil {
		return stopping.ErrNoServer
	}
	if app.Server.IsSwarm() {
		return nil
	}
	target, err := stopping.LoadServer(u.Ctx, d.DB, server, false)
	if err != nil {
		return err
	}
	if target == nil || !d.Functional(target.Server) {
		return fmt.Errorf("server %d is not functional", server)
	}
	containers, err := d.ApplicationContainers(u.Ctx, target, app.UUID, 0, false)
	if err != nil {
		return err
	}
	for _, container := range containers {
		if container.Names == "" {
			continue
		}
		if _, err := d.Remote.Run(u.Ctx, target.Server.Server, []string{
			stopping.StopCommand(app.GracePeriod, remote.Quote(container.Names), target.DockerVersion), stopping.RemoveCommand(container.Names),
		}, remote.Opts{}); err != nil {
			return err
		}
	}
	return nil
}

// Primary loads $server->primaryResources(): the resources whose main
// destination is on the server.
func Primary(u *apiwrite.Unit, server *apiwrite.Record, actor *access.Principal) ([]*apiwrite.Record, error) {
	list, err := Resources(u, server.ID(), actor)
	if err != nil {
		return nil, err
	}
	records := []*apiwrite.Record{}
	for _, r := range list {
		if r.Additional {
			continue
		}
		rec, err := u.Load(r.Kind, "id=$1", r.ID)
		if err != nil {
			return nil, err
		}
		records = append(records, rec)
	}
	return records, nil
}

// DNSHosts is ServerTransferClaimer::dnsResources(): the server, which owns the
// DNS record of its Cloudflare tunnel, and the resources that have domains.
func DNSHosts(u *apiwrite.Unit, server *apiwrite.Record, primary []*apiwrite.Record) ([]*apiwrite.Record, error) {
	hosts := []*apiwrite.Record{server}
	for _, rec := range primary {
		switch rec.Model.Type {
		case "application":
			hosts = append(hosts, rec)
		case "service":
			parts, err := u.List("service_application", "id", "service_id=$1", rec.ID())
			if err != nil {
				return nil, err
			}
			hosts = append(hosts, parts...)
		}
	}
	return hosts, nil
}

// DeleteArchive is ServerTransferClaimer::deleteArchive(). It deletes only
// records: another instance manages the server, its containers and its DNS records.
func DeleteArchive(u *apiwrite.Unit, server *apiwrite.Record, actor *access.Principal) error {
	resources, err := Primary(u, server, actor)
	if err != nil {
		return err
	}
	hosts, err := DNSHosts(u, server, resources)
	if err != nil {
		return err
	}
	if err := dns.New(u).ForgetResources(hosts); err != nil {
		return err
	}
	if err := DetachAdditionalApplications(u, server, actor, false); err != nil {
		return err
	}
	for _, rec := range resources {
		if err := u.InTransaction(func() error { return deleteLocally(u, rec) }); err != nil {
			return err
		}
	}
	return u.ForceDelete(server)
}

// deleteLocally is DeleteResourceJob::deleteLocalResource().
func deleteLocally(u *apiwrite.Unit, rec *apiwrite.Record) error {
	isService := rec.Model.Type == "service"
	owners := []*apiwrite.Record{rec}
	parts := []*apiwrite.Record{}
	if isService {
		for _, kind := range []string{"service_application", "service_database"} {
			list, err := u.List(kind, "id", "service_id=$1", rec.ID())
			if err != nil {
				return err
			}
			parts = append(parts, list...)
		}
		owners = parts
	}
	exec := func(query string, args ...any) error {
		_, err := u.Tx.ExecContext(u.Ctx, query, args...)
		return err
	}
	for _, owner := range owners {
		for class, table := range map[string]string{`App\Models\LocalPersistentVolume`: "local_persistent_volumes", `App\Models\LocalFileVolume`: "local_file_volumes"} {
			if err := exec("DELETE FROM scheduled_volume_backups WHERE backupable_type=$1 AND backupable_id IN (SELECT id FROM "+table+" WHERE resource_type=$2 AND resource_id=$3)",
				class, owner.Model.Class, owner.ID()); err != nil {
				return err
			}
		}
	}
	tables := [][2]string{{"environment_variables", "resourceable"}}
	switch {
	case isService:
		tables = append(tables, [2]string{"taggables", "taggable"})
		if err := exec("DELETE FROM scheduled_tasks WHERE service_id=$1", rec.ID()); err != nil {
			return err
		}
	case rec.Model.Type == "application":
		list, err := u.ListTrashed("service_database", "id", "application_id=$1", rec.ID())
		if err != nil {
			return err
		}
		parts = list
		tables = append(tables, [2]string{"local_persistent_volumes", "resource"}, [2]string{"local_file_volumes", "resource"})
	default:
		tables = append(tables, [2]string{"local_persistent_volumes", "resource"}, [2]string{"local_file_volumes", "resource"},
			[2]string{"ssl_certificates", "resource"}, [2]string{"scheduled_database_backups", "database"}, [2]string{"taggables", "taggable"})
	}
	for _, table := range tables {
		if err := exec("DELETE FROM "+table[0]+" WHERE "+table[1]+"_type=$1 AND "+table[1]+"_id=$2", rec.Model.Class, rec.ID()); err != nil {
			return err
		}
	}
	for _, part := range parts {
		if err := u.ForceDelete(part); err != nil {
			return err
		}
	}
	return u.ForceDelete(rec)
}
