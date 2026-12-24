package apiwrite

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/handoff"
	"app/internal/remote"
)

var (
	invalidServerUser = regexp.MustCompile(`[^A-Za-z0-9.\-_]`)
	invalidServerIP   = regexp.MustCompile(`[^0-9a-zA-Z.:%-]`)
	notDigit          = regexp.MustCompile(`[^0-9]`)
)

func init() {
	user := func(_ *Unit, _ *Record, value any) (any, error) {
		return invalidServerUser.ReplaceAllString(String(value), ""), nil
	}
	port := func(_ *Unit, _ *Record, value any) (any, error) {
		return Int(notDigit.ReplaceAllString(String(value), "")), nil
	}
	RegisterMutator("server", "user", user)
	RegisterAccessor("server", "user", user)
	RegisterMutator("server", "port", port)
	RegisterAccessor("server", "port", port)
	RegisterMutator("server", "ip", func(_ *Unit, _ *Record, value any) (any, error) { return remote.NormalizeIP(String(value)), nil })
	RegisterAccessor("server", "ip", func(_ *Unit, _ *Record, value any) (any, error) {
		return invalidServerIP.ReplaceAllString(String(value), ""), nil
	})
	RegisterMutator("server", "validation_logs", func(_ *Unit, _ *Record, value any) (any, error) {
		if value == nil {
			return nil, nil
		}
		return purifyText(remote.Redact(String(value), nil, nil))
	})
	// SchemalessAttributes: a JSON object, or NULL for any other value.
	RegisterMutator("server", "proxy", func(_ *Unit, _ *Record, value any) (any, error) {
		switch value.(type) {
		case *Map, []any:
			raw, err := Encode(value)
			return string(raw), err
		}
		return nil, nil
	})
	RegisterAccessor("server", "proxy", func(_ *Unit, _ *Record, value any) (any, error) { return proxyMap(value), nil })

	RegisterHook("server", "retrieved", defaultRedirectEnabled)
	RegisterHook("server", "creating", func(_ *Unit, rec *Record) error {
		proxy := ServerProxy(rec)
		if proxy.Get("unknown_host_status") != nil {
			return nil
		}
		proxy.Set("unknown_host_status", int64(404))
		return rec.Set("proxy", proxy)
	})
	RegisterHook("server", "saving", serverSaving)
	RegisterHook("server", "saved", serverSaved)
	RegisterHook("server", "created", serverCreated)
	RegisterHook("server", "updated", func(*Unit, *Record) error { return nil }) // Server::flushIdentityMap()
	RegisterHook("server", "deleted", func(u *Unit, rec *Record) error {
		if err := u.deleteStars(rec); err != nil {
			return err
		}
		return u.failQueuedDeployments(rec.ID())
	})
	RegisterHook("server", "forceDeleting", serverForceDeleting)
}

// purifyText is Purify::config('validation_logs')->clean() for text without
// markup. The logs of the validation actions that contain HTML need a port of
// the purifier, so they fail here instead of storing other text.
func purifyText(text string) (any, error) {
	if strings.ContainsAny(text, "<&") {
		return nil, &unported{"HTML in servers.validation_logs is not ported"}
	}
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n", ">", "&gt;").Replace(text)
	return strings.Map(func(r rune) rune {
		if r < ' ' && r != '\n' && r != '\t' || r == 0x7f {
			return -1
		}
		return r
	}, text), nil
}

func proxyMap(raw any) *Map {
	value, err := Decode([]byte(String(raw)))
	if err != nil {
		return M()
	}
	switch v := value.(type) {
	case *Map:
		return v
	case []any:
		return fields(v)
	}
	return M()
}

// ServerProxy is $server->proxy. Change the result and pass it to
// rec.Set("proxy", ...), because the map is a copy.
func ServerProxy(rec *Record) *Map { return proxyMap(rec.Raw("proxy")) }

// ServerIP is $server->ip.
func ServerIP(rec *Record) string {
	return invalidServerIP.ReplaceAllString(String(rec.Raw("ip")), "")
}

// ServerPort is $server->port.
func ServerPort(rec *Record) int64 {
	return Int(notDigit.ReplaceAllString(String(rec.Raw("port")), ""))
}

// ServerUser is $server->user.
func ServerUser(rec *Record) string {
	return invalidServerUser.ReplaceAllString(String(rec.Raw("user")), "")
}

// TransferredAway is Server::isTransferredAway().
func TransferredAway(rec *Record) bool {
	metadata, _ := rec.Get("server_metadata").(*Map)
	if metadata == nil {
		return false
	}
	transfer, _ := metadata.Get("transfer").(*Map)
	return transfer != nil && transfer.Get("status") == "transferred"
}

// ServerSettings is $server->settings. It is nil when the row is missing.
func (u *Unit) ServerSettings(serverID int64) (*Record, error) {
	list, err := u.List("server_setting", "id", "server_id=$1", serverID)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	// Lock it, as Load does for the server.
	return u.Load("server_setting", "id=$1", list[0].ID())
}

func defaultRedirectEnabled(_ *Unit, rec *Record) error {
	proxy := ServerProxy(rec)
	if proxy.Get("redirect_enabled") != nil {
		return nil
	}
	proxy.Set("redirect_enabled", true)
	return rec.Set("proxy", proxy)
}

func serverSaving(_ *Unit, rec *Record) error {
	if user := ServerUser(rec); Bool(user) {
		if err := rec.Set("user", Trim(user)); err != nil {
			return err
		}
	}
	ip := ServerIP(rec)
	if !Bool(ip) {
		return nil
	}
	previous := invalidServerIP.ReplaceAllString(String(rec.original.Get("ip")), "")
	changed := slices.Contains(rec.Dirty(), "ip") && Bool(previous)
	if err := rec.Set("ip", Trim(ip)); err != nil || !changed {
		return err
	}
	return rec.Set("ip_previous", previous)
}

func serverSaved(u *Unit, rec *Record) error {
	changed := func(fields ...string) bool {
		return slices.ContainsFunc(fields, func(field string) bool { return slices.Contains(rec.Changed, field) })
	}
	id := rec.ID()
	if changed("ip", "port") {
		settings, err := u.ServerSettings(id)
		if err != nil {
			return err
		}
		if settings != nil {
			if err := u.ForgetHostKey(settings, "address_changed"); err != nil {
				return err
			}
		}
	}
	if key := rec.Raw("private_key_id"); changed("private_key_id") {
		u.ForgetCache(fmt.Sprintf("team:%d:has-weak-private-keys", Int(rec.Raw("team_id"))))
		if loaded, ok := u.Ctx.Value(loadedServerKey(id)).(int64); ok {
			key = loaded
		}
		if key != nil {
			u.RefreshKeyConnections(Int(key))
		}
	} else if changed("user", "ip", "port") {
		u.StopMaster(id)
	}
	return nil
}

type loadedServerKey int64

// KeepServerKey is for a caller that reads $server->privateKey before it saves
// another private_key_id. PHP then still has the old key in memory, so its saved
// event closes the connections of the other servers with the old key.
func (u *Unit) KeepServerKey(server *Record) {
	u.Ctx = context.WithValue(u.Ctx, loadedServerKey(server.ID()), Int(server.Raw("private_key_id")))
}

// StopMaster is SshMultiplexingHelper::removeMuxFile() after the commit: the
// next command connects with the saved user, address and key.
func (u *Unit) StopMaster(serverID int64) {
	u.afterRemote(func(ctx context.Context) error {
		server, err := remote.LoadServer(ctx, u.Effects.Writer, serverID)
		if err != nil {
			return ignoreMissing(err)
		}
		u.Remote.StopMaster(ctx, server)
		return nil
	})
}

// RefreshKeyConnections is refresh_server_connection() after the commit: it
// closes the open connections of all servers that use the key.
func (u *Unit) RefreshKeyConnections(privateKeyID int64) {
	u.afterRemote(func(ctx context.Context) error {
		rows, err := u.Effects.Writer.QueryContext(ctx, "SELECT id FROM servers WHERE private_key_id=$1 AND deleted_at IS NULL ORDER BY id", privateKeyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for _, id := range ids {
			server, err := remote.LoadServer(ctx, u.Effects.Writer, id)
			if ignoreMissing(err) != nil {
				return err
			}
			if err == nil {
				u.Remote.StopMaster(ctx, server)
			}
		}
		return nil
	})
}

// afterRemote runs fn after the commit without the short limit of the other
// side effects, because ssh can wait for a master that hangs.
func (u *Unit) afterRemote(fn func(ctx context.Context) error) {
	u.AfterCommit(func(ctx context.Context) error {
		if u.Remote == nil {
			return errors.New("no SSH runner")
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		return fn(ctx)
	})
}

func ignoreMissing(err error) error {
	if errors.Is(err, remote.ErrServerNotFound) {
		return nil
	}
	return err
}

func serverCreated(u *Unit, rec *Record) error {
	id := rec.ID()
	if _, err := u.Create("server_setting", M("server_id", id)); err != nil {
		return err
	}
	// The settings row is new, so isSwarm() is false here.
	uuid, err := NewPublicID()
	if err != nil {
		return err
	}
	docker := u.New("standalone_docker")
	if err := docker.Fill(M("name", "coolify", "uuid", uuid, "network", "coolify", "server_id", id)); err != nil {
		return err
	}
	if id == 0 {
		docker.raw.Set("id", int64(0))
	}
	if err := u.SaveQuietly(docker); err != nil {
		return err
	}
	if err := defaultRedirectEnabled(u, rec); err != nil {
		return err
	}
	for _, variable := range [][2]any{{"COOLIFY_SERVER_UUID", rec.Raw("uuid")}, {"COOLIFY_SERVER_NAME", rec.Raw("name")}} {
		if _, err := u.Create("shared_environment_variable", M("key", variable[0], "value", variable[1], "type", "server",
			"server_id", id, "team_id", rec.Raw("team_id"), "is_literal", true)); err != nil {
			return err
		}
	}
	// PrivateKey::forgetTeamHasWeakKeys(), which the saved event does for a new server.
	u.ForgetCache(fmt.Sprintf("team:%d:has-weak-private-keys", Int(rec.Raw("team_id"))))
	return nil
}

// deleteStars is HasStars.
func (u *Unit) deleteStars(rec *Record) error {
	_, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM stars WHERE starrable_type=$1 AND starrable_id=$2", rec.Model.Class, rec.ID())
	return err
}

func serverForceDeleting(u *Unit, rec *Record) error {
	id := rec.ID()
	exec := func(query string, args ...any) error {
		_, err := u.Tx.ExecContext(u.Ctx, query, args...)
		return err
	}
	for _, table := range []string{"standalone_dockers", "swarm_dockers"} {
		if err := exec("DELETE FROM "+table+" WHERE server_id=$1", id); err != nil {
			return err
		}
	}
	// The other instance runs the GitHub runners of a transferred server, so they stay registered at GitHub.
	if !TransferredAway(rec) {
		rows, err := u.Tx.QueryContext(u.Ctx, `SELECT github_app_id,runner_id FROM github_runner_executions
 WHERE server_id=$1 AND status IN ('provisioning','idle','running') AND runner_id IS NOT NULL ORDER BY id`, id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var app, runner int64
			if err := rows.Scan(&app, &runner); err != nil {
				return err
			}
			u.Dispatch(handoff.Job{Class: `App\Jobs\DeregisterGithubRunnerJob`, Args: handoff.Args{"githubAppId": app, "runnerId": runner}})
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	for _, table := range []string{"github_runner_executions", "github_runner_configs", "server_settings", "ssl_certificates"} {
		if err := exec("DELETE FROM "+table+" WHERE server_id=$1", id); err != nil {
			return err
		}
	}
	if err := exec("DELETE FROM notification_throttles WHERE notifiable_type=$1 AND notifiable_id=$2", rec.Model.Class, id); err != nil {
		return err
	}
	if err := exec("DELETE FROM image_scan_policies WHERE scope_type=$1 AND scope_id=$2", rec.Model.Class, id); err != nil {
		return err
	}
	u.forgetKnownHosts(rec.UUID(), "")
	return nil
}

func (u *Unit) forgetKnownHosts(serverUUID, pinnedKey string) {
	u.afterRemote(func(ctx context.Context) error {
		u.Remote.DeleteStaleKnownHosts(ctx, serverUUID, pinnedKey)
		return nil
	})
}

// failQueuedDeployments fails the queued deployments of a deleted server,
// because they can never start.
func (u *Unit) failQueuedDeployments(serverID int64) error {
	list, err := u.List("application_deployment_queue", "id", "server_id=$1 AND status='queued'", serverID)
	if err != nil {
		return err
	}
	now := u.Now()
	for _, deployment := range list {
		logs := []any{}
		if raw := String(deployment.Raw("logs")); strings.TrimSpace(raw) != "" {
			value, err := Decode([]byte(raw))
			previous, ok := value.([]any)
			if err != nil || !ok {
				logs = nil // Keep a history that cannot be decoded.
			} else {
				logs = previous
			}
		}
		saved := deployment.Raw("logs")
		if logs != nil {
			raw, err := Encode(append(logs, M("command", nil, "output", "The server was deleted.", "type", "stderr",
				"timestamp", now.Format("2006-01-02T15:04:05.000000Z"), "hidden", false, "batch", 1, "order", len(logs)+1)))
			if err != nil {
				return err
			}
			saved = string(raw)
		}
		result, err := u.Tx.ExecContext(u.Ctx, `UPDATE application_deployment_queues SET status='failed',finished_at=$1,updated_at=$1,logs=$2
 WHERE id=$3 AND status='queued'`, now.Format(timeFormat), saved, deployment.ID())
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n == 0 {
			continue
		}
		var team int64
		err = u.Tx.QueryRowContext(u.Ctx, `SELECT p.team_id FROM applications a JOIN environments e ON e.id=a.environment_id
 JOIN projects p ON p.id=e.project_id WHERE a.id=$1 AND a.deleted_at IS NULL`, Int(deployment.Raw("application_id"))).Scan(&team)
		if err == nil {
			u.broadcast(handoff.Job{Class: `App\Events\DeploymentQueueChanged`, Args: handoff.Args{"teamId": team}})
		}
		uuid := deployment.Text("deployment_uuid")
		event := handoff.Job{Class: `App\Events\DeploymentLogUpdated`, Args: handoff.Args{"deploymentUuid": uuid}}
		u.broadcast(event)
		u.AfterCommit(func(ctx context.Context) error {
			if cache, err := u.Cache(); err == nil {
				if first, err := cache.Add(ctx, "deployment-log-broadcast:"+uuid, "1", time.Second); err == nil && first {
					u.push(ctx, event)
				}
			}
			return nil
		})
	}
	return nil
}

// broadcast starts a UI event. Like broadcastSafely() it never fails the request.
func (u *Unit) broadcast(event handoff.Job) {
	u.AfterCommit(func(ctx context.Context) error {
		u.push(ctx, event)
		return nil
	})
}

func (u *Unit) push(ctx context.Context, event handoff.Job) {
	if u.Queue == nil || u.Queue.Push(ctx, event) != nil {
		log.Printf("cannot broadcast %s", handoff.ShortName(event.Class))
	}
}
