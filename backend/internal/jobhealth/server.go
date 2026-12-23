package jobhealth

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// These are the synthetic values PHP normally resolves from server relations.
type state struct {
	Provider        string               `json:"provider"`
	ProviderLinked  bool                 `json:"provider_linked"`
	ProviderStatus  string               `json:"provider_status"`
	RedirectChecked *time.Time           `json:"redirect_checked_at"`
	RedirectClaims  map[string]time.Time `json:"redirect_claims"`
	Reachable       bool                 `json:"is_reachable"`
	Usable          bool                 `json:"is_usable"`
	Placeholder     bool                 `json:"placeholder_ip"`
	Failures        int                  `json:"unreachable_count"`
	Notified        bool                 `json:"unreachable_notification_sent"`
	Enforce         bool                 `json:"enforce_host_key"`
	Docker          string               `json:"docker_version"`
	Compose         string               `json:"compose_version"`
	Swarm           bool                 `json:"swarm"`
	Worker          bool                 `json:"swarm_worker"`
	Build           bool                 `json:"build_server"`
	Sentinel        bool                 `json:"sentinel_enabled"`
	Drain           bool                 `json:"fluent_bit_enabled"`
	Proxy           string               `json:"proxy_type"`
	Stopped         bool                 `json:"proxy_force_stop"`
	Transition      bool                 `json:"proxy_transition"`
	ProxyStatus     string               `json:"proxy_status"`
	DiskThreshold   int                  `json:"disk_threshold"`
	DiskInterval    *int                 `json:"disk_interval_hours"`
	DiskSent        *time.Time           `json:"disk_sent_at"`
	Waiting         *time.Time           `json:"sentinel_waiting_since"`
	Updated         *time.Time           `json:"sentinel_updated_at"`
	PushInterval    int                  `json:"sentinel_push_interval_seconds"`
	LastRestart     *time.Time           `json:"stall_restart_at"`
}

// Only the outcomes of remote calls enter the worker. A missing recording
// differs from an observed failure or a successful empty container listing.
type observation struct {
	Provider       *providerResponse `json:"provider"`
	Attempts       []string          `json:"attempts"`
	Released       bool              `json:"released_to_other_instance"`
	DockerJSON     string            `json:"docker_json"`
	Compose        string            `json:"compose_output"`
	Disk           int               `json:"disk_usage"`
	Containers     map[string]string `json:"containers"`
	DrainOutdated  bool              `json:"drain_outdated"`
	ProxyStart     bool              `json:"proxy_should_start"`
	Started        bool              `json:"proxy_started"`
	OutdatedHash   string            `json:"outdated_redirect_hash"`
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

func (s *server) connection(_ request, _ time.Time) error {
	if s.Placeholder {
		return nil
	}
	if s.disabled {
		s.Reachable = false
		s.Usable = false
		return nil
	}
	ok := false
	for i := 0; i < 2; i++ {
		if len(s.observed.Attempts) <= i {
			return invalid
		}
		attempt := s.observed.Attempts[i]
		switch attempt {
		case "connected":
			ok = true
		case "failed":
			continue
		case "host_key_changed":
			s.emit("RecordHostKeyMismatch")
			if s.Enforce {
				s.Reachable = false
				s.Usable = false
				return nil
			}
		default:
			return invalid
		}
		break
	}
	if !ok {
		s.Failures++
		if s.Failures >= 2 {
			s.Reachable = false
			s.Usable = false
			if !s.Notified {
				s.emit("ServerReachabilityChanged")
			}
		}
		return nil
	}
	if s.id != 0 && s.observed.Released {
		s.transferred = true
		s.disabled = true
		s.Sentinel = false
		s.emit("ServerTransferred")
		return nil
	}
	if !s.Reachable || s.Notified {
		s.emit("ServerReachabilityChanged")
	}
	s.Reachable = true
	s.Failures = 0
	s.Usable = false
	if text := strings.TrimSpace(s.observed.DockerJSON); text != "" {
		var info struct{ Server struct{ Version *string } }
		if json.Unmarshal([]byte(text), &info) == nil && info.Server.Version != nil {
			s.Usable = true
			if v := version(*info.Server.Version); v != "" {
				s.Docker = v
			}
		}
		if v := version(s.observed.Compose); v != "" {
			s.Compose = v
		}
	}
	return nil
}

func (s *server) check(_ request, now time.Time) error {
	if !s.functional() {
		if !s.Reachable {
			s.emit("MarkResourcesAsExited")
		}
		return nil
	}
	containers := s.observed.Containers
	if s.Worker || s.Build || containers == nil {
		return nil
	}
	s.emit("GetContainersStatus")
	if s.Sentinel {
		s.emit("CheckAndStartSentinelJob")
	}
	if s.Drain && (containers["/coolify-log-drain"] != "running" || s.observed.DrainOutdated) {
		s.emit("StartLogDrain")
	}
	if s.Proxy == "" || s.Proxy == "NONE" || s.Stopped || s.Transition {
		return nil
	}
	name := "/coolify-proxy"
	if s.Swarm {
		name = "coolify-proxy_traefik"
	}
	status, ok := containers[name]
	if !ok {
		s.emit("CheckProxy")
		if s.observed.ProxyStart {
			s.emit("StartProxy")
			if s.observed.Started {
				s.emit("ContainerRestarted")
			}
		}
		return nil
	}
	s.ProxyStatus = status
	if status != "running" || (s.Proxy != "TRAEFIK" && s.Proxy != "CADDY") || (s.RedirectChecked != nil && now.Before(s.RedirectChecked.Add(time.Minute))) {
		return nil
	}
	s.RedirectChecked = &now
	for key, until := range s.RedirectClaims {
		if !now.Before(until) {
			delete(s.RedirectClaims, key)
		}
	}
	if hash := s.observed.OutdatedHash; hash != "" && !now.Before(s.RedirectClaims[hash]) {
		if s.RedirectClaims == nil {
			s.RedirectClaims = make(map[string]time.Time)
		}
		s.RedirectClaims[hash] = now.Add(10 * time.Minute)
		s.emit("RefreshDefaultRedirectJob")
	}
	return nil
}

func (s *server) storage(r request, now time.Time) error {
	if !s.functional() {
		return nil
	}
	pct, err := usage(r.Percentage, s.observed.Disk)
	if err != nil || pct < 0 || pct > 100 || s.DiskThreshold < 0 || s.DiskThreshold > 100 {
		return invalid
	}
	if pct == 0 {
		return nil
	}
	if pct > s.DiskThreshold {
		hours := 24
		if s.DiskInterval != nil {
			hours = max(1, *s.DiskInterval)
		}
		if s.DiskSent == nil || s.DiskSent.Before(now.Add(-time.Duration(hours)*time.Hour)) {
			s.emit("HighDiskUsage")
			s.DiskSent = &now
		}
	} else if pct <= s.DiskThreshold-5 {
		s.DiskSent = nil
	}
	return nil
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
