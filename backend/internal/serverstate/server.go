// Package serverstate reads and writes the state of a managed server and of the
// resources on it. It ports the status parts of App\Models\Server for the API,
// the jobs and the web pages.
package serverstate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/remote"
	"app/internal/sqltext"
	"app/models"
)

// Env is what the functions of this package share.
type Env struct {
	DB     *sqltext.DB
	Cache  remote.RedisCache // Laravel's cache store.
	Remote *remote.Runner
	Queue  apiwrite.Dispatcher
	Write  *apiwrite.Service
	Now    func() time.Time
	Cloud  bool

	Version string // The version of this Coolify instance.
	Root    string // base_path()
	Storage string // storage_path()
}

// RequestEnv is the Env of a request that acting works for.
func RequestEnv(acting *apiwrite.Service, version, root string) (*Env, error) {
	cache, ok := acting.Remote.Cache.(remote.RedisCache)
	if !ok {
		return nil, errors.New("serverstate: no Redis cache")
	}
	return &Env{DB: acting.DB, Cache: cache, Remote: acting.Remote, Queue: acting.Queue, Write: acting, Now: (&apiwrite.Unit{Service: acting}).Now, Cloud: acting.Cloud,
		Version: version, Root: root, Storage: remote.ConfigFromEnv().StorageDir}, nil
}

// Push starts a PHP job, action, broadcast event or notification.
func (e *Env) Push(ctx context.Context, class string, args handoff.Args) error {
	return e.Queue.Push(ctx, handoff.Job{Class: class, Args: args})
}

// Notify is $team->notify(new <class>(...)).
func (e *Env) Notify(ctx context.Context, team int64, class string, args handoff.Args) error {
	args["notifiable"] = handoff.Model("Team", team)
	return e.Push(ctx, `App\Notifications\`+class, args)
}

func (e *Env) stamp() string { return e.Now().UTC().Format(time.DateTime) }

// Server is a server with the columns that decide which checks it needs.
type Server struct {
	*remote.Server
	Proxy    *apiwrite.Map // The schemaless attributes. Never nil.
	Metadata *apiwrite.Map // server_metadata. Nil when it is null.

	SentinelUpdated time.Time
	SentinelWaiting sql.NullTime

	Role                 string // ServerRole: deployment, build or both.
	SwarmManager         bool
	SwarmWorker          bool
	BuildSentinel        bool // is_build_server_sentinel_enabled
	SentinelPull         bool
	SentinelPushInterval int64
	DiskThreshold        int64
	LogDrain             sql.NullString
	PendingHostKey       sql.NullString
}

const serverColumns = `s.proxy, s.server_metadata, s.sentinel_updated_at, s.sentinel_waiting_since,
	COALESCE(t.server_role, CASE WHEN t.is_build_server THEN 'build' ELSE 'both' END), t.is_swarm_manager, t.is_swarm_worker,
	t.is_build_server_sentinel_enabled, t.is_sentinel_pull_enabled, t.sentinel_push_interval_seconds,
	t.server_disk_usage_notification_threshold, t.logdrain_type, t.ssh_host_key_pending`

// Load reads a server, also a deleted one, as a queued PHP job does. A missing one gives remote.ErrServerNotFound.
func Load(ctx context.Context, db remote.Querier, id int64) (*Server, error) {
	base, err := remote.LoadServerWithTrashed(ctx, db, id)
	if err != nil {
		return nil, err
	}
	s := &Server{Server: base}
	var proxy, metadata []byte
	err = db.QueryRowContext(ctx, `SELECT `+serverColumns+` FROM servers s JOIN server_settings t ON t.server_id = s.id WHERE s.id = $1 ORDER BY t.id LIMIT 1`, id).
		Scan(&proxy, &metadata, &s.SentinelUpdated, &s.SentinelWaiting, &s.Role, &s.SwarmManager, &s.SwarmWorker,
			&s.BuildSentinel, &s.SentinelPull, &s.SentinelPushInterval, &s.DiskThreshold, &s.LogDrain, &s.PendingHostKey)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, remote.ErrServerNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load the state of server %d: %w", id, err)
	}
	if s.Proxy = object(proxy); s.Proxy == nil {
		s.Proxy = apiwrite.M()
	}
	s.Metadata = object(metadata)
	return s, nil
}

func object(raw []byte) *apiwrite.Map {
	value, _ := apiwrite.Decode(raw)
	m, _ := value.(*apiwrite.Map)
	return m
}

func (s *Server) IsSwarm() bool     { return s.SwarmManager || s.SwarmWorker }
func (s *Server) IsBuild() bool     { return s.Role == "build" }
func (s *Server) ProxyType() string { return apiwrite.String(s.Proxy.Get("type")) }

// Functional is isFunctional(): it also removes the SSH socket of a server that is not functional.
func (e *Env) Functional(s *Server) bool { return s.FunctionalOrClose() }

// SentinelEnabled is isSentinelEnabled(). It does not read is_sentinel_enabled, as in PHP.
func (s *Server) SentinelEnabled() bool {
	return !(s.IsBuild() && !s.BuildSentinel) && !s.IsSwarm() && !s.Settings.ForceDisabled && !s.IsTransferredAway()
}

// SentinelWait is waitBeforeDoingSshCheck().
func (s *Server) SentinelWait() time.Duration {
	return max(120, time.Duration(s.SentinelPushInterval)*3) * time.Second
}

// SentinelLive is isSentinelLive().
func (s *Server) SentinelLive(now time.Time) bool {
	return s.SentinelUpdated.After(now.Add(-s.SentinelWait()))
}

// FluentBitLogDrain is isFluentBitLogDrainEnabled().
func (s *Server) FluentBitLogDrain() bool {
	return slices.Contains([]string{"newrelic", "axiom", "custom"}, s.LogDrain.String)
}

// ProxySet is proxySet().
func (e *Env) ProxySet(s *Server) bool {
	kind := s.ProxyType()
	return kind != "" && kind != "0" && kind != "NONE" && e.Functional(s) && !s.SwarmWorker && s.Role != "build"
}

// ProxyShouldRun is isProxyShouldRun().
func (s *Server) ProxyShouldRun() bool { return s.ProxyType() != "NONE" && !s.IsBuild() }

// ProxyTransition is isProxyTransitionInProgress().
func (e *Env) ProxyTransition(ctx context.Context, s *Server) (bool, error) {
	_, found, err := e.Cache.Get(ctx, "proxy-transition:"+s.UUID)
	return found, err
}

// proxyWithDefault adds redirect_enabled, which the PHP model sets on each server that it reads. So each save of
// the model writes it. The expression reads the stored value, so a change of another process stays. An unchanged value
// keeps its text, because jsonb sorts the keys.
const proxyWithDefault = `('{"redirect_enabled": true}'::jsonb || CASE WHEN jsonb_typeof(proxy::jsonb) = 'object' THEN
	CASE WHEN proxy::jsonb ->> 'redirect_enabled' IS NULL THEN proxy::jsonb - 'redirect_enabled' ELSE proxy::jsonb END ELSE '{}'::jsonb END)`

// Save is $server->update([...]) for columns without a model event. It always writes updated_at.
// proxy holds changed proxy attributes and can be nil.
func (e *Env) Save(ctx context.Context, db remote.Querier, s *Server, columns, proxy *apiwrite.Map) error {
	patch, err := apiwrite.Encode(proxy)
	if err != nil {
		return err
	}
	if proxy.Len() == 0 {
		patch = []byte("{}")
	}
	for _, key := range proxy.Keys() {
		s.Proxy.Set(key, proxy.Get(key))
	}
	sets, args := []sqltext.SQL{"proxy = CASE WHEN proxy::jsonb = " + proxyWithDefault + " || $2::jsonb THEN proxy ELSE (" + proxyWithDefault + " || $2::jsonb)::json END", "updated_at = $3"}, []any{s.ID, string(patch), e.stamp()}
	for _, name := range columns.Keys() {
		value := columns.Get(name)
		switch v := value.(type) {
		case *apiwrite.Map:
			raw, err := apiwrite.Encode(v)
			if err != nil {
				return err
			}
			value = string(raw)
		case time.Time:
			value = v.UTC().Format(time.DateTime)
		}
		args = append(args, value)
		sets = append(sets, sqltext.Ident(name)+" = "+sqltext.Param(len(args)))
	}
	_, err = db.ExecContext(ctx, "UPDATE servers SET "+sqltext.Join(sets, ", ")+" WHERE id = $1", args...)
	return err
}

// UpdateSettings is $server->settings->update([...]).
func (e *Env) UpdateSettings(ctx context.Context, s *Server, columns *apiwrite.Map) error {
	err := e.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		settings, err := models.Load[models.ServerSetting](u.Ctx, "id=$1", s.Settings.ID)
		if err != nil || settings == nil {
			return err
		}
		return models.Update(u.Ctx, settings, columns)
	})
	if err != nil {
		return err
	}
	for _, name := range columns.Keys() {
		switch value := columns.Get(name); name {
		case "is_reachable":
			s.Settings.Reachable = value.(bool)
		case "is_usable":
			s.Settings.Usable = value.(bool)
		case "ssh_host_key_pending":
			s.PendingHostKey = sql.NullString{String: apiwrite.String(value), Valid: value != nil}
		}
	}
	return nil
}

// RememberVersion is rememberDockerVersion() for "docker" and rememberComposeVersion() for "compose". An empty
// version is stored as null.
func (e *Env) RememberVersion(ctx context.Context, s *Server, tool, version string) error {
	var value any
	if version = ParseVersion(version); version != "" {
		value = version
	}
	return e.UpdateSettings(ctx, s, apiwrite.M(tool+"_version", value, tool+"_version_checked_at", e.Now()))
}

// CountUnreachable is $server->increment('unreachable_count').
func (e *Env) CountUnreachable(ctx context.Context, server int64) (count int, err error) {
	err = e.DB.QueryRowContext(ctx, `UPDATE servers SET unreachable_count = unreachable_count + 1, updated_at = $2 WHERE id = $1 RETURNING unreachable_count`,
		server, e.stamp()).Scan(&count)
	return count, err
}
