package servers

import (
	"context"
	"fmt"
	"log"
	"time"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/config"
	"app/internal/dns"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/sqltext"
	"app/internal/stopping"
	"app/models"

	// The model events of the resources that DeleteArchive deletes.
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
		Version: config.Get().Version, Root: config.Get().Paths.Root, Storage: remote.ConfigFromEnv().StorageDir}, nil
}

// DetachAdditionalApplications is $server->detachAdditionalApplications(). It
// removes the server from the applications whose main destination is another
// server. The rows written before are saved when it stops containers.
func DetachAdditionalApplications(u *apiwrite.Unit, server int64, actor *access.Principal, stopContainers bool) error {
	list, err := Resources(u, server, actor)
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
			if err := (stopping.Deps{Env: env}).ApplicationOnServer(u.Ctx, id, server); err != nil {
				if u.Ctx.Err() != nil {
					return err
				}
				log.Printf("could not stop the containers of application %d on the deleted server %d", id, server)
			}
		}
	}
	_, err = u.Tx.ExecContext(u.Ctx, "DELETE FROM additional_destinations WHERE server_id=$1 AND application_id=ANY($2)", server, ids)
	return err
}

// Primary loads $server->primaryResources(): the resources whose main
// destination is on the server.
func Primary(u *apiwrite.Unit, server int64, actor *access.Principal) ([]*apiwrite.Record, error) {
	list, err := Resources(u, server, actor)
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
func DNSHosts(u *apiwrite.Unit, server *models.Server, primary []*apiwrite.Record) ([]*apiwrite.Record, error) {
	record, err := models.Record(u.Ctx, server)
	if err != nil {
		return nil, err
	}
	hosts := []*apiwrite.Record{record}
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
func DeleteArchive(u *apiwrite.Unit, server *models.Server, actor *access.Principal) error {
	resources, err := Primary(u, server.ID, actor)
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
	if err := DetachAdditionalApplications(u, server.ID, actor, false); err != nil {
		return err
	}
	for _, rec := range resources {
		if err := u.InTransaction(func() error { return deleteLocally(u, rec) }); err != nil {
			return err
		}
	}
	return models.ForceDelete(u.Ctx, server)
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
	exec := func(query sqltext.SQL, args ...any) error {
		_, err := u.Tx.ExecContext(u.Ctx, query, args...)
		return err
	}
	for _, owner := range owners {
		for class, table := range map[string]sqltext.SQL{`App\Models\LocalPersistentVolume`: "local_persistent_volumes", `App\Models\LocalFileVolume`: "local_file_volumes"} {
			if err := exec("DELETE FROM scheduled_volume_backups WHERE backupable_type=$1 AND backupable_id IN (SELECT id FROM "+table+" WHERE resource_type=$2 AND resource_id=$3)",
				class, owner.Model.Class, owner.ID()); err != nil {
				return err
			}
		}
	}
	tables := [][2]sqltext.SQL{{"environment_variables", "resourceable"}}
	switch {
	case isService:
		tables = append(tables, [2]sqltext.SQL{"taggables", "taggable"})
		if err := application.DeleteTasks(u, "service_id=$1", rec.ID()); err != nil {
			return err
		}
	case rec.Model.Type == "application":
		list, err := u.ListTrashed("service_database", "id", "application_id=$1", rec.ID())
		if err != nil {
			return err
		}
		parts = list
		tables = append(tables, [2]sqltext.SQL{"local_persistent_volumes", "resource"}, [2]sqltext.SQL{"local_file_volumes", "resource"})
	default:
		tables = append(tables, [2]sqltext.SQL{"local_persistent_volumes", "resource"}, [2]sqltext.SQL{"local_file_volumes", "resource"},
			[2]sqltext.SQL{"ssl_certificates", "resource"}, [2]sqltext.SQL{"scheduled_database_backups", "database"}, [2]sqltext.SQL{"taggables", "taggable"})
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

// DeletesCloudServerNow excludes Hostinger. Its VPS runs until the paid period ends.
func DeletesCloudServerNow(hetzner, vultr, digitalOcean bool) bool {
	return hetzner || vultr || digitalOcean
}

// StopSentinelBeforeDeletion runs before SSH key removal or, when the key stays, in DeleteServer.
func StopSentinelBeforeDeletion(ctx context.Context, runner *remote.Runner, target *remote.Server, enabled bool) {
	if !enabled || target.IsTransferredAway() || !target.FunctionalOrClose() {
		return
	}
	if _, err := runner.Run(ctx, target, []string{"docker rm -f coolify-sentinel"}, remote.Opts{IgnoreErrors: true, Timeout: 30 * time.Second, MaxAttempts: 1}); err != nil {
		log.Printf("cannot stop Sentinel on the deleted server %d", target.ID)
	}
}
