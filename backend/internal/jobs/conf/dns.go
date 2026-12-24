// Package conf runs the jobs for DNS records and coolify.json configuration.
package conf

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"time"

	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/handoff"
	"app/internal/live"
	"github.com/jackc/pgx/v5/pgconn"
)

const releaseAttempts = 3

func init() {
	live.Register("ReleaseManagedDnsRecordsJob", releaseManagedRecords, live.Options{Tries: releaseAttempts, Timeout: 2 * time.Minute})
	live.Register("ReleaseRemovedDnsHostnamesJob", releaseRemovedHostnames, live.Options{Tries: releaseAttempts, Timeout: 2 * time.Minute})
	live.Register("ConfigureDnsRecordJob", configureRecord, live.Options{Tries: 3, MaxExceptions: 1, Timeout: 30 * time.Second, Failed: configureFailed})
}

// again is the end of a release that must run again: later, or never after the
// last attempt.
func again(ctx context.Context) error {
	if attempt := live.Attempt(ctx); attempt < releaseAttempts {
		return live.Release(time.Duration(attempt) * time.Minute)
	}
	log.Print("managed DNS records could not be cleaned up; they were left in place")
	return nil
}

func releaseManagedRecords(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		ResourceType string `json:"resourceType"`
		ResourceID   int64  `json:"resourceId"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	done := false
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		done, err = dns.New(u).ReleaseResource(args.ResourceType, args.ResourceID)
		return err
	})
	if err != nil || done {
		return err
	}
	return again(ctx)
}

var domainModels = map[string]string{
	`App\Models\Application`:        "application",
	`App\Models\ApplicationPreview`: "application_preview",
	`App\Models\ServiceApplication`: "service_application",
}

// domainModel loads the application, preview or service application, or nil.
func domainModel(u *apiwrite.Unit, class string, id int64) (*apiwrite.Record, error) {
	kind := domainModels[class]
	if kind == "" {
		return nil, nil
	}
	list, err := u.List(kind, "id", "id=$1", id)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

func releaseRemovedHostnames(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		ResourceType string   `json:"resourceType"`
		ResourceID   int64    `json:"resourceId"`
		Team         int64    `json:"teamId"`
		Hostnames    []string `json:"hostnames"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	retry := false
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		resource, err := domainModel(u, args.ResourceType, args.ResourceID)
		if err != nil || resource == nil {
			return err // ReleaseManagedDnsRecordsJob releases the records of a deleted resource.
		}
		m := dns.New(u)
		for _, hostname := range args.Hostnames {
			result, err := m.ReleaseHostname(resource, hostname, args.Team, true)
			if err != nil {
				return err
			}
			retry = retry || result.Retry()
		}
		return nil
	})
	if err != nil || !retry {
		return err
	}
	return again(ctx)
}

type configureArgs struct {
	Team         int64   `json:"teamId"`
	Zone         int64   `json:"zoneId"`
	ResourceType *string `json:"resourceType"`
	ResourceID   *int64  `json:"resourceId"`
	Hostname     string  `json:"hostname"`
	Content      string  `json:"content"`
	OnlyUnused   *bool   `json:"onlyUnusedHostname"`
}

// finished tells the browser the result of the job.
func (a configureArgs) finished(ctx context.Context, d *live.Deps, successful bool, credential, message string, conflict any) error {
	return d.Queue.Push(ctx, handoff.Job{Class: `App\Events\DnsRecordConfigurationFinished`, Args: handoff.Args{
		"teamId": a.Team, "resourceType": a.ResourceType, "resourceId": a.ResourceID, "hostname": a.Hostname,
		"successful": successful, "credential": credential, "message": message, "conflict": conflict,
	}})
}

func configureFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, _ error) error {
	var args configureArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return args.finished(ctx, d, false, "", "The DNS zone is no longer available.", nil)
}

// configureRecord creates the record of a new hostname. A record with another
// value is replaced only when Coolify created it and no other resource uses it.
// Otherwise the user decides about the conflict.
func configureRecord(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args configureArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	var credential, message string
	var conflict *dns.Conflict
	successful := false
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		m := dns.New(u)
		zone, err := m.Zone(args.Team, args.Zone)
		if err != nil {
			return err
		}
		if zone == nil {
			return live.Fail(errors.New("No query results for model [App\\Models\\DnsProviderZone]."))
		}
		credential = zone.Token.Name
		if !dns.IsPublic(args.Content) {
			message = dns.NoPublicAddressMessage
			return nil
		}
		change := dns.Change{Zone: zone, Hostname: args.Hostname, Content: args.Content, OnlyUnused: args.OnlyUnused == nil || *args.OnlyUnused}
		if args.ResourceType != nil && args.ResourceID != nil {
			resource, err := domainModel(u, *args.ResourceType, *args.ResourceID)
			if err != nil {
				return err
			}
			if resource != nil {
				change.Users = []*apiwrite.Record{resource}
			}
		}
		_, err = m.Create(change)
		message = "DNS record added for " + args.Hostname + "."
		if errors.As(err, &conflict) {
			unused, failed := m.IsUnusedCoolifyRecord(zone, conflict.RecordID, conflict.Comment, args.Hostname, change.Users)
			if failed != nil {
				return failed
			}
			if !unused {
				message = conflict.Error()
				return nil
			}
			change.OnlyUnused = true
			_, err = m.Replace(change, conflict.RecordID, conflict.Current)
			message = "DNS record replaced for " + args.Hostname + ". It pointed to " + conflict.Current + ", which no other resource uses."
			conflict = nil
		}
		var database *pgconn.PgError
		switch {
		case err == nil:
			successful = true
			return nil
		case errors.Is(err, dns.ErrBusy):
			if attempt := live.Attempt(ctx); attempt < 3 {
				return live.Release(time.Duration(attempt) * 10 * time.Second)
			}
			message = "Another DNS change for this hostname is still in progress. Try again later."
			return nil
		case ctx.Err() != nil || errors.As(err, &database):
			return err
		}
		message = err.Error()
		return nil
	})
	if err != nil {
		return err
	}
	var details any
	if conflict != nil {
		details = apiwrite.M("zone_id", args.Zone, "record_id", conflict.RecordID, "current", conflict.Current, "proposed", conflict.Proposed)
	}
	return args.finished(ctx, d, successful, credential, message, details)
}

func missing(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return live.ErrMissingModel
	}
	return err
}
