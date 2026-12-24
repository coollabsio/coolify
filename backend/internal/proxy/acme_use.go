package proxy

import (
	"context"
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"strings"
	"time"

	"app/internal/dns"
	"app/internal/remote"
)

// parsed is the first certificate of the PEM chain that Traefik stores as base64.
func (c Certificate) parsed() *x509.Certificate {
	text, _ := c.encoded.(string)
	raw, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return nil
	}
	for block, rest := pem.Decode(raw); block != nil; block, rest = pem.Decode(rest) {
		if block.Type != "CERTIFICATE" {
			continue
		}
		certificate, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil
		}
		return certificate
	}
	return nil
}

// ExpiresAt is the end of the certificate in UTC, or nil.
func (c Certificate) ExpiresAt() any {
	if certificate := c.parsed(); certificate != nil {
		return certificate.NotAfter.UTC().Format(time.DateTime)
	}
	return nil
}

// KeyType is the kind of the public key, for example "ECDSA P-384", or nil.
func (c Certificate) KeyType() any {
	certificate := c.parsed()
	if certificate == nil {
		return nil
	}
	switch key := certificate.PublicKey.(type) {
	case *rsa.PublicKey:
		return fmt.Sprintf("RSA %d", key.N.BitLen())
	case *ecdsa.PublicKey:
		name := key.Curve.Params().Name
		if name == "P-224" {
			name = "secp224r1"
		}
		return "ECDSA " + name
	}
	return nil
}

// UsedBy tells whether a host matches a domain of the certificate.
func (c Certificate) UsedBy(hosts map[string]bool) bool {
	for _, domain := range append([]string{c.Domain}, c.SANs...) {
		domain = asciiLower(domain)
		if hosts[domain] {
			return true
		}
		if !strings.HasPrefix(domain, "*.") {
			continue
		}
		// A wildcard certificate covers exactly one label below its domain.
		for host := range hosts {
			if label, below := strings.CutSuffix(host, domain[1:]); below && label != "" && !strings.Contains(label, ".") {
				return true
			}
		}
	}
	return false
}

func asciiLower(text string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, text)
}

func hostByte(b byte) bool { return b == '-' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' }

// hostnames is TraefikAcmeService::hostnames(): every host name in the text.
func hostnames(text string) map[string]bool {
	text = asciiLower(text)
	found := map[string]bool{}
	for i := 0; i < len(text); {
		end := 0
		if i == 0 || !hostByte(text[i-1]) {
			end = hostEnd(text, i)
		}
		if end == 0 {
			i++
			continue
		}
		found[text[i:end]] = true
		i = end
	}
	return found
}

// hostEnd gives the end of the longest host name at start, or 0. A host has labels and a last label of letters.
func hostEnd(text string, start int) (end int) {
	at := start
	if strings.HasPrefix(text[at:], "*.") {
		at += 2
	}
	for labels := 0; ; labels++ {
		next := at
		for next < len(text) && hostByte(text[next]) {
			next++
		}
		label := text[at:next]
		if labels > 0 && len(label) >= 2 && len(label) <= 63 && !strings.ContainsAny(label, "-0123456789") {
			end = next
		}
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' || next == len(text) || text[next] != '.' {
			return end
		}
		at = next + 1
	}
}

// Hosts are the hosts that the proxy serves: the labels of all containers and Swarm services, the files of the proxy, and
// the domains of the resources, because a stopped resource has no container. ok is false when the server did not answer.
func (f Files) Hosts(ctx context.Context) (hosts map[string]bool, ok bool, err error) {
	path := remote.Quote(f.acmeDirectory())
	output, err := f.shell(ctx, strings.Join([]string{
		`docker ps -aq --filter label=traefik.enable=true | xargs -r docker inspect --format '{{json .Config.Labels}}' 2>/dev/null`,
		`docker service ls -q 2>/dev/null | xargs -r docker service inspect --format '{{json .Spec.Labels}}' 2>/dev/null`,
		"cat " + path + "/docker-compose.yml " + path + "/dynamic/*.yaml " + path + "/dynamic/*.yml 2>/dev/null",
		"true",
	}, "; "))
	if err != nil {
		return nil, false, ctx.Err()
	}
	rows, err := f.Env.DB.QueryContext(ctx, `SELECT COALESCE(a.fqdn,''),COALESCE(a.docker_compose_domains,''),
 CASE WHEN a.build_pack<>'dockercompose' AND t.is_container_label_readonly_enabled=false THEN COALESCE(a.custom_labels,'') ELSE '' END
 FROM applications a LEFT JOIN application_settings t ON t.application_id=a.id WHERE a.deleted_at IS NULL AND (`+onServer+` OR `+additional+`)
 UNION ALL SELECT COALESCE(p.fqdn,''),COALESCE(p.docker_compose_domains,''),'' FROM application_previews p JOIN applications a ON a.id=p.application_id
 WHERE p.deleted_at IS NULL AND a.deleted_at IS NULL AND `+onServer+`
 UNION ALL SELECT COALESCE(x.fqdn,''),'','' FROM service_applications x JOIN services s ON s.id=x.service_id
 WHERE x.deleted_at IS NULL AND s.deleted_at IS NULL AND s.server_id=$1
 UNION ALL SELECT COALESCE(fqdn,''),'','' FROM instance_settings WHERE id=0 AND ($1=0 OR $2='host.docker.internal')`, f.Server.ID, f.Server.IP)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	texts := []string{output}
	for rows.Next() {
		var domains, compose, labels string
		if err := rows.Scan(&domains, &compose, &labels); err != nil {
			return nil, false, err
		}
		texts = append(texts, domains, compose)
		if labels != "" {
			texts = append(texts, dns.LabelURLs(labels)...)
		}
	}
	return hostnames(strings.Join(texts, "\n")), true, rows.Err()
}
