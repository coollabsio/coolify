package websettings

import (
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/webform"
)

const phpSpace = " \t\n\r\x00\v"

func trim(text string) string { return strings.Trim(text, phpSpace) }

// address is filter_var($text, FILTER_VALIDATE_IP).
func address(text string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(text)
	return ip, err == nil && ip.Zone() == ""
}

var number = regexp.MustCompile(`^[0-9]+$`)

// network parses "ip/mask". minimum is the shortest allowed prefix.
func network(ip, mask string, minimum int) (netip.Prefix, bool) {
	parsed, ok := address(ip)
	if !ok || !number.MatchString(mask) {
		return netip.Prefix{}, false
	}
	bits, err := strconv.Atoi(mask)
	if err != nil || bits < minimum || bits > parsed.BitLen() {
		return netip.Prefix{}, false
	}
	return netip.PrefixFrom(parsed, bits), true
}

var label = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9-]*[a-zA-Z0-9])?$`)

// hostname is FILTER_VALIDATE_DOMAIN with FILTER_FLAG_HOSTNAME.
func hostname(text string) bool {
	return len(text) <= 253 && !slices.ContainsFunc(strings.Split(text, "."), func(part string) bool { return len(part) > 63 || !label.MatchString(part) })
}

func unique(list []string) []string {
	var out []string
	for _, item := range list {
		if !slices.Contains(out, item) {
			out = append(out, item)
		}
	}
	return out
}

func filled(text string) bool { return text != "" && text != "0" }

// dnsServers is normalizeCustomDnsServers().
func dnsServers(text string) string {
	list := strings.Split(trim(strings.TrimSuffix(text, ",")), ",")
	for i := range list {
		list[i] = strings.ToLower(trim(list[i]))
	}
	return strings.Join(unique(list), ",")
}

// invalidEntries is the check of ValidDnsServers and ValidIpOrCidr.
func invalidEntries(text string, valid func(string) bool) []string {
	if !filled(text) {
		return nil
	}
	var out []string
	for entry := range strings.SplitSeq(text, ",") {
		if entry = trim(entry); filled(entry) && !valid(entry) {
			out = append(out, entry)
		}
	}
	return out
}

func validDNSServer(entry string) bool { _, ok := address(entry); return ok }

func validSource(entry string) bool {
	if strings.HasPrefix(entry, "0.0.0.0") {
		return true
	}
	if ip, mask, found := strings.Cut(entry, "/"); found {
		_, ok := network(ip, mask, 0)
		return ok
	}
	_, ok := address(entry)
	return ok
}

// allowedIPs is normalizeAllowedIps(): the list without entries that another entry covers.
func allowedIPs(text string) (string, error) {
	entries := strings.Split(text, ",")
	for i := range entries {
		entries[i] = trim(entries[i])
	}
	if !filled(text) || slices.Contains(entries, "0.0.0.0") {
		return text, nil
	}
	var valid, invalid []string
	var ranges []netip.Prefix
	for _, entry := range entries {
		if !filled(entry) {
			continue
		}
		var prefix netip.Prefix
		ok := false
		if parts := strings.Split(entry, "/"); len(parts) > 1 {
			prefix, ok = network(parts[0], parts[1], 0)
		} else if ip, isIP := address(entry); isIP {
			prefix, ok = netip.PrefixFrom(ip, ip.BitLen()), true
		}
		if !ok {
			invalid = append(invalid, entry)
			continue
		}
		valid, ranges = append(valid, entry), append(ranges, prefix)
	}
	if invalid != nil {
		return "", webform.Refusal("Invalid IP addresses or subnets: " + strings.Join(invalid, ", "))
	}
	if valid == nil {
		return "", webform.Refusal("No valid IP addresses or subnets provided")
	}
	covered := make([]bool, len(valid))
	for i := range valid {
		for j := range valid {
			if i != j && !covered[i] && !covered[j] && ranges[j].Bits() >= ranges[i].Bits() && ranges[i].Contains(ranges[j].Addr()) {
				covered[j] = true
			}
		}
	}
	var out []string
	for i, entry := range valid {
		if !covered[i] {
			out = append(out, entry)
		}
	}
	return strings.Join(out, ","), nil
}

var separators = regexp.MustCompile(`[,\r\n]+`)

// hostList splits a list of hosts and networks. what is the start of the error text.
func hostList(text, what string, shortest int) ([]string, error) {
	var list, invalid []string
	for _, entry := range separators.Split(text, -1) {
		if entry = strings.TrimRight(strings.ToLower(trim(entry)), "."); filled(entry) {
			list = append(list, entry)
		}
	}
	list = unique(list)
	for _, entry := range list {
		if _, isIP := address(entry); isIP {
			continue
		}
		if ip, mask, found := strings.Cut(entry, "/"); found {
			if _, ok := network(ip, mask, shortest); ok {
				continue
			}
		} else if hostname(entry) {
			continue
		}
		invalid = append(invalid, entry)
	}
	if invalid != nil {
		return nil, webform.Refusal(what + strings.Join(invalid, ", "))
	}
	return list, nil
}

func trustedProxies(text string) (string, error) {
	list, err := hostList(text, "Invalid trusted proxies: ", 1)
	return strings.Join(list, ","), err
}

func webhookHosts(text string) ([]string, error) {
	return hostList(text, "Invalid webhook internal allowlist entries: ", 0)
}
