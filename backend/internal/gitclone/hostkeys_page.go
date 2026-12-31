package gitclone

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/remote"
)

var (
	sshHostName  = regexp.MustCompile(`\A[A-Za-z0-9._:][A-Za-z0-9._:-]*\z`)
	portedHost   = regexp.MustCompile(`\A\[(.+)\]:([0-9]+)\z`)
	providerKeys = map[string]string{publishedHosts[0]: "https://api.github.com/meta", publishedHosts[1]: "https://bitbucket.org/site/ssh"}
)

// SSHHost is a host that git reaches over SSH.
type SSHHost struct {
	Host string
	Port int
}

// SSHHost is Application::gitSshHost(), or nil when the repository does not use SSH.
func (a Access) SSHHost() *SSHHost {
	host := ""
	if strings.Contains(a.Repository, "://") {
		if parsed, _ := phpvalue.ParseURL(a.Repository); parsed.Scheme == "ssh" {
			host = parsed.Host
		}
	} else if parts := scpAddress.FindStringSubmatch(a.Repository); parts != nil && strings.TrimLeft(parts[4], "/") != "" {
		host = phpvalue.Trim(parts[2])
	}
	port := a.Port
	if !a.DeployKey && a.Source != nil && a.Source.Port.Valid {
		port = strconv.FormatInt(a.Source.Port.Int64, 10)
	}
	number, err := strconv.Atoi(port)
	if host = strings.Trim(host, "[]"); err != nil || !sshHostName.MatchString(host) {
		return nil
	}
	return &SSHHost{host, number}
}

// HostsToScan is Application::gitSshHostsToScan(): the host of the repository, or nil, and the hosts of the saved keys.
func HostsToScan(repository *SSHHost, saved string) []SSHHost {
	var all, out []SSHHost
	if repository != nil {
		all = append(all, *repository)
	}
	for _, line := range SavedHostKeys(saved) {
		names, _, _ := strings.Cut(line, " ")
		first, _, _ := strings.Cut(names, ",")
		host := SSHHost{first, 22}
		if match := portedHost.FindStringSubmatch(first); match != nil {
			host.Host = match[1]
			host.Port, _ = strconv.Atoi(match[2])
		}
		all = append(all, host)
	}
	published := PublishedHosts()
	for _, host := range all {
		name := strings.ToLower(host.Host)
		if !sshHostName.MatchString(host.Host) || slices.Contains(published, name) ||
			slices.ContainsFunc(out, func(o SSHHost) bool { return strings.ToLower(o.Host) == name && o.Port == host.Port }) {
			continue
		}
		out = append(out, host)
	}
	return out
}

// ScanCommands read the host keys that the hosts send now. network is empty on a build server.
func ScanCommands(hosts []SSHHost, image, network string) []string {
	if network != "" {
		network = "--network " + remote.Quote(network) + " "
	}
	commands := make([]string, len(hosts))
	for i, host := range hosts {
		commands[i] = fmt.Sprintf("docker run --rm %s--entrypoint ssh-keyscan %s -T 10 -p %d -- %s 2>/dev/null || true", network, remote.Quote(image), host.Port, remote.Quote(host.Host))
	}
	return commands
}

// PublishedHosts is gitHostsWithPublishedKeys().
func PublishedHosts() []string { return hostsOf(publishedHosts) }

// PinnedHosts is gitPinnedHosts().
func PinnedHosts() []string { return hostsOf(pinnedHostKeys) }

// PinnedKeys are the known_hosts lines of these providers.
func PinnedKeys() []string { return slices.Clone(pinnedHostKeys) }

// ValidHostKey is isValidGitKnownHostsLine().
func ValidHostKey(line string) bool { return knownHostsLine.MatchString(line) }

// NamesHost tells whether a known_hosts line is for the lower case host.
func NamesHost(line, host string) bool { return slices.Contains(lineHosts(line), host) }

// NamesPublishedHost is gitKnownHostsLineHasHostWithPublishedKeys().
func NamesPublishedHost(line string) bool {
	published := PublishedHosts()
	return slices.ContainsFunc(lineHosts(line), func(host string) bool { return slices.Contains(published, host) })
}

// HostKeyLines are the lines of a text with single spaces. SavedHostKeys gives only the usable ones.
func HostKeyLines(text string) []string {
	lines := lineBreak.Split(text, -1)
	for i, line := range lines {
		lines[i] = whitespace.ReplaceAllString(phpvalue.Trim(line), " ")
	}
	return lines
}

// ReplaceHostKeys is gitKnownHostsReplaceHostKeys(): the saved lines without the hosts and ports of fetched, and fetched.
func ReplaceHostKeys(saved string, fetched []string) []string {
	entries := func(line string) []string {
		names, _, _ := strings.Cut(line, " ")
		list := strings.Split(names, ",")
		for i, name := range list {
			if match := portedHost.FindStringSubmatch(name); match != nil {
				list[i] = strings.ToLower(match[1] + ":" + match[2])
			} else {
				list[i] = strings.ToLower(name) + ":22"
			}
		}
		return list
	}
	var replaced []string
	for _, line := range fetched {
		replaced = append(replaced, entries(line)...)
	}
	kept := slices.DeleteFunc(SavedHostKeys(saved), func(line string) bool {
		return slices.ContainsFunc(entries(line), func(entry string) bool { return slices.Contains(replaced, entry) })
	})
	return append(kept, fetched...)
}

// Fingerprint is gitKnownHostFingerprint() of a valid line.
func Fingerprint(line string) (host, kind, fingerprint string) {
	parts := strings.Split(line, " ")
	key := strings.TrimRight(parts[2], "=")
	if len(key)%4 == 1 {
		key = key[:len(key)-1]
	}
	raw, _ := base64.RawStdEncoding.DecodeString(key)
	sum := sha256.Sum256(raw)
	return parts[0], parts[1], "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}

// BuiltInKeys are the provider lines with one host on each line.
func BuiltInKeys(provider []string) (lines []string) {
	for _, line := range provider {
		hosts, key, _ := strings.Cut(line, " ")
		for host := range strings.SplitSeq(hosts, ",") {
			lines = append(lines, host+" "+key)
		}
	}
	return lines
}

// Publisher is gitProviderHostKeySource(): the provider that publishes the keys of a host, or "".
func Publisher(host string) string {
	for _, hosts := range publishedHosts {
		if slices.Contains(lineHosts(hosts), strings.ToLower(host)) {
			return hosts
		}
	}
	return ""
}

// FetchPublished is fetchGitProviderHostKeys(): it saves the keys that a provider publishes and returns their number.
func FetchPublished(ctx context.Context, client *outbound.Client, cache remote.RedisCache, provider string) (int, error) {
	url := providerKeys[provider]
	response, err := client.Do(ctx, outbound.Request{Method: http.MethodGet, URL: url, Timeout: 10 * time.Second})
	if err != nil {
		return 0, err
	}
	if !response.Successful() {
		return 0, fmt.Errorf("Could not read the published host keys from %s (HTTP %d).", url, response.Status)
	}
	var keys []string
	if provider == publishedHosts[0] {
		list, _ := response.JSON("ssh_keys").([]any)
		for _, key := range list {
			if text, ok := key.(string); ok {
				keys = append(keys, text)
			}
		}
	} else {
		name, _, _ := strings.Cut(provider, ",")
		for _, line := range lineBreak.Split(string(response.Body), -1) {
			if parts := whitespace.Split(phpvalue.Trim(line), -1); len(parts) >= 3 && parts[0] == name {
				keys = append(keys, parts[1]+" "+parts[2])
			}
		}
	}
	var lines []string
	for _, key := range keys {
		if line := provider + " " + phpvalue.Trim(key); !slices.Contains(lines, line) {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 || slices.ContainsFunc(lines, func(line string) bool { return !ValidHostKey(line) }) {
		return 0, fmt.Errorf("The answer from %s has no valid host keys.", url)
	}
	return len(lines), cache.PutValue(ctx, "git-provider-host-keys:"+provider, lines, 0)
}
