package jobhealth

import (
	"encoding/json"
	"slices"
	"testing"
	"time"
)

var now = time.Date(2026, 9, 29, 12, 0, 0, 0, time.UTC)

func online() server { return server{id: 1, state: state{Reachable: true, Usable: true}} }

func TestConnectionFlapsAndRecovery(t *testing.T) {
	s := online()
	s.observed.Attempts = []string{"failed", "failed"}
	if err := s.connection(request{}, now); err != nil || !s.functional() || s.Failures != 1 || len(s.effects) != 0 {
		t.Fatal("one failed check must leave the server online")
	}
	if err := s.connection(request{}, now); err != nil || s.Reachable || s.Usable || s.Failures != 2 || !slices.Equal(s.effects, []string{"ServerReachabilityChanged"}) {
		t.Fatal("second check must produce a reachability event")
	}
	s.Notified = true
	if err := s.connection(request{}, now); err != nil || s.Failures != 3 || len(s.effects) != 1 {
		t.Fatal("outage already reported")
	}
	s.observed = observation{Attempts: []string{"failed", "connected"}, DockerJSON: `{"Server":{"Version":"28.5.0-ce"}}`, Compose: "v2.39"}
	if err := s.connection(request{}, now); err != nil || !s.functional() || s.Failures != 0 || s.Docker != "28.5.0" || s.Compose != "2.39.0" || len(s.effects) != 2 {
		t.Fatal("successful retry must restore reachability and versions")
	}
	s.Notified = false
	s.observed.DockerJSON = `{"Client":{"Version":"28.5.0"}}`
	if err := s.connection(request{}, now); err != nil || !s.Reachable || s.Usable || s.Docker != "28.5.0" || len(s.effects) != 2 {
		t.Fatal("missing daemon must leave connectivity intact")
	}
}

func TestConnectionGuards(t *testing.T) {
	s := online()
	s.Placeholder = true
	if err := s.connection(request{}, now); err != nil || !s.Reachable {
		t.Fatal("placeholder must skip probing")
	}
	s.Placeholder = false
	if err := s.connection(request{}, now); err == nil || !s.Reachable || s.Failures != 0 {
		t.Fatal("missing recording is not an outage")
	}
	s.Enforce = true
	s.observed.Attempts = []string{"host_key_changed", "connected"}
	if err := s.connection(request{}, now); err != nil || s.Reachable || s.Usable || s.Failures != 0 || !slices.Equal(s.effects, []string{"RecordHostKeyMismatch"}) {
		t.Fatal("enforced host key mismatch must stop immediately")
	}
	s = online()
	s.observed = observation{Attempts: []string{"connected"}, Released: true}
	if err := s.connection(request{}, now); err != nil || !s.transferred || !s.disabled {
		t.Fatal("recorded release must stop management")
	}
}

func TestDiskAlertRecoveryAndExpiry(t *testing.T) {
	s := online()
	s.DiskThreshold = 80
	s.observed.Disk = 93
	for _, c := range []struct {
		input string
		delta time.Duration
		total int
	}{
		{"80", 0, 0}, {"null", 0, 1}, {"0", time.Minute, 1}, {"76", time.Hour, 1}, {"93", 24 * time.Hour, 1},
		{"93", 24*time.Hour + time.Second, 2}, {"75", 25 * time.Hour, 2}, {`"92"`, 26 * time.Hour, 3},
	} {
		if err := s.storage(request{Percentage: json.RawMessage(c.input)}, now.Add(c.delta)); err != nil || len(s.effects) != c.total {
			t.Fatalf("usage %s at %s: %v, captures %v", c.input, c.delta, err, s.effects)
		}
	}
}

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
