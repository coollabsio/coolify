package dashboard

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/serverstate"
	"app/internal/teamresources"
	"app/internal/vulnerabilities"
	"app/internal/webauth"
	"app/internal/webshell"
)

// dashboardChecks are App\Services\Dashboard\CheckProviders for one request: the tabs of the dashboard pages, and what
// needs attention. Each part is read once.
type dashboardChecks struct {
	c             *webauth.Context
	acc           *webauth.Access
	all           []*teamresources.Resource
	fleet         []*fleetServer
	covered       []*backupRow
	updates       []*teamresources.Resource
	found         []finding
	items         [][]attention
	loadedServers bool
	loadedBackups bool
	loadedUpdates bool
	loadedFound   bool
}

func newChecks(c *webauth.Context) *dashboardChecks { return &dashboardChecks{c: c} }

func (d *dashboardChecks) access() (*webauth.Access, error) {
	if d.acc == nil {
		access, err := d.c.AccessTo(d.c.Team.ID)
		if err != nil {
			return nil, err
		}
		d.acc = access
	}
	return d.acc, nil
}

func (d *dashboardChecks) resources() ([]*teamresources.Resource, error) {
	if d.all == nil {
		access, err := d.access()
		if err != nil {
			return nil, err
		}
		if d.all, err = teamresources.List(d.c, d.c.Team.ID, access); err != nil {
			return nil, err
		}
		if d.all == nil {
			d.all = []*teamresources.Resource{}
		}
	}
	return d.all, nil
}

// servers are the servers of the team by name, also transferred ones.
func (d *dashboardChecks) servers() ([]*fleetServer, error) {
	if !d.loadedServers {
		servers, err := teamFleet(d.c)
		if err != nil {
			return nil, err
		}
		d.fleet, d.loadedServers = servers, true
	}
	return d.fleet, nil
}

func (d *dashboardChecks) backups() ([]*backupRow, error) {
	if !d.loadedBackups {
		resources, err := d.resources()
		if err != nil {
			return nil, err
		}
		if d.covered, err = teamBackups(d.c, resources); err != nil {
			return nil, err
		}
		d.loadedBackups = true
	}
	return d.covered, nil
}

// updateNow is TeamVulnerabilities::updateNowResourceModels().
func (d *dashboardChecks) updateNow() ([]*teamresources.Resource, error) {
	if d.loadedUpdates {
		return d.updates, nil
	}
	resources, err := d.resources()
	if err != nil {
		return nil, err
	}
	d.loadedUpdates = true
	var scanned bool
	if err := d.c.App.DB.QueryRowContext(d.c, `SELECT EXISTS(SELECT 1 FROM image_scans i JOIN servers s ON s.id=i.server_id WHERE s.team_id=$1 AND s.deleted_at IS NULL
 AND i.status='completed')`, d.c.Team.ID).Scan(&scanned); err != nil || !scanned {
		return nil, err
	}
	markers, err := vulnerabilities.Markers(d.c.R, d.c.App.DB, d.c.Team.ID, "")
	if err != nil {
		return nil, err
	}
	for _, r := range resources {
		if markers[r.UUID].Status == "update_now" {
			d.updates = append(d.updates, r)
		}
	}
	slices.SortStableFunc(d.updates, func(a, b *teamresources.Resource) int {
		return cmp.Or(slices.Index(teamresources.Tables, a.Table)-slices.Index(teamresources.Tables, b.Table), cmp.Compare(a.ID, b.ID))
	})
	return d.updates, nil
}

// attention is App\Services\Dashboard\AttentionItem.
type attention struct {
	key                             string
	urgency                         int
	badge, label, title             string
	subtitle, url, action, iconName string
	resource                        *teamresources.Resource
	logo                            bool // The resource has a logo.
}

// provider is one check, which is also a tab.
type provider struct {
	key, label string
	items      func() ([]attention, error)
}

func (d *dashboardChecks) providers() ([]provider, error) {
	access, err := d.access()
	if err != nil {
		return nil, err
	}
	var out []provider
	if access.WholeTeam() {
		out = append(out, provider{"usage", "Usage", d.usageItems})
		if d.c.Team.Admin() {
			out = append(out, provider{"security", "Security", d.securityItems})
		}
	}
	return append(out, provider{"vulnerabilities", "Vulnerabilities", d.vulnerabilityItems}, provider{"backups", "Backups", d.backupItems}), nil
}

// attention reads the items of each visible check once.
func (d *dashboardChecks) attention() ([]provider, [][]attention, error) {
	visible, err := d.providers()
	if err != nil {
		return nil, nil, err
	}
	if d.items == nil {
		for _, check := range visible {
			items, err := check.items()
			if err != nil {
				return nil, nil, err
			}
			d.items = append(d.items, items)
		}
	}
	return visible, d.items, nil
}

// tabs is DashboardTabs::for().
func (d *dashboardChecks) tabs() ([]inertia.Props, error) {
	tab := func(key, label, route string, count int) inertia.Props {
		return inertia.P("key", key, "label", label, "route", route, "href", d.c.Path(route), "count", count)
	}
	visible, items, err := d.attention()
	out := []inertia.Props{tab("overview", "Overview", "dashboard", 0)}
	for i, check := range visible {
		out = append(out, tab(check.key, check.label, check.key, len(items[i])))
	}
	return out, err
}

func badgeRank(badge string) int {
	if i := slices.Index([]string{"error", "warning"}, badge); i >= 0 {
		return i
	}
	return 2
}

// urgent is CheckProviders::urgent() as the dashboard shows it.
func (d *dashboardChecks) urgent(limit int) ([]inertia.Props, error) {
	_, groups, err := d.attention()
	if err != nil {
		return nil, err
	}
	upgrades, err := d.sentinelUpgrades()
	if err != nil {
		return nil, err
	}
	all := append(slices.Concat(groups...), upgrades...)
	slices.SortStableFunc(all, func(a, b attention) int {
		return cmp.Or(a.urgency-b.urgency, badgeRank(a.badge)-badgeRank(b.badge), phpvalue.CompareNatural(a.title, b.title))
	})
	all = all[:min(limit, len(all))]
	var resources []*teamresources.Resource
	for _, item := range all {
		if item.resource != nil {
			resources = append(resources, item.resource)
		}
	}
	images, err := teamresources.Logos(d.c, resources)
	if err != nil {
		return nil, err
	}
	out := []inertia.Props{}
	for _, item := range all {
		var resource, icon, subtitle, url any
		if item.resource != nil {
			resource = inertia.P("logo", nil, "icon", "database")
			if item.logo {
				resource = inertia.P("logo", images[item.resource.Key()], "icon", item.resource.Icon())
			}
		}
		if item.iconName != "" {
			icon = item.iconName
		}
		if phpvalue.Filled(item.subtitle) {
			subtitle = item.subtitle
		}
		if item.url != "" {
			url = item.url
		}
		out = append(out, inertia.P("key", item.key, "badgeType", item.badge, "badgeLabel", item.label, "title", item.title, "subtitle", subtitle,
			"url", url, "actionLabel", cmp.Or(item.action, "Open"), "icon", icon, "resource", resource))
	}
	return out, nil
}

func (d *dashboardChecks) vulnerabilityItems() ([]attention, error) {
	resources, err := d.updateNow()
	var out []attention
	for _, r := range resources {
		out = append(out, attention{key: "vulnerabilities-" + r.UUID, urgency: 1, badge: "error", label: "Update now", title: "An image needs a security update now",
			subtitle: r.Name, url: d.c.Path(r.Page("vulnerabilities"), r.Params()...), action: "View", resource: r, logo: true})
	}
	return out, err
}

func (d *dashboardChecks) backupItems() ([]attention, error) {
	rows, err := d.backups()
	var out []attention
	for _, row := range rows {
		if row.status > backupNotCovered {
			continue
		}
		item := attention{key: "backups-" + row.key, urgency: 2, badge: coverages[row.status].badge, label: coverages[row.status].label,
			title: coverages[row.status].attention, url: row.url, action: "Open", resource: row.resource, logo: row.logo}
		if row.status == backupFailing {
			item.urgency = 1
		}
		if row.status == backupNotCovered {
			item.action = "Add schedule"
		}
		server, last := "", ""
		if row.server != nil {
			server = row.server.name
		}
		if row.lastSuccess.Valid {
			last = "last backup " + phptime.Ago(row.lastSuccess.Time, d.c.App.Now())
		}
		item.subtitle = parents(" · ", row.name, row.typeLabel, server, last)
		out = append(out, item)
	}
	return out, err
}

// fleetServer is a server of the team with what the dashboard pages show.
type fleetServer struct {
	*serverstate.Server
	description      *string
	metrics, traffic bool
	outdatedTraefik  bool
	securityUpdates  bool // is_auto_security_updates_enabled
	scansImages      bool
	keyCheckOff      bool // is_ssh_host_key_check_disabled
	threshold        *int64
	patched          sql.NullTime
	patchError       *string
	patchResult      []byte
	hostFindings     []byte
	hostScanned      sql.NullTime
	kernel           string
}

func teamFleet(c *webauth.Context) ([]*fleetServer, error) {
	var ids []int64
	out := []*fleetServer{}
	err := webshell.Rows(c, `SELECT s.id,s.description,COALESCE(t.is_metrics_enabled,false),COALESCE(t.is_traffic_analytics_enabled,false),
 COALESCE(ltrim(s.detected_traefik_version,'v')<>'' AND ltrim(COALESCE(s.traefik_outdated_info->>'current',''),'v')=ltrim(s.detected_traefik_version,'v')
  AND s.traefik_outdated_info->>'type' IN ('patch_update','minor_upgrade'),false),
 COALESCE(t.is_auto_security_updates_enabled,false),COALESCE(t.is_image_scan_enabled,false),COALESCE(t.is_ssh_host_key_check_disabled,false),
 t.server_disk_usage_notification_threshold,t.patch_checked_at,t.patch_check_error,t.patch_check_result::text,h.findings::text,h.scanned_at,COALESCE(h.summary->>'running_kernel','')
 FROM servers s JOIN server_settings t ON t.server_id=s.id LEFT JOIN server_host_scans h ON h.server_id=s.id
 WHERE s.team_id=$1 AND s.deleted_at IS NULL ORDER BY s.name`, func(rows *sql.Rows) error {
		var id int64
		s := &fleetServer{}
		var patch, findings *string
		err := rows.Scan(&id, &s.description, &s.metrics, &s.traffic, &s.outdatedTraefik, &s.securityUpdates, &s.scansImages, &s.keyCheckOff, &s.threshold,
			&s.patched, &s.patchError, &patch, &findings, &s.hostScanned, &s.kernel)
		if patch != nil {
			s.patchResult = []byte(*patch)
		}
		if findings != nil {
			s.hostFindings = []byte(*findings)
		}
		ids, out = append(ids, id), append(out, s)
		return err
	}, c.Team.ID)
	if err != nil {
		return nil, err
	}
	for i, id := range ids {
		if out[i].Server, err = serverstate.Load(c, c.App.DB, id); err != nil {
			return nil, err
		}
		out[i].outdatedTraefik = out[i].outdatedTraefik && out[i].ProxyType() == "TRAEFIK"
	}
	return out, nil
}

// connection is ServerUsage::state().
type connection struct {
	label, kind string
	connected   bool
}

func (s *fleetServer) connection() connection {
	switch {
	case s.Settings.ForceDisabled:
		return connection{"Disabled", "error", false}
	case s.HasPlaceholderIP():
		return connection{"Not set up", "warning", false}
	case !s.Settings.Reachable:
		return connection{"Unreachable", "error", false}
	case !s.Settings.Usable:
		return connection{"Not ready", "warning", false}
	}
	return connection{"Reachable", "success", true}
}

func (s *fleetServer) diskThreshold() int64 {
	if s.threshold == nil {
		return 80
	}
	return *s.threshold
}

// usage is a value that Sentinel reported, with its time.
type usage struct {
	values *apiwrite.Map
	at     time.Time
}

// get is a number of the value, or nil.
func (u *usage) get(name string) any {
	if u == nil {
		return nil
	}
	return u.values.Get(name)
}

func (u *usage) number(name string) (float64, bool) {
	value := u.get(name)
	return apiwrite.Float(value), value != nil
}

// storedUsage reads a value of ServerUsage: "disk", "summary" or "host".
func storedUsage(ctx context.Context, env *serverstate.Env, server int64, kind string) (*usage, error) {
	text, found, err := env.Cache.Get(ctx, "server-usage-"+kind+":"+strconv.FormatInt(server, 10))
	if err != nil || !found {
		return nil, err
	}
	decoded, err := apiwrite.Decode([]byte(text))
	stored, ok := decoded.(*apiwrite.Map)
	if err != nil || !ok || stored.Get("at") == nil {
		return nil, nil
	}
	out := &usage{values: stored, at: time.Unix(apiwrite.Int(stored.Get("at")), 0).UTC()}
	if kind == "disk" {
		if stored.Get("percent") == nil {
			return nil, nil
		}
		return out, nil
	}
	if out.values, ok = stored.Get("summary").(*apiwrite.Map); !ok {
		return nil, nil
	}
	return out, nil
}

// freshUsage is storedUsage() without values that are older than the time in which Sentinel must report again.
func (s *fleetServer) freshUsage(ctx context.Context, env *serverstate.Env, kind string) (*usage, error) {
	stored, err := storedUsage(ctx, env, s.ID, kind)
	if err != nil || stored == nil || stored.at.Before(env.Now().Add(-s.SentinelWait())) {
		return nil, err
	}
	return stored, nil
}

func percentText(value float64) string {
	return strconv.FormatFloat(math.Round(value), 'f', -1, 64) + "%"
}

// usageAttention is UsageCheck::serverItems(). disk is a percentage that was read now.
func (d *dashboardChecks) usageAttention(env *serverstate.Env, s *fleetServer, disk *float64, host *usage) ([]attention, error) {
	c, state := d.c, s.connection()
	item := func(kind, badge, label, title, subtitle, url, action string) attention {
		out := attention{key: "usage-" + kind + "-" + s.UUID, urgency: 1, badge: badge, label: label, title: title, subtitle: subtitle, url: url, action: action, iconName: "servers"}
		return out
	}
	if !state.connected {
		title := "Docker is not ready on the server"
		if state.label == "Unreachable" {
			title = "Coolify cannot connect to the server"
		} else if state.label != "Not ready" {
			return nil, nil
		}
		out := item("connection", state.kind, state.label, title, s.Name, c.Path("server.show", "server_uuid", s.UUID), "Open")
		if state.kind == "error" {
			out.urgency = 0
		}
		return []attention{out}, nil
	}
	var out []attention
	if disk == nil {
		stored, err := s.freshUsage(c, env, "disk")
		if err != nil {
			return nil, err
		}
		if percent, ok := stored.number("percent"); ok {
			disk = &percent
		}
	}
	if disk != nil && *disk >= float64(s.diskThreshold()) {
		badge := "warning"
		if *disk >= 95 {
			badge = "error"
		}
		out = append(out, item("disk", badge, "Disk full", "Disk is "+percentText(*disk)+" full",
			s.Name+" · alert at "+strconv.FormatInt(s.diskThreshold(), 10)+"%", c.Path("server.docker-cleanup", "server_uuid", s.UUID), "Clean up"))
	}
	if host == nil {
		var err error
		if host, err = s.freshUsage(c, env, "host"); err != nil {
			return nil, err
		}
	}
	for _, busy := range [][4]string{{"cpu", "cpu", "CPU busy", "CPU busy for the last hour"}, {"memory", "mem", "Memory full", "Memory almost full for the last hour"}} {
		average, ok := host.number(busy[1] + "Avg")
		if !ok || average < 90 {
			continue
		}
		subtitle := s.Name + " · avg " + percentText(average)
		if peak, ok := host.number(busy[1] + "Max"); ok {
			subtitle += " · peak " + percentText(peak)
		}
		out = append(out, item(busy[0], "warning", busy[2], busy[3], subtitle, c.Path("metrics")+"?server="+s.UUID, "Metrics"))
	}
	return out, nil
}

func (d *dashboardChecks) usageItems() ([]attention, error) {
	servers, err := d.servers()
	if err != nil {
		return nil, err
	}
	env, err := environmentOf(d.c)
	if err != nil {
		return nil, err
	}
	var out []attention
	for _, s := range servers {
		if s.IsTransferredAway() {
			continue
		}
		items, err := d.usageAttention(env, s, nil, nil)
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	return out, nil
}

// patches is ServerSetting::patchStatus().
type patches struct {
	updates, security int64
	reboot            bool
	failure           string
	checked           time.Time
}

func (s *fleetServer) patches() *patches {
	if !s.patched.Valid {
		return nil
	}
	var result struct {
		Total    any `json:"total_updates"`
		Security any `json:"security_updates"`
		Reboot   any `json:"reboot_required"`
	}
	_ = json.Unmarshal(s.patchResult, &result) // PHP reads a value that is not an object as no result.
	out := &patches{updates: apiwrite.Int(result.Total), security: apiwrite.Int(result.Security), reboot: result.Reboot == true, checked: s.patched.Time}
	if s.patchError != nil && phpvalue.Filled(*s.patchError) {
		out.failure = *s.patchError
	}
	return out
}

func (d *dashboardChecks) securityItems() ([]attention, error) {
	findings, err := d.security()
	var out []attention
	for _, f := range findings {
		if f.severity > severityHigh || strings.HasPrefix(f.key, updateNowKey) {
			continue
		}
		out = append(out, attention{key: "security-" + f.key, urgency: f.severity, badge: severities[f.severity].badge, label: severities[f.severity].label,
			title: f.title, subtitle: parents(" · ", f.subject, f.detail), url: f.actionURL, action: f.action, iconName: "shield-alert"})
	}
	return out, err
}
