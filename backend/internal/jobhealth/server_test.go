package jobhealth

import (
	"slices"
	"testing"
	"time"
)

var now = time.Date(2026, 9, 29, 12, 0, 0, 0, time.UTC)

func online() server { return server{id: 1, state: state{Reachable: true, Usable: true}} }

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

func TestRedirectKeepsTheClaimOfANewerHash(t *testing.T) {
	s := online()
	s.Proxy, s.ProxyStatus = "CADDY", "running"
	s.RedirectClaims = map[string]time.Time{"a": now, "b": now}
	s.observed.RedirectSaved = true
	if err := s.redirect(request{ClaimedHash: "b"}, now); err != nil || s.RedirectClaims["a"].IsZero() || len(s.RedirectClaims) != 1 {
		t.Fatal("finishing a previous job must leave the new claim intact")
	}
}
