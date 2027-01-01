package clustermovedata

import (
	"context"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/nodenetwork"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/proxy"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/models"
)

// StartForward writes the forward file of the v4 proxy to the ingress Nodes of the cluster and
// records it. It logs why when it cannot.
func StartForward(ctx context.Context, s *apiwrite.Service, move *models.ClusterMove) error {
	if move == nil {
		return nil
	}
	fresh, err := moveByID(ctx, s, move.ID)
	if err != nil || fresh == nil {
		return err
	}
	server, err := sourceServer(ctx, s, fresh)
	if err != nil {
		return err
	}
	cluster, err := clusterOf(ctx, s, fresh)
	if err != nil || server == nil || cluster == nil {
		return err
	}
	state, err := serverstate.Load(readCtx(s, ctx), s.DB, server.ID)
	if err != nil {
		if errors.Is(err, remote.ErrServerNotFound) {
			return nil
		}
		return err
	}
	reason := refusal(cluster, server, state.ProxyType())
	routes, err := routesForMove(ctx, s, fresh)
	if err != nil {
		return err
	}
	nodes, err := ingressAddresses(ctx, s, cluster.ID)
	if err != nil {
		return err
	}
	if reason == "" && len(routes) == 0 {
		reason = "the cluster resource has no domains."
	}
	if reason == "" && len(nodes) == 0 {
		reason = "the cluster has no ingress server with a public IP address."
	}
	if reason != "" {
		now := nowOf(s).UTC()
		return updateMove(ctx, s, fresh.ID, apiwrite.M("forward_started_at", phptime.DateTime(now), "forward_ended_at", phptime.DateTime(now)),
			"No forward from the v4 proxy: "+reason+" Clients reach the cluster when DNS points to it.")
	}
	isCaddy := state.ProxyType() == proxy.Caddy
	file := forwardFile(fresh, state.ProxyType())
	contents := traefikConfig(fresh, routes, nodes)
	if isCaddy {
		contents = caddyConfig(routes, nodes)
	}
	if err := writeForward(ctx, s, state, file, contents); err != nil {
		return err
	}
	if isCaddy {
		if err := reloadForwardCaddy(ctx, s, state); err != nil {
			_, _ = s.Remote.Run(ctx, state.Server, []string{"rm -f " + remote.Quote(file)}, remote.Opts{IgnoreErrors: true})
			return err
		}
	}
	now := nowOf(s).UTC()
	line := "The v4 proxy forwards " + strings.Join(uniqueHosts(routes), ", ") + " to the ingress servers of the cluster until DNS points only to them."
	if err := updateMove(ctx, s, fresh.ID, apiwrite.M("forward_started_at", phptime.DateTime(now), "forward_ended_at", nil), line); err != nil {
		return err
	}
	_ = queueNetwork(ctx, s, cluster.ID)
	return nil
}

// EndForward removes the forward file of the v4 proxy and records its end with the reason.
func EndForward(ctx context.Context, s *apiwrite.Service, move *models.ClusterMove, reason string) error {
	if move == nil {
		return nil
	}
	fresh, err := moveByID(ctx, s, move.ID)
	if err != nil || fresh == nil {
		return err
	}
	if fresh.ForwardStartedAt == nil || fresh.ForwardEndedAt != nil {
		return nil
	}
	server, err := sourceServer(ctx, s, fresh)
	if err != nil {
		return err
	}
	if server != nil && !server.IsTransferredAway() {
		state, err := serverstate.Load(readCtx(s, ctx), s.DB, server.ID)
		if err != nil {
			if !errors.Is(err, remote.ErrServerNotFound) {
				return err
			}
		} else {
			file := forwardFile(fresh, state.ProxyType())
			if _, err := s.Remote.Run(ctx, state.Server, []string{"rm -f " + remote.Quote(file)}, remote.Opts{}); err != nil {
				return err
			}
			if state.ProxyType() == proxy.Caddy {
				if err := reloadForwardCaddy(ctx, s, state); err != nil {
					return err
				}
			}
		}
	}
	now := nowOf(s).UTC()
	if err := updateMove(ctx, s, fresh.ID, apiwrite.M("forward_ended_at", phptime.DateTime(now)),
		"The v4 proxy no longer forwards the domains: "+reason); err != nil {
		return err
	}
	if fresh.NodeClusterID != nil {
		_ = queueNetwork(ctx, s, *fresh.NodeClusterID)
	}
	return nil
}

// CheckForwards starts the forward of completed moves that have none, and ends each forward whose
// move went back, whose v4 resource is gone, or whose domains resolve only to ingress Nodes.
func CheckForwards(ctx context.Context, s *apiwrite.Service) error {
	ctx = readCtx(s, ctx)
	moves, err := models.List[models.ClusterMove](ctx, "id",
		"(status='completed' AND forward_started_at IS NULL) OR (forward_started_at IS NOT NULL AND forward_ended_at IS NULL)")
	if err != nil {
		return err
	}
	for _, move := range moves {
		if err := checkForward(ctx, s, move); err != nil {
			_ = appendLog(ctx, s, move.ID, "The forward from the v4 proxy could not be updated: "+safeError(err))
		}
	}
	return nil
}

func checkForward(ctx context.Context, s *apiwrite.Service, move *models.ClusterMove) error {
	resourceExists, err := sourceExists(ctx, s, move)
	if err != nil {
		return err
	}
	if move.ForwardStartedAt == nil || move.ForwardEndedAt != nil {
		if resourceExists {
			return StartForward(ctx, s, move)
		}
		return nil
	}
	reason := ""
	switch {
	case move.Status != "completed":
		reason = "the move is no longer active."
	case !resourceExists:
		reason = "the v4 resource was deleted."
	default:
		reason, err = DNSMovedReason(ctx, s, move)
		if err != nil {
			return err
		}
	}
	if reason != "" {
		return EndForward(ctx, s, move, reason)
	}
	return nil
}

// ForwardedHosts lists the domains that the proxy of a v4 server forwards to a cluster now.
func ForwardedHosts(ctx context.Context, s *apiwrite.Service, serverID int64) ([]string, error) {
	ctx = readCtx(s, ctx)
	server, err := models.First[models.Server](ctx, "", "id=$1", serverID)
	if err != nil || server == nil {
		return []string{}, err
	}
	moves, err := models.List[models.ClusterMove](ctx, "id",
		"team_id=$1 AND forward_started_at IS NOT NULL AND forward_ended_at IS NULL", server.TeamID)
	if err != nil {
		return nil, err
	}
	hosts := []string{}
	seen := map[string]bool{}
	for _, move := range moves {
		source, err := sourceServer(ctx, s, move)
		if err != nil {
			return nil, err
		}
		if source == nil || source.ID != serverID {
			continue
		}
		routes, err := routesForMove(ctx, s, move)
		if err != nil {
			return nil, err
		}
		for _, host := range uniqueHosts(routes) {
			if !seen[host] {
				seen[host] = true
				hosts = append(hosts, host)
			}
		}
	}
	return hosts, nil
}

// DNSMovedReason gives the reason when every domain of the move resolves only to ingress Nodes at
// least MinimumHours after the move. It returns "" while a client can still reach the v4 server.
func DNSMovedReason(ctx context.Context, s *apiwrite.Service, move *models.ClusterMove) (string, error) {
	if move == nil {
		return "", nil
	}
	if move.CompletedAt == nil || move.CompletedAt.After(nowOf(s).Add(-MinimumHours*time.Hour)) {
		return "", nil
	}
	cluster, err := clusterOf(ctx, s, move)
	if err != nil {
		return "", err
	}
	routes, err := routesForMove(ctx, s, move)
	if err != nil {
		return "", err
	}
	hosts := uniqueHosts(routes)
	if cluster == nil || len(hosts) == 0 {
		return "the cluster resource has no domains.", nil
	}
	ingress, err := ingressAddresses(ctx, s, cluster.ID)
	if err != nil {
		return "", err
	}
	resolvers, err := customResolvers(ctx, s)
	if err != nil {
		return "", err
	}
	for _, host := range hosts {
		if !resolvesOnlyTo(ctx, resolvers, host, ingress) {
			return "", nil
		}
	}
	return "every domain resolves only to the ingress servers of the cluster.", nil
}

// TrustedAddresses are the public addresses of the v4 servers that forward to the cluster, for the
// trusted proxies of the ingress Caddy.
func TrustedAddresses(ctx context.Context, s *apiwrite.Service, clusterID int64) ([]string, error) {
	ctx = readCtx(s, ctx)
	moves, err := models.List[models.ClusterMove](ctx, "id",
		"node_cluster_id=$1 AND forward_started_at IS NOT NULL AND forward_ended_at IS NULL", clusterID)
	if err != nil {
		return nil, err
	}
	addresses := []string{}
	for _, move := range moves {
		server, err := sourceServer(ctx, s, move)
		if err != nil {
			return nil, err
		}
		if server == nil {
			continue
		}
		address, ok := normalizedIP(server.IP)
		if ok && !contains(addresses, address) {
			addresses = append(addresses, address)
		}
	}
	sort.Strings(addresses)
	return addresses, nil
}

// Routes are the domains of the cluster resource of a move.
func Routes(ctx context.Context, s *apiwrite.Service, move *models.ClusterMove) ([]Route, error) {
	if move == nil {
		return []Route{}, nil
	}
	return routesForMove(ctx, s, move)
}

func routesForMove(ctx context.Context, s *apiwrite.Service, move *models.ClusterMove) ([]Route, error) {
	workloads, err := workloadsOf(ctx, s, move)
	if err != nil {
		return nil, err
	}
	return routesOfWorkloads(workloads), nil
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func queueNetwork(ctx context.Context, s *apiwrite.Service, clusterID int64) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		_, err := nodenetwork.Queue(u, clusterID)
		return err
	})
}

func writeForward(ctx context.Context, s *apiwrite.Service, state *serverstate.Server, file, contents string) error {
	commands := []string{
		"mkdir -p " + remote.Quote(path.Dir(file)),
		"echo '" + phpvalue.Base64(contents) + "' | base64 -d | tee " + remote.Quote(file) + " > /dev/null",
	}
	_, err := s.Remote.Run(ctx, state.Server, commands, remote.Opts{})
	return err
}

func reloadForwardCaddy(ctx context.Context, s *apiwrite.Service, state *serverstate.Server) error {
	status, err := proxy.ContainerStatus(ctx, s.Remote, state, "coolify-proxy")
	if err != nil {
		return nil // As getContainerStatus(): an unreachable or stopped proxy reads the file when it starts.
	}
	if status != "running" {
		return nil
	}
	if _, err := s.Remote.Run(ctx, state.Server, []string{"docker exec coolify-proxy caddy reload --config /config/caddy/Caddyfile.autosave"}, remote.Opts{}); err != nil {
		return fmt.Errorf("Caddy did not load the forward: %w", err)
	}
	return nil
}
