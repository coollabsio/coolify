package jobhealth

import (
	"slices"
	"testing"
	"time"
)

var now = time.Date(2026, 9, 29, 12, 0, 0, 0, time.UTC)

func online() server { return server{id: 1, state: state{Reachable: true, Usable: true}} }

func TestServerCheckPreservesProbeState(t *testing.T) {
	s := online()
	s.Proxy = "TRAEFIK"
	s.Sentinel = true
	s.Drain = true
	s.observed = observation{Containers: map[string]string{}, ProxyStart: true, Started: true}
	if err := s.check(request{}, now); err != nil || !slices.Equal(s.effects, []string{"GetContainersStatus", "CheckAndStartSentinelJob", "StartLogDrain", "CheckProxy", "StartProxy", "ContainerRestarted"}) {
		t.Fatalf("missing proxy: %v", s.effects)
	}
	s.effects = nil
	s.Transition = true
	s.observed.Containers["/coolify-log-drain"] = "running"
	if err := s.check(request{}, now); err != nil || !slices.Equal(s.effects, []string{"GetContainersStatus", "CheckAndStartSentinelJob"}) {
		t.Fatal("a proxy transition must suppress proxy actions")
	}
	s.effects = nil
	s.Usable = false
	if err := s.check(request{}, now); err != nil || len(s.effects) != 0 {
		t.Fatal("Docker failure must not mark resources exited")
	}
	s.Reachable = false
	if err := s.check(request{}, now); err != nil || !slices.Equal(s.effects, []string{"MarkResourcesAsExited"}) {
		t.Fatal("unreachable must mark resources exited")
	}
}

func TestSentinelStallCooldownAndRestart(t *testing.T) {
	s := online()
	s.Sentinel = true
	if err := s.sentinel(request{}, now); err == nil || len(s.effects) != 0 {
		t.Fatal("transport failure cannot cause restart")
	}
	status := "running (healthy)"
	s.observed.SentinelStatus = &status
	s.Waiting = &now
	for _, c := range []struct {
		delta time.Duration
		total int
	}{
		{600 * time.Second, 0}, {601 * time.Second, 1}, {time.Hour, 1}, {time.Hour + 601*time.Second, 2},
	} {
		if err := s.sentinel(request{}, now.Add(c.delta)); err != nil || len(s.effects) != c.total {
			t.Fatalf("stall cooldown at %s: %v", c.delta, s.effects)
		}
	}
	s.observed.RunningVersion = "0.9.9"
	s.observed.LatestVersion = "0.10.0"
	s.observed.PushProblem = true
	s.effects = nil
	if err := s.sentinel(request{}, now.Add(2*time.Hour)); err != nil || !slices.Equal(s.effects, []string{"SentinelPushProblem", "StartSentinel"}) {
		t.Fatal("upgrade must bypass stall cooldown")
	}
}

func TestProviderDeletionRequiresSupportedProviderAndNotFound(t *testing.T) {
	for _, tc := range []struct {
		name string
		code int
		want string
	}{
		{"vultr", 404, "deleted"}, {"digitalocean", 404, "deleted"}, {"hetzner", 404, "active"}, {"hostinger", 200, "starting"}, {"digitalocean", 500, "active"},
	} {
		s := online()
		s.Provider, s.ProviderLinked, s.ProviderStatus = tc.name, true, "active"
		s.observed.Provider = &providerResponse{Name: tc.name, Code: tc.code, State: "starting"}
		if err := s.cloud(request{}, now); err != nil || s.ProviderStatus != tc.want || !s.Reachable || len(s.effects) != 0 {
			t.Fatalf("provider %s code %d gave %s: %v", tc.name, tc.code, s.ProviderStatus, err)
		}
	}
}

func TestRedirectClaimExpiresPerHash(t *testing.T) {
	s := online()
	s.Proxy = "CADDY"
	s.observed.Containers = map[string]string{"/coolify-proxy": "running"}
	for _, tc := range []struct {
		seconds int
		hash    string
		refresh bool
	}{
		{0, "a", true}, {30, "b", false}, {60, "b", true}, {540, "a", false}, {600, "a", true},
	} {
		s.effects = nil
		s.observed.OutdatedHash = tc.hash
		if err := s.check(request{}, now.Add(time.Duration(tc.seconds)*time.Second)); err != nil || slices.Contains(s.effects, "RefreshDefaultRedirectJob") != tc.refresh {
			t.Fatalf("hash %q at %ds: %v, %v", tc.hash, tc.seconds, s.effects, err)
		}
	}
	s.observed.RedirectSaved = true
	if err := s.redirect(request{ClaimedHash: "b"}, now); err != nil || s.RedirectClaims["a"].IsZero() || len(s.RedirectClaims) != 1 {
		t.Fatal("finishing a previous job must leave the new claim intact")
	}
}
