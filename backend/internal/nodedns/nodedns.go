package nodedns

import (
	"errors"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/handoff"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/models"
)

const (
	jobClass      = `App\Jobs\SyncNodeClusterDnsRecordsJob`
	noZoneMessage = "No connected DNS provider of the team manages this domain."
)

var (
	digits    = regexp.MustCompile(`^[0-9]+$`)
	hostLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

// state shares the zone cache of a dns.Manager across the calls of one operation.
type state struct {
	u *apiwrite.Unit
	m *dns.Manager
}

func newState(u *apiwrite.Unit) *state { return &state{u: u, m: dns.New(u)} }

func workloadClass() string { return apiwrite.ModelOf("node_workload").Class }

func queueCluster(u *apiwrite.Unit, cluster int64) {
	u.Dispatch(handoff.Job{Class: jobClass, Args: handoff.Args{"clusterId": cluster}})
}

// hostnames are NodeWorkload::dnsHostnames(): the domains and the sources of the www redirect.
func hostnames(workload *models.NodeWorkload) []string {
	hosts := []string{}
	if workload.Domains != nil {
		switch values := workload.Domains.Decode().(type) {
		case []any:
			for _, value := range values {
				if text, ok := value.(string); ok && text != "" {
					hosts = append(hosts, phpvalue.ASCIILower(strings.TrimRight(text, ".")))
				}
			}
		case []string:
			for _, text := range values {
				if text != "" {
					hosts = append(hosts, phpvalue.ASCIILower(strings.TrimRight(text, ".")))
				}
			}
		}
	}
	hosts = slices.Compact(hosts) // Domains are unique in the database; keep the order.
	for _, host := range slices.Clone(hosts) {
		isWww := strings.HasPrefix(host, "www.")
		from := ""
		switch {
		case workload.WwwRedirect == "www" && isWww:
			from = strings.TrimPrefix(host, "www.")
		case workload.WwwRedirect == "non-www" && !isWww:
			from = "www." + host
		}
		if from != "" && !slices.Contains(hosts, from) && validHost(from) {
			hosts = append(hosts, from)
		}
	}
	out := make([]string, 0, len(hosts))
	seen := map[string]bool{}
	for _, host := range hosts {
		if !seen[host] {
			seen[host] = true
			out = append(out, host)
		}
	}
	return out
}

func validHost(host string) bool {
	if host == "" || len(host) > 253 || !strings.Contains(host, ".") {
		return false
	}
	if _, ok := outbound.ParseIP(host); ok {
		return false
	}
	labels := strings.Split(host, ".")
	if digits.MatchString(labels[len(labels)-1]) {
		return false
	}
	for _, label := range labels {
		if !hostLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func (s *state) clusterOf(workload *models.NodeWorkload) (*models.NodeCluster, error) {
	rows, err := models.Select[int64](s.u.Ctx, `SELECT n.node_cluster_id FROM node_workload_nodes p JOIN nodes n ON n.id=p.node_id
 WHERE p.node_workload_id=$1 AND n.node_cluster_id IS NOT NULL ORDER BY p.id LIMIT 1`, workload.ID)
	if err != nil {
		return nil, err
	}
	var clusterID *int64
	if len(rows) > 0 {
		clusterID = rows[0]
	}
	if clusterID == nil {
		rows, err = models.Select[int64](s.u.Ctx, `SELECT s.node_cluster_id FROM node_workloads w JOIN node_stacks s ON s.id=w.node_stack_id
 WHERE w.id=$1 AND s.node_cluster_id IS NOT NULL LIMIT 1`, workload.ID)
		if err != nil {
			return nil, err
		}
		if len(rows) > 0 {
			clusterID = rows[0]
		}
	}
	if clusterID == nil {
		return nil, nil
	}
	return models.First[models.NodeCluster](s.u.Ctx, "", "id=$1", *clusterID)
}

func (s *state) resolveNodeIP(raw string) string {
	configured := phpvalue.Trim(raw)
	if configured == "" {
		return ""
	}
	candidate := strings.Trim(configured, "[]")
	if _, ok := outbound.ParseIP(candidate); ok {
		return candidate
	}
	key := "server-ip-resolve:" + strings.ToLower(candidate)
	if cached, found := cacheGetString(s.u, key); found {
		if _, ok := outbound.ParseIP(cached); ok {
			return cached
		}
	}
	resolved := ""
	if addresses, err := net.DefaultResolver.LookupNetIP(s.u.Ctx, "ip4", candidate); err == nil && len(addresses) > 0 {
		resolved = addresses[0].Unmap().String()
	}
	if resolved == "" {
		if addresses, err := net.DefaultResolver.LookupNetIP(s.u.Ctx, "ip6", candidate); err == nil && len(addresses) > 0 {
			resolved = addresses[0].Unmap().String()
		}
	}
	if resolved != "" {
		cachePutString(s.u, key, resolved, 60*time.Second)
	}
	return resolved
}

// nodePublicAddresses is ServerDnsAddresses::forNode($node)->publicAddresses().
func (s *state) nodePublicAddresses(node *models.Node) []string {
	address := s.resolveNodeIP(node.IP)
	if address == "" {
		return nil
	}
	if _, ok := outbound.ParseIP(address); !ok || !dns.IsPublic(address) {
		return nil
	}
	return []string{address}
}

func appendUnique(list []string, more ...string) []string {
	for _, value := range more {
		if !slices.Contains(list, value) {
			list = append(list, value)
		}
	}
	return list
}

// clusterIngressAddresses is NodeWorkloadDnsRecords::clusterIngressAddresses().
func (s *state) clusterIngressAddresses(cluster *models.NodeCluster, teamID int64, failover bool) ([]string, error) {
	nodes, err := models.List[models.Node](s.u.Ctx, "id", "node_cluster_id=$1 AND team_id=$2 AND is_ingress", cluster.ID, teamID)
	if err != nil {
		return []string{}, err
	}
	all, online := []string{}, []string{}
	for _, node := range nodes {
		addresses := s.nodePublicAddresses(node)
		all = appendUnique(all, addresses...)
		if failover && !isOffline(s.u, node) {
			online = appendUnique(online, addresses...)
		}
	}
	if len(online) > 0 {
		return online, nil
	}
	return all, nil
}

func (s *state) ingressAddresses(workload *models.NodeWorkload, failover bool) ([]string, error) {
	cluster, err := s.clusterOf(workload)
	if err != nil || cluster == nil {
		return []string{}, err
	}
	return s.clusterIngressAddresses(cluster, workload.TeamID, failover)
}

func (s *state) records(workload *models.NodeWorkload) ([]*models.ManagedDnsRecord, error) {
	return models.List[models.ManagedDnsRecord](s.u.Ctx, "name,type,id", `team_id=$1 AND EXISTS(
 SELECT 1 FROM managed_dns_record_references f WHERE f.managed_dns_record_id=managed_dns_records.id AND f.resource_type=$2 AND f.resource_id=$3)`,
		workload.TeamID, workloadClass(), workload.ID)
}

func (s *state) zones(workload *models.NodeWorkload, hostname string) ([]*dns.Zone, error) {
	if strings.HasSuffix(hostname, ".sslip.io") {
		return nil, nil
	}
	return s.m.FindZones(workload.TeamID, hostname, "")
}

func (s *state) automaticZone(workload *models.NodeWorkload, hostname string) (*dns.Zone, error) {
	zones, err := s.zones(workload, hostname)
	if err != nil || len(zones) != 1 || !zones[0].Token.Automatic {
		return nil, err
	}
	return zones[0], nil
}

func containsAddress(addresses []string, content string) bool {
	return slices.ContainsFunc(addresses, func(address string) bool { return dns.SameAddress(address, content) })
}

func ensureReference(u *apiwrite.Unit, recordID, workloadID int64) error {
	exists, err := models.Exists[models.ManagedDnsRecordReference](u.Ctx,
		"managed_dns_record_id=$1 AND resource_type=$2 AND resource_id=$3", recordID, workloadClass(), workloadID)
	if err != nil || exists {
		return err
	}
	_, err = models.Create[models.ManagedDnsRecordReference](u.Ctx, apiwrite.M("managed_dns_record_id", recordID,
		"resource_type", workloadClass(), "resource_id", workloadID))
	return err
}

func deleteReference(u *apiwrite.Unit, recordID, workloadID int64) error {
	_, err := models.DeleteWhere[models.ManagedDnsRecordReference](u.Ctx,
		"managed_dns_record_id=$1 AND resource_type=$2 AND resource_id=$3", recordID, workloadClass(), workloadID)
	return err
}

func (s *state) auditSkipped(record *models.ManagedDnsRecord, reason, level string) error {
	var provider any
	token, err := models.First[models.IntegrationToken](s.u.Ctx, "", "id=$1", record.IntegrationTokenID)
	if err != nil {
		return err
	}
	if token != nil {
		provider = token.Provider
	}
	return s.u.Audit("system.dns_record.delete_skipped", apiwrite.M("team_id", record.TeamID, "hostname", record.Name,
		"provider", provider, "reason", reason), level)
}

func (s *state) conflictMessage(workload *models.NodeWorkload, zone *dns.Zone, hostname string, conflict *dns.Conflict) (string, error) {
	record, err := models.First[models.ManagedDnsRecord](s.u.Ctx, "", "dns_provider_zone_id=$1 AND provider_record_id=$2", zone.ID, conflict.RecordID)
	if err != nil {
		return "", err
	}
	if record != nil && record.Owned {
		used, err := models.Exists[models.ManagedDnsRecordReference](s.u.Ctx,
			"managed_dns_record_id=$1 AND resource_type=$2 AND resource_id=$3", record.ID, workloadClass(), workload.ID)
		if err != nil {
			return "", err
		}
		if used {
			// PHP creates another record next to the records of the same workload (roundRobin). dns.Change has no
			// round-robin flag in the Go port yet; see the report.
			return "Coolify could not create another DNS record for " + hostname + ".", nil
		}
	}
	return "A DNS record that Coolify did not create points " + hostname + " to " + conflict.Current +
		". Coolify does not change it. Delete it in Cloudflare, then create the records again.", nil
}

// ownedCreator is roundRobin of DnsRecordManager::createRecord() for the owners of the records. Package dns does not
// export it yet; the assertion below uses it as soon as the method exists.
type ownedCreator interface {
	CreateOwnedRecord(change dns.Change, keys []dns.Key) (*models.ManagedDnsRecord, error)
}

func (s *state) createRecord(workload *models.NodeWorkload, zone *dns.Zone, hostname, address string) (*models.ManagedDnsRecord, error) {
	proxied := false
	change := dns.Change{Zone: zone, Hostname: hostname, Content: address, Proxied: &proxied}
	if creator, ok := any(s.m).(ownedCreator); ok {
		key := dns.Key(workloadClass() + "|" + strconv.FormatInt(workload.ID, 10))
		return creator.CreateOwnedRecord(change, []dns.Key{key})
	}
	return s.m.Create(change)
}

func (s *state) createMissing(workload *models.NodeWorkload, hostname string, zone *dns.Zone, addresses []string) (*string, error) {
	if len(addresses) == 0 {
		message := NoIngressAddressMessage
		return &message, nil
	}
	records, err := s.records(workload)
	if err != nil {
		return nil, err
	}
	for _, address := range addresses {
		if slices.ContainsFunc(records, func(record *models.ManagedDnsRecord) bool {
			return dns.SameAddress(record.Content, address)
		}) {
			continue
		}
		record, err := s.createRecord(workload, zone, hostname, address)
		if err != nil {
			problem := ""
			var conflict *dns.Conflict
			switch {
			case errors.As(err, &conflict):
				if problem, err = s.conflictMessage(workload, zone, hostname, conflict); err != nil {
					return nil, err
				}
			case errors.Is(err, dns.ErrBusy):
				problem = dns.BusyMessage(hostname)
			default:
				problem = err.Error()
			}
			return &problem, nil
		}
		if err := ensureReference(s.u, record.ID, workload.ID); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

// otherWorkloadsUsing are the live cluster applications of any team that use the hostname, except the given workload.
func (s *state) otherWorkloadsUsing(hostname string, except int64) ([]*models.NodeWorkload, error) {
	pattern := "%" + strings.TrimPrefix(hostname, "www.") + "%"
	candidates, err := models.List[models.NodeWorkload](s.u.Ctx, "id",
		"id<>$1 AND domains IS NOT NULL AND LOWER(CAST(domains AS TEXT)) LIKE $2", except, pattern)
	if err != nil {
		return nil, err
	}
	var users []*models.NodeWorkload
	for _, candidate := range candidates {
		if slices.Contains(hostnames(candidate), hostname) {
			users = append(users, candidate)
		}
	}
	return users, nil
}

// recordReleaser is the release of one record that package dns should export. The type assertion below uses it
// as soon as the method exists; until then releaseRecord does the same with ReleaseResource.
type recordReleaser interface {
	ReleaseRecord(record *models.ManagedDnsRecord, keys []dns.Key, deleteRecord bool) (dns.Result, error)
}

// releaseRecord releases one record of the workload. The cleanup of package dns handles the v4 resources; this
// function also keeps the record that another cluster application of the team uses, and forgets the row when only
// another team uses the hostname, as ManagedDnsRecordCleanup does.
func (s *state) releaseRecord(workload *models.NodeWorkload, record *models.ManagedDnsRecord) (bool, error) {
	// Another live or stale reference keeps the record, as ManagedDnsRecordCleanup::releaseLocked() does.
	shared, err := models.Exists[models.ManagedDnsRecordReference](s.u.Ctx,
		"managed_dns_record_id=$1 AND NOT (resource_type=$2 AND resource_id=$3)", record.ID, workloadClass(), workload.ID)
	if err != nil {
		return false, err
	}
	if shared {
		return false, deleteReference(s.u, record.ID, workload.ID)
	}
	users, err := s.otherWorkloadsUsing(record.Name, workload.ID)
	if err != nil {
		return false, err
	}
	if len(users) > 0 {
		sameTeam := []*models.NodeWorkload{}
		for _, user := range users {
			if user.TeamID == workload.TeamID {
				sameTeam = append(sameTeam, user)
			}
		}
		if len(sameTeam) > 0 {
			for _, user := range sameTeam {
				if err := ensureReference(s.u, record.ID, user.ID); err != nil {
					return false, err
				}
			}
			return false, deleteReference(s.u, record.ID, workload.ID)
		}
		if err := models.Delete(s.u.Ctx, record); err != nil {
			return false, err
		}
		return false, s.auditSkipped(record, "hostname_used_by_another_team", "warning")
	}
	key := dns.Key(workloadClass() + "|" + strconv.FormatInt(workload.ID, 10))
	if releaser, ok := any(s.m).(recordReleaser); ok {
		result, err := releaser.ReleaseRecord(record, []dns.Key{key}, true)
		if err != nil {
			return false, err
		}
		return result.Retry(), nil
	}
	// Until package dns exports ReleaseRecord, hide the other references of the workload so that ReleaseResource
	// releases only this record, then put them back.
	records, err := s.records(workload)
	if err != nil {
		return false, err
	}
	kept := []int64{}
	restore := func() error {
		for _, id := range kept {
			if err := ensureReference(s.u, id, workload.ID); err != nil {
				return err
			}
		}
		return nil
	}
	for _, other := range records {
		if other.ID == record.ID {
			continue
		}
		if err := deleteReference(s.u, other.ID, workload.ID); err != nil {
			_ = restore()
			return false, err
		}
		kept = append(kept, other.ID)
	}
	done, err := s.m.ReleaseResource(workloadClass(), workload.ID)
	if restoreErr := restore(); err == nil {
		err = restoreErr
	}
	if err != nil {
		return false, err
	}
	return !done, nil
}

func (s *state) syncCluster(cluster *models.NodeCluster) error {
	ids, err := models.Pluck[models.NodeWorkload, int64](s.u.Ctx, "id", "id", `team_id=$1 AND (
 EXISTS(SELECT 1 FROM node_workload_nodes p JOIN nodes n ON n.id=p.node_id WHERE p.node_workload_id=node_workloads.id AND n.node_cluster_id=$2)
 OR EXISTS(SELECT 1 FROM node_stacks s WHERE s.id=node_workloads.node_stack_id AND s.node_cluster_id=$2))`, cluster.TeamID, cluster.ID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		workload, err := models.First[models.NodeWorkload](s.u.Ctx, "", "id=$1", id)
		if err != nil {
			return err
		}
		if workload == nil {
			continue
		}
		if err := s.sync(workload); err != nil {
			return err
		}
	}
	return nil
}

func (s *state) sync(workload *models.NodeWorkload) error {
	names := hostnames(workload)
	cluster, err := s.clusterOf(workload)
	if err != nil {
		return err
	}
	hasCluster := cluster != nil
	addresses, err := s.ingressAddresses(workload, true)
	if err != nil {
		return err
	}
	allAddresses, err := s.ingressAddresses(workload, false)
	if err != nil {
		return err
	}
	records, err := s.records(workload)
	if err != nil {
		return err
	}
	problems := map[string]string{}
	for _, record := range records {
		removed := !slices.Contains(names, record.Name)
		zone, err := s.automaticZone(workload, record.Name)
		if err != nil {
			return err
		}
		targets := allAddresses
		if zone != nil {
			targets = addresses
		}
		stale := hasCluster && !containsAddress(targets, record.Content)
		if !removed && !stale {
			continue
		}
		retry, err := s.releaseRecord(workload, record)
		if err != nil {
			if !removed {
				problems[record.Name] = err.Error()
			}
			continue
		}
		if retry && !removed {
			problems[record.Name] = "The old record to " + record.Content + " could not be deleted. Coolify tries again with the next change."
		}
	}
	for _, hostname := range names {
		zone, err := s.automaticZone(workload, hostname)
		if err != nil {
			return err
		}
		if zone == nil {
			continue
		}
		problem, err := s.createMissing(workload, hostname, zone, addresses)
		if err != nil {
			return err
		}
		if problem != nil {
			if _, exists := problems[hostname]; !exists {
				problems[hostname] = *problem
			}
		}
	}
	saveProblems(s.u, workload.ID, problems)
	return nil
}

func (s *state) status(workload *models.NodeWorkload) (StatusData, error) {
	addresses, err := s.ingressAddresses(workload, true)
	if err != nil {
		return StatusData{}, err
	}
	records, err := s.records(workload)
	if err != nil {
		return StatusData{}, err
	}
	problems := loadProblems(s.u, workload.ID)
	byName := map[string][]*models.ManagedDnsRecord{}
	for _, record := range records {
		byName[record.Name] = append(byName[record.Name], record)
	}
	rows := []Row{}
	for _, hostname := range hostnames(workload) {
		if strings.HasSuffix(hostname, ".sslip.io") {
			continue
		}
		rawZones, err := s.zones(workload, hostname)
		if err != nil {
			return StatusData{}, err
		}
		zones := make([]Zone, 0, len(rawZones))
		for _, z := range rawZones {
			zones = append(zones, Zone{ID: z.ID, Zone: z.Name, Credential: z.Token.Name, Automatic: z.Token.Automatic})
		}
		hostnameRecords := byName[hostname]
		records := make([]Record, 0, len(hostnameRecords))
		for _, record := range hostnameRecords {
			records = append(records, Record{Type: record.Type, Content: record.Content, Owned: record.Owned})
		}
		missing := []string{}
		for _, address := range addresses {
			if !slices.ContainsFunc(hostnameRecords, func(record *models.ManagedDnsRecord) bool {
				return dns.SameAddress(record.Content, address)
			}) {
				missing = append(missing, address)
			}
		}
		var problem *string
		if text, found := problems[hostname]; found {
			value := text
			problem = &value
		}
		row := Row{Hostname: hostname, Zones: zones, Records: records, Missing: missing, Problem: problem}
		row.Status = rowStatus(zones, problem, addresses, missing)
		row.DNS = s.detect(workload.TeamID, hostname)
		rows = append(rows, row)
	}
	if addresses == nil {
		addresses = []string{}
	}
	return StatusData{Addresses: addresses, Rows: rows}, nil
}

func rowStatus(zones []Zone, problem *string, addresses, missing []string) string {
	switch {
	case len(zones) == 0:
		return "Manual"
	case problem != nil && *problem != "":
		return "Failed"
	case len(addresses) > 0 && len(missing) == 0:
		return "Managed"
	case len(zones) > 1:
		return "Choose a provider"
	case zones[0].Automatic && len(addresses) > 0:
		return "Pending"
	}
	return "Not created"
}

func (s *state) createRecords(workload *models.NodeWorkload, hostname string, zoneID int64) (CreateResult, error) {
	current, err := models.First[models.NodeWorkload](s.u.Ctx, "", "id=$1", workload.ID)
	if err != nil {
		return CreateResult{}, err
	}
	if current == nil {
		current = workload
	}
	hostname = strings.ToLower(hostname)
	var zone *dns.Zone
	if slices.Contains(hostnames(current), hostname) {
		zones, err := s.zones(current, hostname)
		if err != nil {
			return CreateResult{}, err
		}
		for _, candidate := range zones {
			if candidate.ID == zoneID {
				zone = candidate
				break
			}
		}
	}
	if zone == nil {
		return CreateResult{Success: false, Message: noZoneMessage}, nil
	}
	addresses, err := s.ingressAddresses(current, true)
	if err != nil {
		return CreateResult{}, err
	}
	problem, err := s.createMissing(current, hostname, zone, addresses)
	if err != nil {
		return CreateResult{}, err
	}
	problems := loadProblems(s.u, current.ID)
	if problem == nil {
		delete(problems, hostname)
	} else {
		problems[hostname] = *problem
	}
	saveProblems(s.u, current.ID, problems)
	if problem == nil {
		return CreateResult{Success: true, Message: "DNS records created for " + hostname + "."}, nil
	}
	return CreateResult{Success: false, Message: *problem}, nil
}
