package servertransfer

import (
	"path"
	"strings"

	"app/internal/apiwrite"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/models"
)

// Claim is ServerTransferClaimer::claim(): this instance manages the server from now on, and the owner marker on the
// host tells it to the previous one. The caller must have committed the server row. The marker is written before the
// commit, so a host that does not answer changes nothing here: call Restart after an error.
func Claim(u *apiwrite.Unit, id int64) (result *apiwrite.Map, err error) {
	defer caught(&err)
	if id == 0 {
		return nil, Problem("Cannot claim the Coolify host itself.")
	}
	instance := instanceURL(u)
	if instance == "" {
		return nil, Problem("Instance URL (FQDN or APP_URL) must be set before claiming a server.")
	}
	// The first commands to the host run before the lock: a host that does not answer keeps the caller waiting, but not
	// the other writers of the database. The first connection also pins the host key over its own database connection,
	// which would wait forever for the lock.
	host := must(remote.LoadServer(u.Ctx, u.Tx, id))
	host.Enabling, host.Settings.ForceDisabled = true, false // An archive is disabled until this claim.
	check1(u.Remote.LearnHostKey(u.Ctx, host, false))
	must(u.Remote.Run(u.Ctx, host, []string{"mkdir -p " + path.Dir(serverstate.OwnerMarkerPath)}, remote.Opts{}))
	server := must(lock(u, id))
	metadata := Metadata(server)
	transfer := section(metadata, "transfer")
	claim := apiwrite.M("claim_id", must(apiwrite.NewPublicID()), "instance_url", instance, "server_uuid", server.UUID, "team_id", server.TeamID,
		"claimed_at", u.Now().Format(isoTime), "export_id", transfer.Get("export_id"), "schema_version", int64(SchemaVersion))

	// An archive does not use a server slot, so taking it back needs a free one.
	if must(overLimit(u, server)) {
		return nil, Problem("Your team is over its server limit. Upgrade your subscription or remove a server first.")
	}
	atomic(u, func() {
		if settings := must(u.ServerSettings(id)); settings != nil {
			check1(settings.Set("sentinel_custom_url", instance))
			// The instance that managed the server before keeps a copy of the old token.
			check1(u.GenerateSentinelToken(settings, must(models.Record(u.Ctx, server))))
			check1(settings.Set("is_sentinel_enabled", true))
			check1(settings.Set("force_disabled", false))
			check1(u.Save(settings))
		}
		transfer.Set("status", "claimed")
		transfer.Set("claimed_at", claim.Get("claimed_at"))
		transfer.Set("claim", claim)
		transfer.Delete("owner_marker_conflict")
		transfer.Delete("claimed_by_marker")
		metadata.Set("transfer", transfer)
		check1(saveMetadata(u, server, metadata))
		check1(writeOwnerMarker(u, id, claim))
	})
	return apiwrite.M("server_uuid", server.UUID, "claim", claim, "message", "This Coolify instance now manages the server."), nil
}

func overLimit(u *apiwrite.Unit, server *models.Server) (bool, error) {
	team := server.TeamID
	if server.IsTransferredAway() {
		return u.ServerLimitReached(team)
	}
	if !u.Cloud || team == 0 {
		return false, nil
	}
	return u.Exists(`teams t WHERE t.id=$1 AND COALESCE(t.custom_server_limit,2)<(SELECT count(*) FROM servers s WHERE s.team_id=t.id
 AND s.deleted_at IS NULL AND COALESCE(s.server_metadata#>>'{transfer,status}','')<>'transferred')`, team)
}

func writeOwnerMarker(u *apiwrite.Unit, id int64, claim *apiwrite.Map) error {
	server, err := remote.LoadServer(u.Ctx, u.Tx, id)
	if err != nil {
		return err
	}
	server.Enabling = true
	marker, err := apiwrite.Encode(apiwrite.M("claim_id", claim.Get("claim_id"), "instance_url", claim.Get("instance_url"), "server_uuid", claim.Get("server_uuid"), "claimed_at", claim.Get("claimed_at")))
	if err != nil {
		return err
	}
	return u.Remote.WriteFile(u.Ctx, server, serverstate.OwnerMarkerPath, strings.ReplaceAll(string(marker), `\/`, "/"), remote.Opts{})
}
