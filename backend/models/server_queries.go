package models

import (
	"context"

	"app/internal/apiwrite"
)

// SettingsOf is $server->settings, locked until the commit. It is nil when the row is missing.
func SettingsOf(ctx context.Context, server int64) (*ServerSetting, error) {
	return one[ServerSetting](ctx, "server_id=$1", " ORDER BY id LIMIT 1 FOR UPDATE", []any{server})
}

// ServerProxy is $server->proxy. Change the result and pass it to Update, because the map is a copy.
func ServerProxy(ctx context.Context, server *Server) (*apiwrite.Map, error) {
	value, err := Get(ctx, server, "proxy")
	if err != nil {
		return nil, err
	}
	return value.(*apiwrite.Map), nil
}

// ServerIP is $server->ip.
func ServerIP(ctx context.Context, server *Server) (string, error) {
	value, err := Get(ctx, server, "ip")
	return apiwrite.String(value), err
}

// IsTransferredAway is Server::isTransferredAway().
func (m *Server) IsTransferredAway() bool {
	metadata, _ := m.ServerMetadata.Decode().(*apiwrite.Map)
	transfer, _ := metadata.Get("transfer").(*apiwrite.Map)
	return transfer.Get("status") == "transferred"
}

// EffectiveRole is ServerSetting::effectiveServerRole(): deployment, build or both.
func (m *ServerSetting) EffectiveRole() string {
	switch {
	case m.ServerRole != nil:
		return *m.ServerRole
	case m.IsBuildServer:
		return "build"
	}
	return "both"
}

// IsSwarm is Server::isSwarm().
func (m *ServerSetting) IsSwarm() bool { return m.IsSwarmManager || m.IsSwarmWorker }
