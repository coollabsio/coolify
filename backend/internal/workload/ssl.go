package workload

import (
	"context"
	"fmt"
	"log"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/dbstart/certs"
	"app/internal/nodeengine"
	"app/internal/phpvalue"
	"app/models"
)

const (
	maxSSLNames = 32
	renewDays   = 30 // A certificate that ends within these days gets a successor.
)

var (
	sslNameSeparator = regexp.MustCompile(`[\s,]+`)
	sslName          = regexp.MustCompile(`^(\*\.)?[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*$`)
)

func splitSSLNames(value string) []string {
	names := []string{}
	for _, name := range sslNameSeparator.Split(value, -1) {
		if name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// SSLHostNames are the names that the user adds to the certificate of a database.
func SSLHostNames(workload *models.NodeWorkload) []string {
	return splitSSLNames(text(workload.SSLHostNames))
}

// SSLChange has the new SSL settings of a database. A nil field stays the same.
type SSLChange struct {
	Enabled         *bool
	Mode, HostNames *string
}

// SaveSSL saves the SSL settings and issues the certificate. The next deployment applies them. The caller checks the level Write.
// An *Invalid has the fields enable_ssl, ssl_mode and ssl_host_names.
func SaveSSL(u *apiwrite.Unit, id int64, change SSLChange) error {
	return withCertificates(u, id, func(cluster int64, workload *models.NodeWorkload) error {
		engine, values := Engine(workload), apiwrite.M()
		if change.Enabled != nil {
			values.Set("enable_ssl", *change.Enabled)
		}
		mode := text(workload.SSLMode)
		if change.Mode != nil && *change.Mode != "" {
			switch mode = *change.Mode; {
			case len(engine.Modes) == 0:
				return invalid("ssl_mode", "This database type has no SSL mode.")
			case engine.Mode(mode) != mode:
				return invalid("ssl_mode", "The selected ssl mode is invalid.")
			}
		}
		if len(engine.Modes) > 0 {
			values.Set("ssl_mode", engine.Mode(mode))
		}
		if change.HostNames != nil {
			names := splitSSLNames(strings.ToLower(*change.HostNames))
			var wrong []string
			for _, name := range names {
				if _, err := netip.ParseAddr(name); (err != nil || strings.Contains(name, "%")) && (len(name) > 253 || !sslName.MatchString(name)) {
					wrong = append(wrong, name)
				}
			}
			switch {
			case len(names) > maxSSLNames:
				return invalid("ssl_host_names", "Add at most "+itoa(maxSSLNames)+" SSL host names.")
			case len(wrong) > 0:
				return invalid("ssl_host_names", "Each SSL host name must be a DNS name or an IP address: "+strings.Join(wrong, ", ")+" is not.")
			}
			values.Set("ssl_host_names", phpvalue.OrNil(strings.Join(names, ",")))
		}
		if err := models.Update(u.Ctx, workload, values); err != nil {
			return err
		}
		if !workload.EnableSSL {
			return nil
		}
		if ca, err := Authority(u, cluster); err != nil {
			return err
		} else if ca == nil {
			if err := newAuthority(u, cluster); err != nil {
				return err
			}
		}
		return ensureCertificate(u, workload)
	})
}

// RegenerateCertificate makes a new certificate for a database.
func RegenerateCertificate(u *apiwrite.Unit, id int64) error {
	return withCertificates(u, id, func(cluster int64, workload *models.NodeWorkload) error {
		if !workload.EnableSSL {
			return refuse("SSL is off for this database.")
		}
		return issue(u, workload, cluster)
	})
}

// withCertificates holds the locks of the cluster and the database. The first one protects the CA of the cluster.
func withCertificates(u *apiwrite.Unit, id int64, fn func(cluster int64, workload *models.NodeWorkload) error) error {
	cluster, err := ClusterOf(u, id)
	if err != nil {
		return err
	}
	if _, err := models.Lock[models.NodeCluster](u.Ctx, cluster); err != nil {
		return err
	}
	workload, _, err := lockDatabase(u, id)
	if err != nil {
		return err
	}
	return fn(cluster, workload)
}

// RegenerateAuthority makes a new CA for a cluster and new certificates for its databases with SSL, and counts them. The caller checks
// that the user may change the cluster.
func RegenerateAuthority(u *apiwrite.Unit, cluster int64) (int, error) {
	if _, err := models.Lock[models.NodeCluster](u.Ctx, cluster); err != nil {
		return 0, err
	}
	if err := newAuthority(u, cluster); err != nil {
		return 0, err
	}
	ids, err := models.Pluck[models.NodeWorkload, int64](u.Ctx, "id", "id", `enable_ssl AND database_type IS NOT NULL AND id IN (
 SELECT p.node_workload_id FROM node_workload_nodes p JOIN nodes n ON n.id=p.node_id WHERE n.node_cluster_id=$1)`, cluster)
	if err != nil {
		return 0, err
	}
	for _, id := range ids {
		workload, err := models.Lock[models.NodeWorkload](u.Ctx, id)
		if err != nil {
			return 0, err
		}
		if err := issue(u, workload, cluster); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}

// Authority is the CA certificate of a cluster, or nil. Its key never leaves the database of Coolify.
func Authority(u *apiwrite.Unit, cluster int64) (*models.SslCertificate, error) {
	return models.First[models.SslCertificate](u.Ctx, "id", "node_cluster_id=$1 AND is_ca_certificate", cluster)
}

func newAuthority(u *apiwrite.Unit, cluster int64) error {
	pair, until, err := certs.NewCA(u.Now())
	if err != nil {
		return err
	}
	if _, err := models.DeleteWhere[models.SslCertificate](u.Ctx, "node_cluster_id=$1 AND is_ca_certificate", cluster); err != nil {
		return err
	}
	return storeCertificate(u, pair, until, cluster, apiwrite.M("is_ca_certificate", true, "common_name", "Coolify CA Certificate", "subject_alternative_names", []any{}))
}

func storeCertificate(u *apiwrite.Unit, pair *certs.Pair, until time.Time, cluster int64, fields *apiwrite.Map) error {
	fields.Set("ssl_certificate", pair.Certificate)
	fields.Set("ssl_private_key", pair.Key)
	fields.Set("node_cluster_id", cluster)
	fields.Set("valid_until", until.Format(time.DateTime))
	_, err := models.Create[models.SslCertificate](u.Ctx, fields)
	return err
}

// Certificate is the certificate of a database, or nil.
func Certificate(u *apiwrite.Unit, workload *models.NodeWorkload) (*models.SslCertificate, error) {
	return models.First[models.SslCertificate](u.Ctx, "id DESC", "resource_type=$1 AND resource_id=$2 AND NOT is_ca_certificate", workloadClass, workload.ID)
}

func openPair(u *apiwrite.Unit, certificate *models.SslCertificate) (*certs.Pair, error) {
	pair := &certs.Pair{}
	var err error
	if pair.Certificate, err = certificate.SSLCertificate.Open(u.Crypt); err != nil {
		return nil, err
	}
	pair.Key, err = certificate.SSLPrivateKey.Open(u.Crypt)
	return pair, err
}

// certificateNames are the common name and the names of the certificate of a database: its name in the cluster, the names of the user
// and the addresses of its servers.
func certificateNames(u *apiwrite.Unit, workload *models.NodeWorkload) (common string, names []string, err error) {
	label := text(workload.InternalDNSName)
	if label == "" {
		label = strings.ToLower(workload.UUID)
	}
	common = label + DNSSuffix
	list := append([]string{common, label}, SSLHostNames(workload)...)
	addresses, err := models.Pluck[models.Node, string](u.Ctx, "ip", "id", "ip IS NOT NULL AND ip<>'' AND id IN (SELECT node_id FROM node_workload_nodes WHERE node_workload_id=$1)", workload.ID)
	if err != nil {
		return "", nil, err
	}
	for _, name := range append(list, addresses...) {
		kind := "DNS:"
		if _, err := netip.ParseAddr(name); err == nil {
			kind = "IP:"
		}
		if !slices.Contains(names, kind+name) {
			names = append(names, kind+name)
		}
	}
	if len(common) > 64 { // The limit of a common name. Clients check the other names.
		common = label
	}
	return common, names, nil
}

// issue makes a new certificate for a database. The caller holds the lock of the workload.
func issue(u *apiwrite.Unit, workload *models.NodeWorkload, cluster int64) error {
	authority, err := Authority(u, cluster)
	if err != nil {
		return err
	}
	if authority == nil {
		return refuse("The cluster has no CA certificate. Save the SSL configuration of the database again.")
	}
	ca, err := openPair(u, authority)
	if err != nil {
		return err
	}
	common, names, err := certificateNames(u, workload)
	if err != nil {
		return err
	}
	pair, until, err := certs.New(common, names, ca, u.Now())
	if err != nil {
		return err
	}
	if _, err := models.DeleteWhere[models.SslCertificate](u.Ctx, "resource_type=$1 AND resource_id=$2", workloadClass, workload.ID); err != nil {
		return err
	}
	return storeCertificate(u, pair, until, cluster, apiwrite.M("resource_type", workloadClass, "resource_id", workload.ID, "is_ca_certificate", false,
		"common_name", common, "subject_alternative_names", namesList(names)))
}

// ensureCertificate replaces the certificate of a database with SSL when a name changed, another CA signed it, or it ends soon. The
// caller holds the lock of the workload.
func ensureCertificate(u *apiwrite.Unit, workload *models.NodeWorkload) error {
	if !workload.EnableSSL || Engine(workload) == nil {
		return nil
	}
	cluster, err := ClusterOf(u, workload.ID)
	if err != nil {
		return err
	}
	if current, err := hasCurrentCertificate(u, workload, cluster); err != nil || current {
		return err
	}
	return issue(u, workload, cluster)
}

func hasCurrentCertificate(u *apiwrite.Unit, workload *models.NodeWorkload, cluster int64) (bool, error) {
	stored, err := Certificate(u, workload)
	if err != nil || stored == nil {
		return false, err
	}
	authority, err := Authority(u, cluster)
	if err != nil || authority == nil {
		return false, err
	}
	common, names, err := certificateNames(u, workload)
	if err != nil {
		return false, err
	}
	if stored.NodeClusterID == nil || *stored.NodeClusterID != cluster || stored.CommonName != common || !stored.ValidUntil.After(u.Now().AddDate(0, 0, renewDays)) {
		return false, nil
	}
	have := CertificateNames(stored)
	slices.Sort(have)
	slices.Sort(names)
	if !slices.Equal(have, names) {
		return false, nil
	}
	pair, err := openPair(u, stored)
	if err != nil {
		return false, err
	}
	ca, err := openPair(u, authority)
	if err != nil {
		return false, err
	}
	return pair.SignedBy(ca), nil
}

// CertificateNames are the "DNS:<name>" and "IP:<address>" entries of a certificate.
func CertificateNames(certificate *models.SslCertificate) []string {
	list, _ := certificate.SubjectAlternativeNames.Decode().([]any)
	names := make([]string, len(list))
	for i, name := range list {
		names[i] = apiwrite.String(name)
	}
	return names
}

// certificateFiles are the secret files of a database with SSL.
func certificateFiles(u *apiwrite.Unit, workload *models.NodeWorkload) (map[string]any, error) {
	if !workload.EnableSSL {
		return nil, nil
	}
	certificate, err := Certificate(u, workload)
	if err != nil || certificate == nil || certificate.NodeClusterID == nil {
		return nil, err
	}
	authority, err := Authority(u, *certificate.NodeClusterID)
	if err != nil || authority == nil {
		return nil, err
	}
	pair, err := openPair(u, certificate)
	if err != nil {
		return nil, err
	}
	ca, err := authority.SSLCertificate.Open(u.Crypt)
	if err != nil {
		return nil, err
	}
	image, err := Image(u.Ctx, workload.ID)
	if err != nil {
		return nil, err
	}
	return Engine(workload).SSLSecrets(pair.Certificate, pair.Key, ca, image), nil
}

// RenewCertificates replaces the certificates that end soon. It gives the IDs of the databases by team, which must be deployed again.
func RenewCertificates(ctx context.Context, s *apiwrite.Service) (map[int64][]int64, error) {
	var ids []int64
	err := s.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		ids, err = models.Pluck[models.NodeWorkload, int64](u.Ctx, "id", "id", `enable_ssl AND id IN (SELECT resource_id FROM ssl_certificates
 WHERE resource_type=$1 AND NOT is_ca_certificate AND valid_until<=$2)`, workloadClass, u.Now().AddDate(0, 0, renewDays).Format(time.DateTime))
		return err
	})
	if err != nil {
		return nil, err
	}
	renewed := map[int64][]int64{}
	for _, id := range ids {
		err := s.InTx(ctx, func(u *apiwrite.Unit) error {
			workload, err := models.Lock[models.NodeWorkload](u.Ctx, id)
			if err != nil || workload == nil {
				return err
			}
			if err := ensureCertificate(u, workload); err != nil {
				return err
			}
			renewed[workload.TeamID] = append(renewed[workload.TeamID], id)
			return nil
		})
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			log.Printf("workload: cannot renew the certificate of database %d: %v", id, err)
		}
	}
	return renewed, nil
}

const remindDays = 7

// RunningCertificatesEnding gives the databases by team that still run with a certificate that ends within a week, because nobody
// deployed them after the renewal. claim answers false for a certificate that it had before.
func RunningCertificatesEnding(ctx context.Context, s *apiwrite.Service, claim func(key string, ttl time.Duration) (bool, error)) (map[int64][]int64, error) {
	ending := map[int64][]int64{}
	return ending, s.InTx(ctx, func(u *apiwrite.Unit) error {
		workloads, err := models.List[models.NodeWorkload](u.Ctx, "id", "enable_ssl AND database_type IS NOT NULL")
		if err != nil {
			return err
		}
		for _, workload := range workloads {
			until, err := runningCertificateEnd(u, workload.ID)
			if err != nil {
				log.Printf("workload: cannot read the running certificate of database %d: %v", workload.ID, err)
				continue
			}
			if until.IsZero() || until.After(u.Now().AddDate(0, 0, remindDays)) {
				continue
			}
			first, err := claim(fmt.Sprintf("node-database-ssl-reminder:%d:%d", workload.ID, until.Unix()), (remindDays+1)*24*time.Hour)
			if err != nil {
				return err
			}
			if first {
				ending[workload.TeamID] = append(ending[workload.TeamID], workload.ID)
			}
		}
		return nil
	})
}

// runningCertificateEnd reads the certificate of the last successful deployment. It is zero without one.
func runningCertificateEnd(u *apiwrite.Unit, workload int64) (time.Time, error) {
	revision, err := models.First[models.NodeWorkloadRevision](u.Ctx, "", `id=(SELECT node_workload_revision_id FROM node_operations
 WHERE node_workload_id=$1 AND command_type=$2 AND status='succeeded' ORDER BY id DESC LIMIT 1)`, workload, deployCommand)
	if err != nil || revision == nil {
		return time.Time{}, err
	}
	secrets, err := openMap(u.Crypt, revision.Secrets)
	if err != nil {
		return time.Time{}, err
	}
	for _, name := range []string{nodeengine.CertificateFile, nodeengine.PEMFile} {
		value := secrets.Get(name)
		if entry, ok := value.(*apiwrite.Map); ok && entry != nil {
			value = entry.Get("value")
		}
		if certificate, _, _ := certs.ReadCertificate(apiwrite.String(value)); certificate != nil {
			return certificate.NotAfter, nil
		}
	}
	return time.Time{}, nil
}
