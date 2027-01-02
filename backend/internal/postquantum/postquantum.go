// Package postquantum ports App\Support\PostQuantum: the algorithms of the TLS connections to a domain.
package postquantum

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"net/netip"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"app/internal/access"
	"app/internal/contain"
	"app/internal/inertia"
	"app/internal/outbound"
	"app/internal/phpvalue"
)

var (
	quantum    = regexp.MustCompile(`(?i)ml-?kem|ml-?dsa|slh-?dsa|sntrup`)
	interim    = regexp.MustCompile(`P-(?:384|521)\n?$|^RSA (\d+)\n?$`)
	connecting = regexp.MustCompile(`(?m)^Connecting to (\S+)`)
	exchange   = regexp.MustCompile(`(?m)^Negotiated TLS1\.3 group: (\S+)|^(?:Peer|Server) Temp Key: (?:ECDH, )?([^,\s]+)`)
	publicKeys = regexp.MustCompile(`(?m)^\s*a:PKEY: ([^,;]+)(?:, \(?(\w+))?`)
	protocol   = regexp.MustCompile(`(?m)^Protocol: (TLSv1(?:\.1)?)$`)
	leaf       = regexp.MustCompile(`(?s)-----BEGIN CERTIFICATE-----.+?-----END CERTIFICATE-----`)
	cipher     = regexp.MustCompile(`(?m)^New, \S+, Cipher is (.*)$`)
)

const (
	// processes is the limit of openssl processes of all requests together. One request wants up to 60.
	processes = 30
	// checkTime is the limit of one Check, with the wait for free processes. The web server ends an answer after 60 seconds.
	checkTime = 40 * time.Second
	// maxOutput is the limit of the kept output of one command. A server can send data after the handshake.
	maxOutput = 1 << 20
)

var slots = make(chan struct{}, processes)

// errLate is the result of one connection, so the other domains still show theirs.
var errLate = errors.New("The check did not finish in time")

var curves = map[string]string{"prime256v1": "P-256", "secp384r1": "P-384", "secp521r1": "P-521"}

// Kinds of algorithms.
const (
	KeyExchange = "key-exchange"
	Certificate = "certificate"
)

// Badge is PostQuantum::badge(). It is nil for an unknown algorithm.
func Badge(name, kind string) any {
	switch {
	case strings.TrimSpace(name) == "":
		return nil
	case quantum.MatchString(name):
		return inertia.P("label", "Post quantum", "type", "success")
	case kind == Certificate && isInterim(name):
		return inertia.P("label", "Interim", "type", "neutral")
	case kind == KeyExchange || kind == Certificate:
		return inertia.P("label", "Classical", "type", "warning")
	}
	return inertia.P("label", "Classical", "type", "neutral")
}

func isInterim(key string) bool {
	match := interim.FindStringSubmatch(key)
	if match == nil || match[1] == "" {
		return match != nil
	}
	size, err := strconv.Atoi(match[1])
	return err != nil || size >= 3072
}

// Algorithm is the name of an algorithm with its badge. An empty name is null.
func Algorithm(name, kind string) inertia.Props {
	return inertia.P("name", phpvalue.OrNil(name), "badge", Badge(name, kind))
}

// Hop is one checked connection. Empty texts are not known.
type Hop struct {
	From, To, Error, KeyExchange, Certificate, CA, OldTLS string
	RSAKeyExchange                                        bool

	address, leaf string
}

// Props is a hop of the Post quantum readiness section.
func (h Hop) Props() inertia.Props {
	issues := []string{}
	if h.OldTLS != "" {
		issues = append(issues, h.OldTLS+" accepted")
	}
	if h.RSAKeyExchange {
		issues = append(issues, "no forward secrecy")
	}
	return inertia.P("from", h.From, "to", h.To, "error", phpvalue.OrNil(h.Error), "keyExchange", Algorithm(h.KeyExchange, KeyExchange),
		"certificate", Algorithm(h.Certificate, Certificate), "ca", phpvalue.OrNil(h.CA), "tlsIssues", issues)
}

// Check is PostQuantum::checkDomains(): the TLS connections to each domain, through its DNS records and at the address of the
// proxy. proxy can be empty.
func Check(ctx context.Context, client *outbound.Client, domains []string, proxy string) (map[string][]Hop, error) {
	type result struct {
		visitors, proxy Hop
		errs            [2]error
	}
	ctx, cancel := context.WithTimeout(ctx, checkTime)
	defer cancel()
	proxy = strings.Trim(proxy, "[]")
	if len(domains) > 0 && proxy != "" && client.Cloud {
		proxy = checkedAddress(ctx, client, proxy)
	}
	results := make([]result, len(domains))
	var wait sync.WaitGroup
	for i, domain := range domains {
		wait.Go(func() {
			results[i].errs[0] = contain.Panic(func() (err error) {
				address := checkedAddress(ctx, client, domain)
				if address == "" {
					results[i].visitors.Error = "Not checked. Address blocked or unresolved."
					results[i].proxy = results[i].visitors
					return nil
				}
				if proxy != "" {
					wait.Go(func() {
						results[i].errs[1] = contain.Panic(func() (err error) { results[i].proxy, err = connect(ctx, domain, proxy); return err })
					})
				}
				results[i].visitors, err = connect(ctx, domain, address)
				return err
			})
		})
	}
	wait.Wait()
	checked := map[string][]Hop{}
	for i, domain := range domains {
		r := results[i]
		if err := errors.Join(r.errs[:]...); err != nil {
			return nil, err
		}
		if proxy == "" {
			r.proxy = r.visitors
		}
		checked[domain] = hops(r.visitors, r.proxy)
	}
	return checked, nil
}

func checkedAddress(ctx context.Context, client *outbound.Client, host string) string {
	if ip, ok := outbound.ParseIP(host); ok && ip.Is6() {
		host = "[" + host + "]"
	}
	target, err := client.Resolve(ctx, outbound.Rule{}, "https://"+host)
	if err != nil {
		return ""
	}
	address := target.Host
	for i, ip := range target.IPs {
		if i == 0 || ip.Is4() {
			address = ip.String()
		}
		if ip.Is4() {
			break
		}
	}
	return address
}

// hops adds the service in front of the proxy, for example Cloudflare.
func hops(visitors, proxy Hop) []Hop {
	front := ""
	if ip, err := netip.ParseAddr(visitors.address); err == nil && access.IsCloudflare(ip) {
		front = "Cloudflare"
	} else if visitors.leaf != "" && proxy.leaf != "" && visitors.leaf != proxy.leaf {
		front = visitors.address
	}
	if front == "" {
		if visitors.leaf == "" {
			visitors = proxy
		}
		visitors.From, visitors.To = "Visitors", "Proxy"
		return []Hop{visitors}
	}
	visitors.From, visitors.To, proxy.From, proxy.To = "Visitors", front, front, "Proxy"
	return []Hop{visitors, proxy}
}

// connect makes the current, the old and the RSA connection to an address.
func connect(ctx context.Context, domain, address string) (Hop, error) {
	if strings.Contains(address, ":") {
		address = "[" + address + "]"
	}
	base := []string{"s_client", "-connect", address + ":443", "-servername", domain}
	var outputs, notes [3]string
	var errs [3]error
	var wait sync.WaitGroup
	for i, more := range [][]string{nil, {"-max_protocol", "TLSv1.1", "-cipher", "DEFAULT:@SECLEVEL=0"}, {"-tls1_2", "-cipher", "kRSA:@SECLEVEL=0"}} {
		wait.Go(func() {
			errs[i] = contain.Panic(func() (err error) {
				outputs[i], notes[i], err = openssl(ctx, append(base[:len(base):len(base)], more...))
				return err
			})
		})
	}
	wait.Wait()
	if err := errors.Join(errs[:]...); errors.Is(err, errLate) {
		return Hop{Error: errLate.Error()}, nil
	} else if err != nil {
		return Hop{}, err
	}
	return parse(outputs[0], notes[0], outputs[1], outputs[2]), nil
}

// openssl runs one command with a limit of 10 seconds, which starts when a process is free. A refused connection is not an error.
func openssl(ctx context.Context, arguments []string) (stdout, stderr string, err error) {
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		return "", "", errLate
	}
	limited, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	command := exec.CommandContext(limited, "openssl", arguments...)
	command.WaitDelay = time.Second
	var out, notes capped
	command.Stdout, command.Stderr = &out, &notes
	err = command.Run()
	if limited.Err() != nil {
		return "", "", errLate
	}
	if _, exited := errors.AsType[*exec.ExitError](err); exited {
		err = nil
	}
	return out.kept.String(), notes.kept.String(), err
}

// capped keeps the first maxOutput bytes and drops the rest, so the command does not stop on a full pipe.
type capped struct{ kept bytes.Buffer }

func (c *capped) Write(p []byte) (int, error) {
	c.kept.Write(p[:min(len(p), maxOutput-c.kept.Len())])
	return len(p), nil
}

func parse(output, notes, old, rsa string) Hop {
	hop := Hop{address: first(connecting, notes)}
	if !strings.Contains(output, "CONNECTED(") {
		hop.Error = "Could not connect from Coolify"
		return hop
	}
	if !connected(output) || strings.Contains(output, "CN=TRAEFIK DEFAULT CERT") {
		hop.Error = "No certificate for this domain"
		return hop
	}
	if match := exchange.FindStringSubmatch(output); match != nil {
		hop.KeyExchange = curve(match[1] + match[2])
	}
	for i, match := range publicKeys.FindAllStringSubmatch(output, 2) {
		name := match[1]
		switch name {
		case "EC":
			name = "ECDSA " + curve(match[2])
		case "RSA":
			name = "RSA " + match[2]
		}
		if i == 0 {
			hop.Certificate = name
		} else {
			hop.CA = name
		}
	}
	if connected(old) {
		hop.OldTLS = map[string]string{"TLSv1": "TLS 1.0", "TLSv1.1": "TLS 1.1"}[first(protocol, old)]
	}
	hop.RSAKeyExchange = connected(rsa)
	if certificate := leaf.FindString(output); certificate != "" {
		sum := md5.Sum([]byte(certificate))
		hop.leaf = hex.EncodeToString(sum[:])
	}
	return hop
}

func first(pattern *regexp.Regexp, text string) string {
	if match := pattern.FindStringSubmatch(text); match != nil {
		return match[1]
	}
	return ""
}

func connected(output string) bool {
	for _, match := range cipher.FindAllStringSubmatch(output, -1) {
		if !strings.HasPrefix(match[1], "(NONE)") {
			return true
		}
	}
	return false
}

func curve(name string) string {
	if short := curves[name]; short != "" {
		return short
	}
	return name
}
