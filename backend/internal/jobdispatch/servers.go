package jobdispatch

type flags struct {
	Paid           bool   `json:"stripe_invoice_paid"`
	Placeholder    bool   `json:"placeholder_ip"`
	Reachable      bool   `json:"is_reachable"`
	Usable         bool   `json:"is_usable"`
	Disabled       bool   `json:"force_disabled"`
	Timezone       string `json:"server_timezone"`
	Cleanup        string `json:"docker_cleanup_frequency"`
	DeleteVolumes  bool   `json:"delete_unused_volumes"`
	DeleteNetworks bool   `json:"delete_unused_networks"`
}

type server struct {
	id, team int64
	flags
}

func (s server) functional() bool     { return s.Reachable && s.Usable && !s.Disabled && !s.Placeholder }
func (s server) paid(cloud bool) bool { return !cloud || s.team == 0 || s.Paid }
