package nodedns

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/models"
)

const detectorCacheSeconds = time.Hour

var digitalOceanNameServer = regexp.MustCompile(`^ns\d+\.digitalocean\.com$`)

var providerDisplayNames = map[string]string{
	"cloudflare":   "Cloudflare",
	"hetzner":      "Hetzner DNS",
	"digitalocean": "DigitalOcean DNS",
}

// detect is DomainDnsStatusDetector::detect() for the team of the workload, never the session team.
func (s *state) detect(teamID int64, hostname string) DomainDNS {
	hostname = strings.ToLower(strings.TrimRight(hostname, "."))
	zones, err := s.m.FindZones(teamID, hostname, "")
	if err == nil && len(zones) > 0 {
		token := zones[0].Token
		automatic := len(zones) == 1 && token.Automatic
		var provider *string
		if len(zones) == 1 {
			name := token.ProviderName()
			provider = &name
		}
		if automatic {
			return DomainDNS{Status: "automatic", Label: "Automatic", BadgeType: "success", Provider: provider}
		}
		return DomainDNS{Status: "automatic_off", Label: "Automatic DNS off", BadgeType: "warning", Provider: provider}
	}
	key := s.nameServerProvider(hostname)
	if key == nil {
		return DomainDNS{Status: "manual", Label: "Manual", BadgeType: "neutral"}
	}
	provider := providerDisplayNames[*key]
	if provider == "" {
		provider = *key
	}
	return DomainDNS{Status: "not_connected", Label: provider + ", not connected", BadgeType: "warning", Provider: &provider}
}

func (s *state) nameServerProvider(hostname string) *string {
	hostname = strings.TrimPrefix(hostname, "*.")
	if !validDomainName(hostname) || strings.HasSuffix(hostname, ".sslip.io") {
		return nil
	}
	key := "domain-dns-name-servers:" + hostname
	if cached, found := cacheGetString(s.u, key); found {
		if cached == "" {
			return nil
		}
		return &cached
	}
	provider := ""
	for _, nameServer := range s.nameServers(hostname) {
		if found := providerForNameServer(nameServer); found != "" {
			provider = found
			break
		}
	}
	cachePutString(s.u, key, provider, detectorCacheSeconds)
	if provider == "" {
		return nil
	}
	return &provider
}

var detectLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func validDomainName(hostname string) bool {
	if hostname == "" || len(hostname) > 253 {
		return false
	}
	for _, label := range strings.Split(hostname, ".") {
		if !detectLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func instanceDNSServers(u *apiwrite.Unit) ([]string, error) {
	raw, err := models.Value[models.InstanceSettings, *string](u.Ctx, "custom_dns_servers", "id=0")
	if errors.Is(err, sql.ErrNoRows) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	servers := []string{}
	if raw != nil {
		for _, server := range strings.Split(*raw, ",") {
			server = phpvalue.Trim(server)
			if server != "" && server != "0" {
				servers = append(servers, server)
			}
		}
	}
	return servers, nil
}

func providerForNameServer(nameServer string) string {
	switch {
	case strings.HasSuffix(nameServer, ".ns.cloudflare.com"):
		return "cloudflare"
	case slices.Contains([]string{"hydrogen.ns.hetzner.com", "oxygen.ns.hetzner.com", "helium.ns.hetzner.de"}, nameServer):
		return "hetzner"
	case digitalOceanNameServer.MatchString(nameServer):
		return "digitalocean"
	}
	return ""
}

func (s *state) nameServers(hostname string) []string {
	registered, err := splitHostname(hostname)
	if err != nil {
		return nil
	}
	resolvers := []string{}
	if servers, err := instanceDNSServers(s.u); err == nil {
		resolvers = servers
	}
	for name := hostname; ; {
		answer, answered := queryNameServers(s.u.Ctx, resolvers, name)
		if !answered {
			return nil
		}
		if len(answer) > 0 {
			return answer
		}
		if name == registered || !strings.Contains(name, ".") {
			return nil
		}
		_, rest, _ := strings.Cut(name, ".")
		name = rest
	}
}

func queryNameServers(ctx context.Context, resolvers []string, name string) ([]string, bool) {
	for _, resolver := range resolvers {
		records, err := queryNS(ctx, resolver, name, 3*time.Second)
		if err == nil {
			return records, true
		}
	}
	return nil, false
}

// splitHostname is CloudflareDomainConnect::splitHostname(): the registrable domain of a hostname. Package domainconnect
// has the same function; it is private there.
func splitHostname(hostname string) (string, error) {
	hostname = strings.ToLower(strings.TrimRight(strings.TrimSpace(hostname), "."))
	labels := slices.DeleteFunc(strings.Split(hostname, "."), func(label string) bool { return label == "" })
	if len(labels) < 2 {
		return "", errors.New("Hostname must include a domain.")
	}
	size := 2
	for length := min(3, len(labels)-1); length >= 2; length-- {
		if slices.Contains(longSuffixes, strings.Join(labels[len(labels)-length:], ".")) {
			size = length + 1
			break
		}
	}
	if len(labels) < size {
		return "", errors.New("Hostname must include a registrable domain.")
	}
	return strings.Join(labels[len(labels)-size:], "."), nil
}

var longSuffixes = strings.Fields(`
ac.uk co.uk gov.uk ltd.uk me.uk net.uk org.uk plc.uk sch.uk com.au net.au org.au edu.au gov.au asn.au id.au
co.nz net.nz org.nz govt.nz ac.nz co.jp or.jp ne.jp ac.jp go.jp com.br net.br org.br gov.br co.in net.in
org.in gen.in firm.in ind.in co.za org.za web.za net.za com.mx org.mx gob.mx com.ar com.co com.pe com.cl
com.cn net.cn org.cn com.hk com.sg com.tw com.my com.ph com.tr com.ua com.pl com.ru co.kr co.il com.sa com.eg
com.ng co.at or.at co.nl com.de github.io pages.dev
`)

var errNSTruncated = errors.New("the answer is too big for UDP")

func queryNS(ctx context.Context, server, host string, timeout time.Duration) ([]string, error) {
	names, err := exchangeNS(ctx, "udp", server, host, timeout)
	if errors.Is(err, errNSTruncated) {
		return exchangeNS(ctx, "tcp", server, host, timeout)
	}
	return names, err
}

func exchangeNS(ctx context.Context, network, server, host string, timeout time.Duration) ([]string, error) {
	conn, err := (&net.Dialer{Timeout: timeout}).DialContext(ctx, network, net.JoinHostPort(strings.Trim(server, "[]"), "53"))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(timeout))
	var id [2]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	question := nsQuery(binary.BigEndian.Uint16(id[:]), host)
	var answer []byte
	if network == "udp" {
		if _, err := conn.Write(question); err != nil {
			return nil, err
		}
		answer = make([]byte, 4096)
		n, err := conn.Read(answer)
		if err != nil {
			return nil, err
		}
		answer = answer[:n]
	} else {
		if _, err := conn.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(question))), question...)); err != nil {
			return nil, err
		}
		var size [2]byte
		if _, err := io.ReadFull(conn, size[:]); err != nil {
			return nil, err
		}
		answer = make([]byte, binary.BigEndian.Uint16(size[:]))
		if _, err := io.ReadFull(conn, answer); err != nil {
			return nil, err
		}
	}
	if len(answer) < 12 || answer[0] != id[0] || answer[1] != id[1] {
		return nil, errors.New("invalid DNS answer")
	}
	if network == "udp" && answer[2]&2 != 0 {
		return nil, errNSTruncated
	}
	return parseNSAnswers(answer), nil
}

func nsQuery(id uint16, host string) []byte {
	out := binary.BigEndian.AppendUint16(nil, id)
	out = append(out, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0)
	for label := range strings.SplitSeq(host, ".") {
		if label != "" {
			label = label[:min(63, len(label))]
			out = append(append(out, byte(len(label))), label...)
		}
	}
	out = binary.BigEndian.AppendUint16(append(out, 0), 2) // NS
	return binary.BigEndian.AppendUint16(out, 1)
}

func nsSkipName(raw []byte, offset int) int {
	for range 129 {
		if offset >= len(raw) {
			return len(raw)
		}
		switch marker := raw[offset]; {
		case marker == 0:
			return offset + 1
		case marker&0xC0 == 0xC0:
			return offset + 2
		case marker&0xC0 != 0:
			return len(raw)
		default:
			offset += 1 + int(marker)
		}
	}
	return len(raw)
}

func nsReadName(raw []byte, offset, end int) string {
	labels := []string{}
	length, limit := 0, end
	for range 256 {
		if offset >= limit {
			return ""
		}
		marker := raw[offset]
		if marker == 0 {
			break
		}
		if marker&0xC0 == 0xC0 {
			if offset+1 >= len(raw) {
				return ""
			}
			target := int(marker&0x3F)<<8 | int(raw[offset+1])
			if target >= offset {
				return ""
			}
			limit, offset = offset, target
			continue
		}
		if marker&0xC0 != 0 || offset+1+int(marker) > limit {
			return ""
		}
		length += int(marker) + 1
		if length > 255 {
			return ""
		}
		labels = append(labels, string(raw[offset+1:offset+1+int(marker)]))
		offset += 1 + int(marker)
	}
	if len(labels) == 0 {
		return ""
	}
	return strings.ToLower(strings.Join(labels, "."))
}

func parseNSAnswers(raw []byte) []string {
	if len(raw) < 12 {
		return nil
	}
	offset := 12
	for range binary.BigEndian.Uint16(raw[4:]) {
		offset = nsSkipName(raw, offset) + 4
		if offset > len(raw) {
			return nil
		}
	}
	var names []string
	for range binary.BigEndian.Uint16(raw[6:]) {
		offset = nsSkipName(raw, offset)
		if offset+10 > len(raw) {
			break
		}
		kind := binary.BigEndian.Uint16(raw[offset:])
		size := int(binary.BigEndian.Uint16(raw[offset+8:]))
		offset += 10
		if offset+size > len(raw) {
			break
		}
		if kind == 2 {
			if name := nsReadName(raw, offset, offset+size); name != "" {
				names = append(names, name)
			}
		}
		offset += size
	}
	return names
}
