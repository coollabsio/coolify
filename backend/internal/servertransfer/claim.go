// Package servertransfer ports app/Services/ServerTransfer, which moves a server
// to another Coolify instance. The export and the import of the bundle are not
// ported.
package servertransfer

import (
	"errors"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/servers"
)

const isoTime = "2006-01-02T15:04:05-07:00"

// Problem is an error whose text the user gets.
type Problem string

func (p Problem) Error() string { return string(p) }

// Metadata is $server->server_metadata as a map.
func Metadata(server *apiwrite.Record) *apiwrite.Map {
	if m, ok := server.Get("server_metadata").(*apiwrite.Map); ok && m != nil {
		return m
	}
	return apiwrite.M()
}

func section(metadata *apiwrite.Map, name string) *apiwrite.Map {
	if m, ok := metadata.Get(name).(*apiwrite.Map); ok && m != nil {
		return m
	}
	return apiwrite.M()
}

// lock loads the server again and locks its row until the commit.
func lock(u *apiwrite.Unit, id int64) (*apiwrite.Record, error) {
	server, err := u.Load("server", "id=$1", id)
	if err == nil && server == nil {
		err = errors.New("the server was deleted")
	}
	return server, err
}

func saveMetadata(u *apiwrite.Unit, server *apiwrite.Record, metadata *apiwrite.Map) error {
	if err := server.Set("server_metadata", metadata); err != nil {
		return err
	}
	return u.Save(server)
}

// MarkTransferred is ServerTransferClaimer::markTransferred(): another instance
// manages the server now, so this one stops all automations for it.
func MarkTransferred(u *apiwrite.Unit, server *apiwrite.Record, actor *access.Principal, exportID, targetURL any) (*apiwrite.Map, error) {
	return markTransferred(u, server, actor, exportID, targetURL, false)
}

// Release marks a server as transferred to the instance that its owner marker names. Anyone who can write files on the
// host can write the marker, so the address is not trusted.
func Release(u *apiwrite.Unit, server *apiwrite.Record, targetURL string) error {
	_, err := markTransferred(u, server, nil, nil, targetURL, true)
	return err
}

func markTransferred(u *apiwrite.Unit, server *apiwrite.Record, actor *access.Principal, exportID, targetURL any, byMarker bool) (*apiwrite.Map, error) {
	if server.ID() == 0 {
		return nil, Problem("Cannot transfer the Coolify host itself.")
	}
	id := server.ID()
	err := u.InTransaction(func() error {
		server, err := lock(u, id)
		if err != nil {
			return err
		}
		settings, err := u.ServerSettings(id)
		if err != nil {
			return err
		}
		if settings != nil {
			if err := settings.Fill(apiwrite.M("force_disabled", true, "is_sentinel_enabled", false)); err != nil {
				return err
			}
			if err := u.Save(settings); err != nil {
				return err
			}
		}
		metadata := Metadata(server)
		transfer := section(metadata, "transfer")
		if exportID == nil {
			exportID = transfer.Get("export_id")
		}
		transfer.Set("status", "transferred")
		transfer.Set("export_id", exportID)
		transfer.Set("target_instance_url", targetURL)
		transfer.Set("claimed_by_marker", byMarker)
		transfer.Set("transferred_at", u.Now().Format(isoTime))
		for _, key := range []string{"finish", "taken_back_at", "owner_marker_conflict"} {
			transfer.Delete(key)
		}
		metadata.Set("transfer", transfer)
		if err := saveMetadata(u, server, metadata); err != nil {
			return err
		}
		if err := releaseRunners(u, id); err != nil {
			return err
		}
		primary, err := servers.Primary(u, server, actor)
		if err != nil {
			return err
		}
		hosts, err := servers.DNSHosts(u, server, primary)
		if err != nil {
			return err
		}
		// Kept for a take back. Not owned, so this instance never changes or deletes them at the provider.
		parked, err := dns.New(u).ParkResources(hosts)
		if err != nil {
			return err
		}
		transfer.Set("parked_dns_record_ids", parked)
		return saveMetadata(u, server, metadata)
	})
	if err != nil {
		return nil, err
	}
	if err := u.Commit(); err != nil {
		return nil, err
	}
	// The files of the key do not roll back, so they go last.
	if err := u.Remote.DeleteServerKey(server.UUID()); err != nil {
		return nil, err
	}
	return apiwrite.M("server_uuid", server.UUID(), "message", "Server marked as transferred. Automations disabled on this instance."), nil
}

// releaseRunners cancels the GitHub runners of the server without removing them
// at GitHub, because their jobs keep running. No webhook starts a new one.
func releaseRunners(u *apiwrite.Unit, server int64) error {
	if _, err := u.Tx.ExecContext(u.Ctx, "UPDATE github_runner_configs SET is_enabled=false,updated_at=$2 WHERE server_id=$1", server, u.Now().Format("2006-01-02 15:04:05")); err != nil {
		return err
	}
	runners, err := u.List("github_runner_execution", "id", "server_id=$1 AND status IN ('queued','provisioning','idle','running')", server)
	if err != nil {
		return err
	}
	for _, runner := range runners {
		completed := runner.Get("completed_at")
		if completed == nil {
			completed = u.Now()
		}
		if err := runner.Fill(apiwrite.M("status", "cancelled", "error_message", "The server was transferred to another Coolify instance. This instance stopped managing its runners.", "completed_at", completed)); err != nil {
			return err
		}
		if err := u.Save(runner); err != nil {
			return err
		}
	}
	return nil
}
