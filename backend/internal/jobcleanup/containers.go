package jobcleanup

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Containers represent the running inventory on each synthetic server.
type Container struct {
	Labels   string    `json:"labels"`
	ServerID int64     `json:"server_id"`
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Image    string    `json:"image"`
	Rclone   bool      `json:"rclone_label"`
	Created  time.Time `json:"created_at"`
}
type Transfer struct {
	UUID   string `json:"uuid"`
	Kind   string `json:"kind"`
	Status string `json:"status"`
}

var helperImage = regexp.MustCompile(`(^|/)coollabsio/coolify-helper(:|@)`)
var transferOwner = regexp.MustCompile(`^(backup-of|volume-backup|volume-upload|s3-restore|backup-decompress)-(.+)$`)

func cleanupContainers(s *State, r request) error {
	if r.ServerID == nil {
		return errFixture
	}
	finished := map[string]bool{}
	for _, d := range s.Deployments {
		finished[d.UUID] = d.Status != "" && d.Status != "in_progress" && d.Status != "queued"
	}
	active := map[string]bool{}
	for _, t := range s.Transfers {
		if t.UUID == "" {
			continue
		}
		switch t.Kind {
		case "database_backup", "volume_backup":
			if t.Status == "running" {
				active[t.UUID] = true
			}
		case "database_import":
			if t.Status == "queued" || t.Status == "in_progress" {
				active[t.UUID] = true
			}
		}
	}
	s.Containers = slices.DeleteFunc(s.Containers, func(c Container) bool {
		if c.ServerID != *r.ServerID || strings.TrimSpace(c.ID) == "" {
			return false
		}
		if helperImage.MatchString(c.Image) && strings.TrimSpace(c.Name) != "" {
			if finished[c.Name] {
				return true
			}
			if owner, ok := strings.CutPrefix(c.Name, "backup-of-"); ok && !active[owner] {
				return true
			}
		}
		if !c.Rclone || c.Created.IsZero() || c.Created.After(r.Now.Add(-15*time.Minute)) {
			return false
		}
		match := transferOwner.FindStringSubmatch(c.Name)
		return match == nil || !active[match[2]]
	})
	return nil
}

// Applications lists each primary and additional destination on this server.
// Each value includes soft-deleted previews, whose removal belongs to PHP.
type PreviewServer struct {
	ID           int64              `json:"id"`
	IP           string             `json:"ip"`
	Reachable    bool               `json:"is_reachable"`
	Usable       bool               `json:"is_usable"`
	Disabled     bool               `json:"force_disabled"`
	Paid         bool               `json:"stripe_invoice_paid"`
	Applications map[string][]int64 `json:"applications"`
}

var prLabel = regexp.MustCompile(`(?:^|,)coolify\.pullRequestId=([0-9]+)`)

func cleanupPreviews(s *State, _ request) error {
	owners := map[int64]map[string][]int64{}
	for _, server := range s.PreviewServers {
		if !server.Reachable || !server.Usable || server.Disabled || (s.Cloud && !server.Paid) {
			continue
		}
		switch strings.TrimSpace(server.IP) {
		case "", "1.2.3.4", "0.0.0.0", "::":
			continue
		}
		owners[server.ID] = server.Applications
	}
	s.Containers = slices.DeleteFunc(s.Containers, func(c Container) bool {
		if strings.TrimSpace(c.Name) == "" || owners[c.ServerID] == nil {
			return false
		}
		ids := prLabel.FindAllStringSubmatch(c.Labels, -1)
		if len(ids) == 0 {
			return false
		}
		labels := map[string]string{}
		for field := range strings.SplitSeq(c.Labels, ",") {
			if key, value, ok := strings.Cut(field, "="); ok {
				labels[key] = value
			}
		}
		uuid := labels["coolify.applicationUuid"]
		if strings.TrimSpace(uuid) == "" {
			// A legacy ID is a marker only. IDs change during server transfers.
			if _, ok := labels["coolify.applicationId"]; !ok {
				return false
			}
			if project, ok := labels["com.docker.compose.project"]; ok {
				uuid = project
			} else {
				uuid = labels["com.docker.stack.namespace"]
			}
		}
		previews, ok := owners[c.ServerID][uuid]
		if !ok || uuid == "" {
			return false
		}
		for _, id := range ids {
			n, err := strconv.ParseInt(id[1], 10, 64)
			if err == nil && n > 0 && !slices.Contains(previews, n) {
				return true
			}
		}
		return false
	})
	return nil
}
