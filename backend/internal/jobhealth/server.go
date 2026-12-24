package jobhealth

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// These are the synthetic values PHP normally resolves from server relations.
type state struct {
	Provider       string               `json:"provider"`
	ProviderLinked bool                 `json:"provider_linked"`
	ProviderStatus string               `json:"provider_status"`
	RedirectClaims map[string]time.Time `json:"redirect_claims"`
	Reachable      bool                 `json:"is_reachable"`
	Usable         bool                 `json:"is_usable"`
	Placeholder    bool                 `json:"placeholder_ip"`
	Sentinel       bool                 `json:"sentinel_enabled"`
	Proxy          string               `json:"proxy_type"`
	Stopped        bool                 `json:"proxy_force_stop"`
	Transition     bool                 `json:"proxy_transition"`
	ProxyStatus    string               `json:"proxy_status"`
	Waiting        *time.Time           `json:"sentinel_waiting_since"`
	Updated        *time.Time           `json:"sentinel_updated_at"`
	PushInterval   int                  `json:"sentinel_push_interval_seconds"`
	LastRestart    *time.Time           `json:"stall_restart_at"`
}

// Only the outcomes of remote calls enter the worker. A missing recording
// differs from an observed failure.
type observation struct {
	Provider       *providerResponse `json:"provider"`
	RedirectSaved  bool              `json:"redirect_saved"`
	SentinelStatus *string           `json:"sentinel_status"`
	RunningVersion string            `json:"sentinel_version"`
	LatestVersion  string            `json:"latest_sentinel_version"`
	PushProblem    bool              `json:"sentinel_push_error"`
}

func (s *server) emit(kinds ...string) { s.effects = append(s.effects, kinds...) }
func (s *server) functional() bool     { return s.Reachable && s.Usable && !s.disabled && !s.Placeholder }

var versionPattern = regexp.MustCompile(`[0-9]+\.[0-9]+(?:\.[0-9]+)?`)

func version(raw string) string {
	match := versionPattern.FindString(raw)
	if match == "" {
		return ""
	}
	parts := strings.Split(match, ".")
	if len(parts) == 2 {
		parts = append(parts, "0")
	}
	for i, v := range parts {
		n, err := strconv.Atoi(v)
		if err != nil {
			return ""
		}
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, ".")
}

func (s *server) redirect(r request, _ time.Time) error {
	if !s.functional() || s.ProxyStatus != "running" || s.Stopped || s.Transition || (s.Proxy != "TRAEFIK" && s.Proxy != "CADDY") {
		return nil
	}
	if !s.observed.RedirectSaved {
		return invalid
	}
	s.emit("SetupDefaultRedirect")
	delete(s.RedirectClaims, r.ClaimedHash)
	return nil
}

// Recorded Sentinel releases use numeric major.minor.patch tags.
func older(current, latest string) bool {
	a, b := version(current), version(latest)
	if a == "" || b == "" {
		return false
	}
	target := strings.Split(b, ".")
	for i, v := range strings.Split(a, ".") {
		x, _ := strconv.Atoi(v)
		y, _ := strconv.Atoi(target[i])
		if x != y {
			return x < y
		}
	}
	return false
}

func (s *server) sentinel(_ request, now time.Time) error {
	if !s.Sentinel || !s.functional() {
		return nil
	}
	status := s.observed.SentinelStatus
	if status == nil {
		return invalid
	}
	if !strings.HasPrefix(*status, "running") {
		s.emit("StartSentinel")
		return nil
	}
	if strings.Contains(*status, "(unhealthy)") {
		s.emit("SentinelUnhealthy", "StartSentinel")
		return nil
	}
	if s.observed.PushProblem {
		s.emit("SentinelPushProblem")
	}
	if older(s.observed.RunningVersion, s.observed.LatestVersion) {
		s.emit("StartSentinel")
		return nil
	}
	last := s.Waiting
	if last == nil {
		last = s.Updated
	}
	stalled := last == nil || last.Before(now.Add(-time.Duration(max(600, s.PushInterval*3))*time.Second))
	if stalled && (s.LastRestart == nil || !now.Before(s.LastRestart.Add(time.Hour))) {
		s.emit("StartSentinel")
		s.LastRestart = &now
	}
	return nil
}

// AssignedIP records whether the provider resolved a usable address.
// The worker never needs an IP, credential or provider URL.
type providerResponse struct {
	Name       string `json:"name"`
	Code       int    `json:"code"`
	Status     string `json:"status"`
	State      string `json:"state"`
	Power      string `json:"power_status"`
	AssignedIP bool   `json:"assigned_ip"`
	Empty      bool   `json:"empty"`
}

func (s *server) cloud(_ request, _ time.Time) error {
	if !s.ProviderLinked {
		return nil
	}
	switch s.Provider {
	case "hetzner", "vultr", "digitalocean", "hostinger":
	default:
		return nil
	}
	res := s.observed.Provider
	if res == nil || res.Name != s.Provider {
		return invalid
	}
	if res.Code == 404 && (s.Provider == "vultr" || s.Provider == "digitalocean") {
		s.ProviderStatus = "deleted"
		return nil
	}
	if res.Code < 200 || res.Code >= 300 || (res.Empty && (s.Provider == "digitalocean" || s.Provider == "hostinger")) {
		return nil
	}
	s.ProviderStatus = res.Status
	if s.Provider == "hostinger" {
		s.ProviderStatus = res.State
	} else if s.Provider == "vultr" && res.Power == "stopped" {
		s.ProviderStatus = "stopped"
	}
	if s.Placeholder && res.AssignedIP {
		s.Placeholder = false
		s.emit("ForgetSshHostKey")
	}
	return nil
}
