package servers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"app/internal/apikeys"
	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/phpserialize"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/remote"
	hosts "app/internal/servers"
	"app/internal/serverstate"
)

const (
	rotationKept  = 24 * time.Hour // RotatePrivateKeyJob::RESULT_TTL_SECONDS
	oldKeyPending = "moved_old_pending"
	// oldKeyGrace is the shortest wait before the old key is removed. Work that started before the rotation still uses it.
	oldKeyGrace = 3600
)

func init() {
	live.Register("RotatePrivateKeyJob", rotatePrivateKey, live.Options{Timeout: 30 * time.Minute, Failed: rotationFailed,
		Overlap: &live.Overlap{ExpireAfter: 31 * time.Minute, Key: func(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
			args, err := rotationArgs(raw)
			return fmt.Sprintf("rotate-private-key-%d", args.Old), err
		}}})
	live.Register("RemoveRotatedAuthorizedKeyJob", removeRotatedKey, live.Options{Tries: 3, Timeout: 5 * time.Minute,
		Backoff: []time.Duration{5 * time.Minute, 30 * time.Minute}, Failed: removalFailed})
}

type rotation struct {
	Old       int64  `json:"oldPrivateKeyId"`
	New       int64  `json:"newPrivateKeyId"`
	StartedBy *int64 `json:"startedByUserId"`
}

func rotationArgs(raw json.RawMessage) (args rotation, err error) {
	err = json.Unmarshal(raw, &args)
	return args, err
}

// rotator moves the servers of one key to another key. A server moves only after the new key logs in, and a server that
// fails stays on the old key, so the rotation can run again.
type rotator struct {
	*live.Deps
	env      *serverstate.Env
	old, new *apiwrite.Record
	key      hosts.Replacement
	keyError error
}

func rotationState(ctx context.Context, env *serverstate.Env, keyUUID string) (*phpserialize.Value, error) {
	state, err := env.Cache.GetValue(ctx, "private-key-rotation:"+keyUUID)
	if state == nil && err == nil {
		state = phpserialize.List()
	}
	return state, err
}

func saveRotation(ctx context.Context, env *serverstate.Env, keyUUID string, state *phpserialize.Value) error {
	return env.Cache.PutValue(ctx, "private-key-rotation:"+keyUUID, state, rotationKept)
}

func rotatePrivateKey(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	args, err := rotationArgs(raw)
	if err != nil {
		return err
	}
	r := rotator{Deps: d, env: envOf(d)}
	var servers []*apiwrite.Record
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		if r.old, err = u.Load("private_key", "id=$1", args.Old); err != nil || r.old == nil {
			return err
		}
		team := r.old.Raw("team_id")
		if r.new, err = u.Load("private_key", "id=$1 AND team_id=$2", args.New, team); err != nil || r.new == nil {
			return err
		}
		servers, err = u.List("server", "id", "team_id=$1 AND private_key_id=$2", team, args.Old)
		return err
	})
	if err != nil || r.old == nil {
		return err
	}
	state, err := rotationState(ctx, r.env, r.old.UUID())
	if err != nil {
		return err
	}
	if r.new == nil {
		state.Set("status", phpserialize.Text("failed"))
		state.Set("error", phpserialize.Text("The new key does not exist anymore."))
		return saveRotation(ctx, r.env, r.old.UUID(), state)
	}
	r.readKeys()

	results := phpserialize.List()
	state.Set("status", phpserialize.Text("running"))
	state.Set("new_private_key_id", phpserialize.Number(r.new.ID()))
	state.Set("servers", results)
	counts, good := apiwrite.M(), true
	for _, record := range servers {
		status, message, err := r.move(ctx, record)
		if err != nil {
			return err
		}
		result := phpserialize.List()
		result.Set("name", phpserialize.Text(record.Text("name")))
		result.Set("status", phpserialize.Text(status))
		result.Set("message", phpserialize.Text(message))
		results.Set(record.UUID(), result)
		if err := saveRotation(ctx, r.env, r.old.UUID(), state); err != nil {
			return err
		}
		counts.Set(status, apiwrite.Int(counts.Get(status))+1)
		moved := status == oldKeyPending
		good = good && moved
		if err := r.audit(ctx, "system.server.ssh_key_rotated", moved, "team_id", r.old.Raw("team_id"), "server_uuid", record.UUID(), "server_name", record.Get("name"),
			"old_private_key_uuid", r.old.UUID(), "new_private_key_uuid", r.new.UUID(), "result", status); err != nil {
			return err
		}
	}
	state.Set("status", phpserialize.Text("finished"))
	if err := saveRotation(ctx, r.env, r.old.UUID(), state); err != nil {
		return err
	}
	var summary any = counts
	if len(servers) == 0 {
		summary = []any{}
	}
	return r.audit(ctx, "system.private_key.rotated", good, "team_id", r.old.Raw("team_id"), "private_key_uuid", r.old.UUID(), "private_key_name", r.old.Get("name"),
		"new_private_key_uuid", r.new.UUID(), "started_by_user_id", args.StartedBy, "servers", summary)
}

func (r *rotator) readKeys() {
	oldBody, oldOK := apikeys.Body(r.old.Text("private_key"))
	newBody, newOK := apikeys.Body(r.new.Text("private_key"))
	if !oldOK || !newOK {
		r.keyError = errors.New("The private key is invalid.")
	}
	r.key = hosts.Replacement{Line: hosts.KeyLine(newBody, r.new.UUID()), OldBody: oldBody}
}

func (r *rotator) audit(ctx context.Context, event string, good bool, context ...any) error {
	level := "info"
	if !good {
		level = "warning"
	}
	return r.Write.InTx(ctx, func(u *apiwrite.Unit) error { return u.Audit(event, apiwrite.M(context...), level) })
}

var olderServer = regexp.MustCompile(`^OpenSSH_(\d+\.\d+)`)

// refusesPostQuantum is $server->acceptsPostQuantumSshKeys() === false.
func refusesPostQuantum(s *serverstate.Server) bool {
	if s.Metadata == nil {
		return false
	}
	found := olderServer.FindStringSubmatch(apiwrite.String(s.Metadata.Get("ssh_server_software")))
	return found != nil && phpvalue.CompareVersions(found[1], "10.6") < 0
}

// move returns an error only when the job must stop.
func (r *rotator) move(ctx context.Context, record *apiwrite.Record) (status, message string, err error) {
	server, err := serverstate.Load(ctx, r.DB, record.ID())
	if err != nil {
		return "", "", err
	}
	switch {
	case server.IsTransferredAway():
		return "skipped", "Another Coolify instance manages this server now.", nil
	case server.Skip():
		return "unreachable", "The server is disabled or has no IP address.", nil
	case strings.HasPrefix(r.key.Line, "ssh-mldsa44-ed25519 ") && refusesPostQuantum(server):
		return "unsupported", "Post quantum keys need OpenSSH 10.6 or newer. Update OpenSSH or the operating system of the server.", nil
	}
	failure := r.keyError
	if failure == nil {
		failure = hosts.AddRotatedKey(ctx, r.Remote, server.Server, r.key)
	}
	if ctx.Err() != nil {
		return "", "", ctx.Err()
	}
	if failure != nil {
		code := 0
		if failed := (*remote.Error)(nil); errors.As(failure, &failed) {
			code = failed.Code
		}
		switch code {
		case hosts.OldKeyNotFound:
			return "old_key_not_found", "The old key is not in ~/.ssh/authorized_keys of the SSH user, so Coolify cannot replace it there. Add the new key on the server yourself.", nil
		case 255: // ssh cannot connect or log in.
			return "unreachable", "Could not connect: " + errorWithoutHost(server.Server, failure), nil
		}
		return "failed", "Could not add the new key: " + errorWithoutHost(server.Server, failure), nil
	}
	works, err := r.env.KeyWorks(ctx, server, r.new.ID())
	if err != nil {
		return "", "", err
	}
	if !works {
		// When this fails, the server stays on the old key. The next rotation adds the same new key again.
		if err := r.undo(ctx, server); err != nil && ctx.Err() != nil {
			return "", "", ctx.Err()
		}
		return "failed", "The new key could not log in. Check the AuthorizedKeysFile setting of sshd.", nil
	}
	delay := int64(oldKeyGrace)
	err = r.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		settings, err := u.ServerSettings(record.ID())
		if err != nil {
			return err
		}
		delay = max(delay, apiwrite.Int(settings.Raw("dynamic_timeout"))+300)
		current, err := u.Load("server", "id=$1", record.ID())
		if err != nil || current == nil {
			return err
		}
		current.Set("private_key_id", r.new.ID())
		// The saved hook closes the open connections, so the next command logs in with the new key.
		if err := u.Save(current); err != nil {
			return err
		}
		u.Dispatch(handoff.Job{Class: `App\Jobs\RemoveRotatedAuthorizedKeyJob`, Delay: time.Duration(delay) * time.Second, Args: handoff.Args{
			"serverId": record.ID(), "oldPrivateKeyId": r.old.ID(), "oldPrivateKeyUuid": r.old.UUID(), "oldPublicKeyBody": r.key.OldBody}})
		return nil
	})
	return oldKeyPending, "Moved to the new key. The old key is removed from the server in " + phptime.InWords(delay, 2) + ", when jobs that started before the rotation have finished.", err
}

func (r *rotator) undo(ctx context.Context, server *serverstate.Server) error {
	body, _ := apikeys.Body(r.new.Text("private_key"))
	used, err := usedOnSameHost(ctx, r.Deps, server.ID, r.new.ID(), body)
	if err != nil || used {
		return err
	}
	return hosts.UndoRotatedKey(ctx, r.Remote, server.Server, r.key)
}

func usedOnSameHost(ctx context.Context, d *live.Deps, serverID, keyID int64, body string) (used bool, err error) {
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		server, err := u.Load("server", "id=$1", serverID)
		if err != nil || server == nil {
			return err
		}
		settings, err := u.ServerSettings(serverID)
		if err != nil {
			return err
		}
		used, err = hosts.UsedOnSameHost(u, server, settings, keyID, body)
		return err
	})
	return used, err
}

var sshPrefix = regexp.MustCompile(`(?i)^ssh: connect to host the server port \d+:\s*`)

// errorWithoutHost removes the host address from SSH errors, because the page shows only server names.
func errorWithoutHost(server *remote.Server, failure error) string {
	message := remote.Redact(failure.Error(), nil, nil)
	if server.IP != "" {
		message = strings.ReplaceAll(message, server.IP, "the server")
	}
	return strings.Trim(sshPrefix.ReplaceAllString(message, ""), " \n\r\t\v\x00")
}

func rotationFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, _ error) error {
	args, err := rotationArgs(raw)
	if err != nil {
		return err
	}
	uuid := ""
	if err := d.DB.QueryRowContext(ctx, "SELECT coalesce(max(uuid),'') FROM private_keys WHERE id = $1", args.Old).Scan(&uuid); err != nil || uuid == "" {
		return err
	}
	env := envOf(d)
	state, err := rotationState(ctx, env, uuid)
	if err != nil {
		return err
	}
	state.Set("status", phpserialize.Text("failed"))
	state.Set("error", phpserialize.Text("The rotation stopped. Start it again."))
	return saveRotation(ctx, env, uuid, state)
}

// removal takes the old key from a server some time after its rotation. It is safe to run again.
type removal struct {
	Server  int64  `json:"serverId"`
	KeyID   int64  `json:"oldPrivateKeyId"`
	KeyUUID string `json:"oldPrivateKeyUuid"`
	Body    string `json:"oldPublicKeyBody"`
}

func (a removal) load(ctx context.Context, d *live.Deps, raw json.RawMessage) (removal, *serverstate.Server, error) {
	if err := json.Unmarshal(raw, &a); err != nil {
		return a, nil, err
	}
	if _, err := remote.LoadServer(ctx, d.DB, a.Server); errors.Is(err, remote.ErrServerNotFound) {
		return a, nil, nil
	} else if err != nil {
		return a, nil, err
	}
	server, err := serverstate.Load(ctx, d.DB, a.Server)
	return a, server, err
}

func removeRotatedKey(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	a, server, err := removal{}.load(ctx, d, raw)
	if err != nil || server == nil {
		return err
	}
	const kept = "The old key stays on the server, because "
	uses, err := a.stillUsed(ctx, d, server)
	if err != nil {
		return err
	}
	if uses {
		return a.report(ctx, d, server, "moved_old_not_removed", kept+"the server uses it again.")
	}
	if server.IsTransferredAway() || server.Skip() {
		return a.report(ctx, d, server, "moved_old_not_removed", kept+"Coolify does not run commands on it.")
	}
	used, err := usedOnSameHost(ctx, d, server.ID, a.KeyID, a.Body)
	if err != nil {
		return err
	}
	if used {
		return a.report(ctx, d, server, "moved_old_not_removed", kept+"another server for this host uses it.")
	}
	if err := hosts.RemovePublicKey(ctx, d.Remote, server.Server, a.Body, remote.Opts{}); err != nil {
		return err
	}
	return a.report(ctx, d, server, "moved", "Moved to the new key. The old key was removed.")
}

func removalFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, cause error) error {
	a, server, err := removal{}.load(ctx, d, raw)
	if err != nil || server == nil {
		return err
	}
	message := "The job stopped."
	if cause != nil {
		message = errorWithoutHost(server.Server, cause)
	}
	return a.report(ctx, d, server, "moved_old_not_removed", "The old key was not removed: "+message)
}

func (a removal) stillUsed(ctx context.Context, d *live.Deps, server *serverstate.Server) (same bool, err error) {
	if !server.PrivateKeyID.Valid {
		return false, nil
	}
	if server.PrivateKeyID.Int64 == a.KeyID {
		return true, nil
	}
	fingerprint := apikeys.BodyFingerprint(a.Body)
	if fingerprint == "" {
		return false, nil
	}
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		key, err := u.Load("private_key", "id=$1", server.PrivateKeyID.Int64)
		if err != nil || key == nil {
			return err
		}
		current := key.Text("fingerprint")
		if current == "" {
			current = apikeys.Fingerprint(key.Text("private_key"))
		}
		same = current == fingerprint
		return nil
	})
	return same, err
}

// report updates the row of the server in the result of the rotation, while the rotation still waits for this job.
func (a removal) report(ctx context.Context, d *live.Deps, server *serverstate.Server, status, message string) error {
	r := rotator{Deps: d}
	if err := r.audit(ctx, "system.server.ssh_key_old_removed", status == "moved", "team_id", server.TeamID, "server_uuid", server.UUID, "server_name", server.Name,
		"old_private_key_uuid", a.KeyUUID, "result", status); err != nil {
		return err
	}
	env := envOf(d)
	state, err := rotationState(ctx, env, a.KeyUUID)
	if err != nil {
		return err
	}
	row := state.Get("servers").Get(server.UUID)
	if row == nil {
		return nil
	}
	if current, _ := row.Get("status").Str(); current != oldKeyPending {
		return nil
	}
	row.Set("status", phpserialize.Text(status))
	row.Set("message", phpserialize.Text(message))
	return saveRotation(ctx, env, a.KeyUUID, state)
}
