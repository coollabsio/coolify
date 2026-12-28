package dns

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/outbound"
	"app/internal/phptime"
	"app/internal/phpvalue"
)

// Check is CheckDomainDns for one domain: whether DNS sends it to the server.
type Check struct {
	URL string
	// Server is nil when no server runs the resource.
	Server     *Target
	ExpectedIP *string
	// SkipForMultipleServers skips the check, because one address cannot be right.
	SkipForMultipleServers bool
	Timeout                time.Duration
}

// Target is the server that a domain must point to.
type Target struct {
	ID, Team int64
	IP       string // The SSH address, which can be a host name.
}

const (
	checkFailed = "Could not validate DNS for this domain."
	sslip       = "sslip.io"
)

// Status is one entry of domain_dns_statuses.
func Status(status, message string, expected *string, now time.Time) *phpvalue.Map {
	var ip any
	if expected != nil {
		ip = *expected
	}
	return apiwrite.M("status", status, "message", message, "expected_ip", ip, "checked_at", phptime.ISO(now))
}

// CheckDomain sends the DNS queries of a check. It commits first.
func (m *Manager) CheckDomain(c Check) (*phpvalue.Map, error) {
	var enabled bool
	var servers string
	if err := m.u.Tx.QueryRowContext(m.u.Ctx, "SELECT coalesce(is_dns_validation_enabled,false),coalesce(custom_dns_servers,'') FROM instance_settings WHERE id=0").Scan(&enabled, &servers); err != nil {
		return nil, err
	}
	expected := ""
	if c.ExpectedIP != nil {
		expected = *c.ExpectedIP
	}
	result := func(status, message string) (*phpvalue.Map, error) {
		return Status(status, message, c.ExpectedIP, m.u.Now()), nil
	}
	switch {
	case !enabled:
		return result("skipped", "DNS validation is disabled in instance settings.")
	case c.Server == nil:
		return Status("skipped", "No server available for DNS validation.", nil, m.u.Now()), nil
	case c.SkipForMultipleServers:
		return result("skipped", "DNS check skipped for multi-server applications.")
	}
	url, ok := phpvalue.ParseURL(c.URL)
	if !ok || !slices.Contains([]string{"", "http", "https", "mailto", "tel"}, phpvalue.ASCIILower(url.Scheme)) {
		return result("failed", checkFailed)
	}
	host := url.Host
	if strings.Contains(host, sslip) {
		return result("ok", "DNS looks correct.")
	}
	if err := m.u.Commit(); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(c.Timeout)
	ipv6 := guidanceType(expected) == "AAAA"
	answered := false
	// judge returns nil when no address matches the server.
	judge := func(addresses []netip.Addr) (*phpvalue.Map, error) {
		matches := expected != "" && slices.ContainsFunc(addresses, func(ip netip.Addr) bool { return SameAddress(ip.String(), expected) })
		if !matches && slices.ContainsFunc(addresses, isCloudflare) {
			elsewhere, err := m.SendsToAnotherServer(c.Server.ID, c.Server.Team, host, expected, max(time.Second, time.Until(deadline).Truncate(time.Second)))
			if err != nil {
				return nil, err
			}
			if elsewhere {
				return result("failed", "Cloudflare sends "+host+" to another server. "+guidance(expected))
			}
			matches = true
		}
		if !matches {
			return nil, nil
		}
		return result("ok", successMessage(serverIP(c.Server.IP), expected))
	}
	for server := range strings.SplitSeq(servers, ",") {
		server = phpvalue.Trim(server)
		if server == "" || server == "0" {
			continue
		}
		left := time.Until(deadline)
		if left < time.Second {
			return result("failed", checkFailed)
		}
		addresses, err := queryServer(m.u.Ctx, server, host, ipv6, min(5*time.Second, left.Truncate(time.Second)))
		if m.u.Ctx.Err() != nil {
			return nil, m.u.Ctx.Err()
		}
		if err != nil || len(addresses) == 0 {
			continue
		}
		answered = true
		if found, err := judge(addresses); err != nil || found != nil {
			return found, err
		}
	}
	if !answered && time.Now().Before(deadline) {
		family := "ip4"
		if ipv6 {
			family = "ip6"
		}
		addresses, _ := net.DefaultResolver.LookupNetIP(m.u.Ctx, family, strings.TrimRight(host, ".")+".")
		if found, err := judge(addresses); err != nil || found != nil {
			return found, err
		}
	}
	return result("failed", guidance(expected))
}

func successMessage(server, expected string) string {
	if expected == "" || expected == "0" {
		return "DNS looks correct."
	}
	if _, isIP := outbound.ParseIP(server); phpvalue.Filled(server) && server != expected && !isIP {
		return "DNS points to " + expected + " (" + server + ") (or Cloudflare)."
	}
	return "DNS points to " + expected + " (or Cloudflare)."
}

var firstWord = regexp.MustCompile(`^[^\s\v]+`)

// guidanceAddress is dnsGuidanceTargetAddress(): the address in a label such as
// "2001:db8::1 (server.example.com)".
func guidanceAddress(label string) string {
	return strings.Trim(firstWord.FindString(phpvalue.Trim(label)), "[]")
}

func guidanceType(label string) string {
	if ip, ok := outbound.ParseIP(guidanceAddress(label)); ok && ip.Is6() {
		return "AAAA"
	}
	return "A"
}

// guidance is dnsMismatchGuidanceMessage().
func guidance(expected string) string {
	address := guidanceAddress(expected)
	if address == "" {
		return "DNS validation failed. Check your DNS records."
	}
	return "Required DNS record type " + guidanceType(address) + " pointing to " + address
}

// https://www.cloudflare.com/ips/
var cloudflareRanges = func() []netip.Prefix {
	var out []netip.Prefix
	for _, cidr := range strings.Fields(`173.245.48.0/20 103.21.244.0/22 103.22.200.0/22 103.31.4.0/22 141.101.64.0/18 108.162.192.0/18
190.93.240.0/20 188.114.96.0/20 197.234.240.0/22 198.41.128.0/17 162.158.0.0/15 104.16.0.0/13 104.24.0.0/14 172.64.0.0/13 131.0.72.0/22
2400:cb00::/32 2606:4700::/32 2803:f800::/32 2405:b500::/32 2405:8100::/32 2a06:98c0::/29 2c0f:f248::/32`) {
		out = append(out, netip.MustParsePrefix(cidr))
	}
	return out
}()

func isCloudflare(ip netip.Addr) bool {
	return slices.ContainsFunc(cloudflareRanges, func(p netip.Prefix) bool { return p.Contains(ip) })
}

var errTruncated = errors.New("the answer is too big for UDP")

// queryServer asks one DNS server for the A or AAAA records of a host. A
// truncated answer is asked again over TCP.
func queryServer(ctx context.Context, server, host string, ipv6 bool, timeout time.Duration) ([]netip.Addr, error) {
	addresses, err := exchange(ctx, "udp", server, host, ipv6, timeout)
	if errors.Is(err, errTruncated) {
		return exchange(ctx, "tcp", server, host, ipv6, timeout)
	}
	return addresses, err
}

func exchange(ctx context.Context, network, server, host string, ipv6 bool, timeout time.Duration) ([]netip.Addr, error) {
	conn, err := (&net.Dialer{Timeout: timeout}).DialContext(ctx, network, net.JoinHostPort(strings.Trim(server, "[]"), "53"))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(timeout))
	kind := uint16(1)
	if ipv6 {
		kind = 28
	}
	var id [2]byte
	rand.Read(id[:])
	question := dnsQuestion(binary.BigEndian.Uint16(id[:]), host, kind)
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
		return nil, errTruncated
	}
	return parseAnswers(answer, kind), nil
}

func dnsQuestion(id uint16, host string, kind uint16) []byte {
	out := binary.BigEndian.AppendUint16(nil, id)
	out = append(out, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0) // Recursion desired, one question.
	for label := range strings.SplitSeq(host, ".") {
		if label != "" {
			label = label[:min(63, len(label))]
			out = append(append(out, byte(len(label))), label...)
		}
	}
	out = binary.BigEndian.AppendUint16(append(out, 0), kind)
	return binary.BigEndian.AppendUint16(out, 1)
}

// parseAnswers reads only the addresses. It never follows a compression
// pointer, so an answer from an untrusted server cannot make it loop.
func parseAnswers(raw []byte, kind uint16) []netip.Addr {
	if len(raw) < 12 {
		return nil
	}
	offset := 12
	for range binary.BigEndian.Uint16(raw[4:]) {
		if offset = skipName(raw, offset) + 4; offset > len(raw) {
			return nil
		}
	}
	var out []netip.Addr
	for range binary.BigEndian.Uint16(raw[6:]) {
		offset = skipName(raw, offset)
		if offset+10 > len(raw) {
			break
		}
		found, size := binary.BigEndian.Uint16(raw[offset:]), int(binary.BigEndian.Uint16(raw[offset+8:]))
		if offset += 10; offset+size > len(raw) {
			break
		}
		if data := raw[offset : offset+size]; found == kind && (kind == 1 && size == 4 || kind == 28 && size == 16) {
			ip, _ := netip.AddrFromSlice(data)
			out = append(out, ip)
		}
		offset += size
	}
	return out
}

func skipName(raw []byte, offset int) int {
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
