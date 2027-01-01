// Package nodedns keeps the managed DNS records of cluster applications and stacks in sync with the domains of the
// workloads and the public addresses of the ingress Nodes of their cluster (decision 0019). It reuses the DNS
// providers of package dns. The records of a workload reference it, and only records that Coolify created are
// changed or deleted.
package nodedns

import (
	"time"

	"app/internal/apiwrite"
	"app/models"
)

// ProblemsTTL keeps the problems of a hostname for the Domains page, as NodeWorkloadDnsRecords::PROBLEMS_TTL_SECONDS.
const ProblemsTTL = 7 * 24 * time.Hour

// NoIngressAddressMessage is the problem of a hostname when no ingress Node has a public address.
const NoIngressAddressMessage = "No ingress server of the cluster has a public address. Turn on ingress for a server with a public address."

// Zone is one DNS provider zone of the team that manages a hostname.
type Zone struct {
	ID         int64  `json:"id"`
	Zone       string `json:"zone"`
	Credential string `json:"credential"`
	Automatic  bool   `json:"automatic"`
}

// Record is one managed DNS record of a workload.
type Record struct {
	Type    string `json:"type"`
	Content string `json:"content"`
	Owned   bool   `json:"owned"`
}

// DomainDNS is the DNS status of a hostname (DomainDnsStatus).
type DomainDNS struct {
	Status    string  `json:"status"`
	Label     string  `json:"label"`
	BadgeType string  `json:"badgeType"`
	Provider  *string `json:"provider"`
}

// Row is the DNS state of one hostname for the Domains page.
type Row struct {
	Hostname string    `json:"hostname"`
	Zones    []Zone    `json:"zones"`
	Records  []Record  `json:"records"`
	Missing  []string  `json:"missing"`
	Problem  *string   `json:"problem"`
	Status   string    `json:"status"`
	DNS      DomainDNS `json:"dns"`
}

// StatusData is ClusterDomainDns::data(): the public ingress addresses and one row per hostname.
type StatusData struct {
	Addresses []string `json:"addresses"`
	Rows      []Row    `json:"rows"`
}

// CreateResult is the answer of Create records.
type CreateResult struct {
	Success bool
	Message string
}

// Hostnames returns the hostnames of the domains of the workload and the sources of its www redirect, lower case and
// without a final dot.
func Hostnames(workload *models.NodeWorkload) []string { return hostnames(workload) }

// QueueCluster dispatches SyncNodeClusterDnsRecordsJob after the commit of the unit.
func QueueCluster(u *apiwrite.Unit, cluster int64) { queueCluster(u, cluster) }

// ClusterIngressAddresses returns the public addresses of the ingress Nodes of the cluster of the team. With failover,
// the addresses of offline ingress Nodes are left out while another ingress Node has a public address.
func ClusterIngressAddresses(u *apiwrite.Unit, cluster *models.NodeCluster, teamID int64, failover bool) ([]string, error) {
	return newState(u).clusterIngressAddresses(cluster, teamID, failover)
}

// IngressAddresses returns the public addresses of the ingress Nodes of the cluster of the workload.
func IngressAddresses(u *apiwrite.Unit, workload *models.NodeWorkload, failover bool) ([]string, error) {
	return newState(u).ingressAddresses(workload, failover)
}

// SyncCluster converges the records of every workload that runs on the Nodes of the cluster, and of the services of
// its stacks.
func SyncCluster(u *apiwrite.Unit, cluster *models.NodeCluster) error {
	return newState(u).syncCluster(cluster)
}

// Sync converges the records of one workload. Provider errors become problems of the hostname and never fail a
// deployment.
func Sync(u *apiwrite.Unit, workload *models.NodeWorkload) error { return newState(u).sync(workload) }

// Status returns the DNS state of the hostnames of the workload, for the Domains page. It reads the database and the
// cached problems and looks up name servers of domains without a zone; the caller authorizes.
func Status(u *apiwrite.Unit, workload *models.NodeWorkload) (StatusData, error) {
	return newState(u).status(workload)
}

// DomainDNSStatus is DomainDnsStatusDetector::detect() for the team of the resource, never the session team. It
// reads the zones of the team and, when no zone manages the hostname, asks the custom DNS servers for its name
// servers. Only the domains of the resource are asked, and the answer stays in the cache for one hour.
func DomainDNSStatus(u *apiwrite.Unit, teamID int64, hostname string) DomainDNS {
	return newState(u).detect(teamID, hostname)
}

// CreateRecords creates the missing records of one hostname in one zone of the team, for the Create records action
// of the Domains page. It never returns a provider error; the result carries its message.
func CreateRecords(u *apiwrite.Unit, workload *models.NodeWorkload, hostname string, zoneID int64) (CreateResult, error) {
	return newState(u).createRecords(workload, hostname, zoneID)
}
