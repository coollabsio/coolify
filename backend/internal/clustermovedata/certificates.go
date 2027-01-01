package clustermovedata

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusteradmin"
	"app/internal/clusternode"
	"app/internal/nodelink"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/proxy"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

var (
	caddyCertificate = regexp.MustCompile(`(?s)-----BEGIN CERTIFICATE-----.+?-----END CERTIFICATE-----`)
	caddyPrivateKey  = regexp.MustCompile(`(?s)-----BEGIN ([A-Z ]*PRIVATE KEY)-----.+?-----END ([A-Z ]*PRIVATE KEY)-----`)
	sectionMarker    = regexp.MustCompile(`(?m)^### `)
	privateKeyBlock  = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`)
)

type certificateCandidate struct {
	pair    proxy.KeyPair
	expires int64
}

// CopyCertificates copies the certificate of each HTTPS domain of the moved resource from the v4
// proxy to the certificate issuer of the cluster. It logs each result on the move.
func CopyCertificates(ctx context.Context, s *apiwrite.Service, move *models.ClusterMove, server *models.Server) error {
	if move == nil || server == nil {
		return nil
	}
	fresh, err := moveByID(ctx, s, move.ID)
	if err != nil {
		return err
	}
	if fresh == nil {
		return nil
	}
	cluster, err := clusterOf(ctx, s, fresh)
	if err != nil || cluster == nil {
		return err
	}
	workloads, err := workloadsOf(ctx, s, fresh)
	if err != nil {
		return err
	}
	hosts := hostsOfWorkloads(workloads)
	if len(hosts) == 0 {
		return nil
	}
	state, err := serverstate.Load(readCtx(s, ctx), s.DB, server.ID)
	if err != nil {
		return err
	}
	reason, err := certificateRefusal(readCtx(s, ctx), cluster, state)
	if err != nil {
		return err
	}
	if reason != "" {
		return appendLog(ctx, s, fresh.ID, "No certificates copied from the v4 proxy: "+reason+" The cluster orders them when DNS points to an ingress server.")
	}
	var issuer *models.Node
	if cluster.IngressTLSIssuerNodeID != nil {
		issuer, err = models.First[models.Node](readCtx(s, ctx), "", "id=$1 AND node_cluster_id=$2", *cluster.IngressTLSIssuerNodeID, cluster.ID)
		if err != nil {
			return err
		}
	}
	if issuer == nil {
		return appendLog(ctx, s, fresh.ID, "No certificates copied from the v4 proxy: the certificate issuer of the cluster does not support it. Update Sentinel.")
	}
	if supported, known := clusternode.Supports(issuer, protocol.CapabilityIngressCertificateImport); !known || !supported {
		return appendLog(ctx, s, fresh.ID, "No certificates copied from the v4 proxy: the certificate issuer of the cluster does not support it. Update Sentinel.")
	}
	var candidates []certificateCandidate
	if state.ProxyType() == proxy.Caddy {
		candidates, err = caddyCandidates(ctx, s, state, hosts)
	} else {
		env := &serverstate.Env{DB: s.DB, Remote: s.Remote, Write: s, Now: func() time.Time { return nowOf(s) }}
		contents, found, readErr := (proxy.Files{Env: env, Server: state}).AcmeContents(ctx)
		if readErr != nil {
			return readErr
		}
		if !found {
			contents = "{}"
		}
		acme, parseErr := proxy.ParseAcme(contents)
		if parseErr != nil {
			return parseErr
		}
		for _, pair := range acme.KeyPairs() {
			candidates = append(candidates, certificateCandidate{pair: pair, expires: certificateExpiry(pair.CertificatePEM)})
		}
	}
	if err != nil {
		return err
	}
	link := clusternode.Link()
	now := nowOf(s)
	for _, host := range hosts {
		pair, ok := bestCertificate(candidates, host, now)
		if !ok {
			if err := appendLog(ctx, s, fresh.ID, "The v4 proxy has no valid certificate of "+host+". The cluster orders one when DNS points to an ingress server."); err != nil {
				return err
			}
			continue
		}
		command := &controlv1.Command{
			CommandType: protocol.CapabilityIngressCertificateImport,
			Payload: &controlv1.Command_IngressCertificateImport{IngressCertificateImport: &controlv1.IngressCertificateImportRequest{
				Host: host, CertificatePem: pair.CertificatePEM, PrivateKeyPem: pair.PrivateKeyPEM,
			}},
		}
		callCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		result, sendErr := nodelink.Send(callCtx, link, issuer.UUID, command)
		cancel()
		if sendErr != nil {
			if err := appendLog(ctx, s, fresh.ID, "The certificate of "+host+" could not be copied: "+safeError(sendErr)); err != nil {
				return err
			}
			continue
		}
		answer := result.GetIngressCertificateImport()
		if answer == nil || answer.NotAfterUnix <= 0 {
			if err := appendLog(ctx, s, fresh.ID, "The certificate of "+host+" could not be copied: the server returned an invalid answer."); err != nil {
				return err
			}
			continue
		}
		expiresAt := time.Unix(answer.NotAfterUnix, 0).UTC()
		if err := saveCertificateExpiry(ctx, s, fresh.ID, expiresAt); err != nil {
			return err
		}
		line := "The cluster already has a certificate of " + host + " that expires later."
		if answer.Imported {
			line = "Copied the certificate of " + host + " from the v4 proxy."
		}
		line += " It expires on " + expiresAt.Format("2006-01-02") + ". Point the DNS record of " + host + " to the cluster before " +
			expiresAt.AddDate(0, 0, -RenewalDays).Format("2006-01-02") + ", so the cluster can renew it."
		if err := appendLog(ctx, s, fresh.ID, line); err != nil {
			return err
		}
	}
	return nil
}

func certificateRefusal(ctx context.Context, cluster *models.NodeCluster, server *serverstate.Server) (string, error) {
	if server.TeamID != cluster.TeamID {
		return "the v4 server is not in the team of the cluster.", nil
	}
	supported, err := clusteradmin.SupportsIngressTLS(ctx, cluster)
	if err != nil {
		return "", err
	}
	if !supported {
		return "HTTPS is off in the cluster.", nil
	}
	if server.IsTransferredAway() {
		return "the v4 server was transferred to another instance.", nil
	}
	if server.ProxyType() != proxy.Traefik && server.ProxyType() != proxy.Caddy {
		return "the v4 server has no Coolify proxy.", nil
	}
	return "", nil
}

func saveCertificateExpiry(ctx context.Context, s *apiwrite.Service, moveID int64, expiresAt time.Time) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		move, err := models.First[models.ClusterMove](u.Ctx, "", "id=$1", moveID)
		if err != nil || move == nil {
			return err
		}
		if move.CertificatesExpireAt != nil && !expiresAt.Before(*move.CertificatesExpireAt) {
			return nil
		}
		return models.UpdateQuietly(u.Ctx, move, apiwrite.M("certificates_expire_at", phptime.DateTime(expiresAt)))
	})
}

func safeError(err error) string {
	return strings.TrimSpace(privateKeyBlock.ReplaceAllString(err.Error(), "[redacted key]"))
}

func certificateExpiry(certificatePEM string) int64 {
	rest := []byte(certificatePEM)
	for {
		block, next := pem.Decode(rest)
		if block == nil {
			return 0
		}
		rest = next
		if block.Type != "CERTIFICATE" {
			continue
		}
		certificate, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return 0
		}
		return certificate.NotAfter.Unix()
	}
}

func bestCertificate(candidates []certificateCandidate, host string, now time.Time) (proxy.KeyPair, bool) {
	parent := host
	if _, rest, found := strings.Cut(host, "."); found {
		parent = rest
	}
	wildcard := "*." + parent
	limit := now.Add(24 * time.Hour).Unix()
	var best certificateCandidate
	found := false
	for _, candidate := range candidates {
		if !slices.Contains(candidate.pair.Names, host) && !slices.Contains(candidate.pair.Names, wildcard) {
			continue
		}
		if candidate.expires <= limit {
			continue
		}
		if !found || candidate.expires > best.expires {
			best, found = candidate, true
		}
	}
	return best.pair, found
}

func caddyCandidates(ctx context.Context, s *apiwrite.Service, server *serverstate.Server, hosts []string) ([]certificateCandidate, error) {
	base := strings.TrimRight(proxy.Path(proxy.Caddy), "/") + "/data/caddy/certificates"
	lines := []string{}
	for _, host := range hosts {
		parent := host
		if _, rest, found := strings.Cut(host, "."); found {
			parent = rest
		}
		for _, entry := range [][2]string{{host, host}, {"wildcard_." + parent, "*." + parent}} {
			folder, name := entry[0], entry[1]
			for _, issuer := range CaddyIssuers {
				file := remote.Quote(base + "/" + issuer + "/" + folder + "/" + folder)
				lines = append(lines, "if [ -f "+file+".crt ] && [ -f "+file+".key ]; then echo '### "+name+"'; cat "+file+".crt "+file+".key; fi")
			}
		}
	}
	script := strings.Join(lines, "; ") + "; true"
	output, err := s.Remote.Run(ctx, server.Server, []string{"sh -c " + remote.Quote(script)}, remote.Opts{IgnoreErrors: true})
	if err != nil {
		return nil, err
	}
	return parseCaddyKeyPairs(output.Text), nil
}

func parseCaddyKeyPairs(output string) []certificateCandidate {
	markers := sectionMarker.FindAllStringIndex(output, -1)
	pairs := []certificateCandidate{}
	for index, marker := range markers {
		start := marker[1]
		end := len(output)
		if index+1 < len(markers) {
			end = markers[index+1][0]
		}
		section := output[start:end]
		name, body, _ := strings.Cut(section, "\n")
		name = phpvalue.Trim(name)
		if name == "" {
			continue
		}
		certificates := caddyCertificate.FindAllString(body, -1)
		if len(certificates) == 0 {
			continue
		}
		key := ""
		for _, match := range caddyPrivateKey.FindAllStringSubmatch(body, -1) {
			if match[1] == match[2] {
				key = match[0]
				break
			}
		}
		if key == "" {
			continue
		}
		pair := proxy.KeyPair{
			Names:          []string{name},
			CertificatePEM: strings.Join(certificates, "\n") + "\n",
			PrivateKeyPEM:  key + "\n",
		}
		pairs = append(pairs, certificateCandidate{pair: pair, expires: certificateExpiry(pair.CertificatePEM)})
	}
	return pairs
}
