package gitclone

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/phpvalue"
	"app/internal/remote"
	"github.com/redis/go-redis/v9"
)

// publishedHosts are the providers of GIT_PROVIDER_HOST_KEY_SOURCES, as their lines in pinnedHostKeys name them. PHP
// reads their keys over HTTPS and keeps them in the cache.
var publishedHosts = []string{"github.com,ssh.github.com,[ssh.github.com]:443", "bitbucket.org,[altssh.bitbucket.org]:443"}

const knownHost = `(?:[A-Za-z0-9._:-]+|\[[A-Za-z0-9._:-]+\]:[0-9]{1,5})`

var (
	knownHostsLine = regexp.MustCompile(`\A` + knownHost + `(?:,` + knownHost + `)* ` +
		`(?:ssh-ed25519|ssh-rsa|ecdsa-sha2-nistp(?:256|384|521)|sk-ssh-ed25519@openssh\.com|sk-ecdsa-sha2-nistp256@openssh\.com) [A-Za-z0-9+/]+={0,2}\z`)
	bracketedHost  = regexp.MustCompile(`\A\[(.+)\]:[0-9]+\z`)
	lineBreak      = regexp.MustCompile(`\r\n|[\n\v\f\r]`)
	whitespace     = regexp.MustCompile(`[\s\v]+`)
	serializedText = regexp.MustCompile(`s:\d+:"([^"]*)";`)
)

// lineHosts is gitKnownHostsLineHosts(): the hosts of a known_hosts line without brackets and ports.
func lineHosts(line string) []string {
	names, _, _ := strings.Cut(line, " ")
	hosts := strings.Split(names, ",")
	for i, host := range hosts {
		hosts[i] = strings.ToLower(bracketedHost.ReplaceAllString(host, "$1"))
	}
	return hosts
}

func hostsOf(lines []string) []string {
	var hosts []string
	for _, line := range lines {
		for _, host := range lineHosts(line) {
			if !slices.Contains(hosts, host) {
				hosts = append(hosts, host)
			}
		}
	}
	return hosts
}

// SavedHostKeys is gitKnownHostsLines(): the valid lines that a user saved for the application. The keys of the
// providers in publishedHosts come only from the provider.
func SavedHostKeys(text string) []string {
	published := hostsOf(publishedHosts)
	var lines []string
	for _, line := range lineBreak.Split(text, -1) {
		line = whitespace.ReplaceAllString(phpvalue.Trim(line), " ")
		if !knownHostsLine.MatchString(line) || slices.Contains(lines, line) ||
			slices.ContainsFunc(lineHosts(line), func(host string) bool { return slices.Contains(published, host) }) {
			continue
		}
		lines = append(lines, line)
	}
	return lines
}

// ProviderHostKeys is gitProviderHostKeys(): the pinned keys, or the newer ones that a provider published.
func ProviderHostKeys(ctx context.Context, cache remote.RedisCache) ([]string, error) {
	lines := slices.Clone(pinnedHostKeys)
	for _, hosts := range publishedHosts {
		raw, err := cache.Values.Get(ctx, cache.Prefix+"git-provider-host-keys:"+hosts).Result()
		if errors.Is(err, redis.Nil) {
			continue
		}
		if err != nil {
			return nil, err
		}
		// PHP stores a serialized list of checked known_hosts lines, which have no quotes.
		published := serializedText.FindAllStringSubmatch(raw, -1)
		if !strings.HasPrefix(raw, "a:") || len(published) == 0 {
			continue
		}
		lines = slices.DeleteFunc(lines, func(line string) bool { return strings.HasPrefix(line, hosts+" ") })
		for _, line := range published {
			lines = append(lines, line[1])
		}
	}
	return lines, nil
}

// Write is a command that writes a file.
func Write(content, file string) string {
	return "echo '" + phpvalue.Base64(content) + "' | base64 -d | tee " + file + " > /dev/null"
}

// setup writes the port only for the host of the repository. The command of git also connects to the submodules, which can
// be on other hosts.
func setup(id string, host *SSHHost, provider, saved []string) (files, config string) {
	knownHosts := KnownHostsFile(id)
	trust := portOf(host) + "Host " + strings.Join(hostsOf(pinnedHostKeys), " ") + "\n    StrictHostKeyChecking yes\nHost *\n    StrictHostKeyChecking accept-new\n" +
		"    UserKnownHostsFile " + knownHosts + "\n    HashKnownHosts no\n    Include ~/.ssh/config /etc/ssh/ssh_config\n"
	return "mkdir -p /root/.ssh && " + Write(strings.Join(slices.Concat(provider, saved), "\n")+"\n", knownHosts) + " && ", Write(trust, ConfigFile(id))
}

func portOf(host *SSHHost) string {
	if host == nil {
		return ""
	}
	return "Host " + host.Host + "\n    Port " + strconv.Itoa(host.Port) + "\n"
}

// SetupHelper is gitSshSetupCommand() for a helper container: it writes the SSH configuration and the known hosts of
// one checkout.
func SetupHelper(id string, host *SSHHost, provider, saved []string) string {
	files, config := setup(id, host, provider, saved)
	return files + config
}

// SetupServer is gitSshSetupCommand() for the server itself. An SSH client before 7.6 cannot trust a new host on first
// use, so it gets a configuration without that.
func SetupServer(id string, host *SSHHost, provider, saved []string) string {
	files, config := setup(id, host, provider, saved)
	strict := portOf(host) + "Host *\n    StrictHostKeyChecking yes\n    UserKnownHostsFile " + KnownHostsFile(id) + "\n    HashKnownHosts no\n"
	return files + "if ssh -F /dev/null -G -o StrictHostKeyChecking=accept-new localhost > /dev/null 2>&1; then " + config +
		"; else { echo '" + phpvalue.Base64(strict) + "' | base64 -d; cat /root/.ssh/config /etc/ssh/ssh_config 2> /dev/null; } | tee " + ConfigFile(id) + " > /dev/null; fi"
}

// ConfigFile, KnownHostsFile and KeyFile are the SSH files of one checkout.
func ConfigFile(id string) string     { return "/root/.ssh/coolify_git_" + id + ".config" }
func KnownHostsFile(id string) string { return "/root/.ssh/coolify_git_" + id + ".known_hosts" }
func KeyFile(id string) string        { return "/root/.ssh/id_rsa_coolify_" + id }

// SSH is gitSshCommand() with the variable that git reads it from. extra are more options. The port of the repository is in
// the SSH configuration.
func SSH(id, extra string) string {
	return `GIT_SSH_COMMAND="ssh -F ` + ConfigFile(id) + " -o ConnectTimeout=30 -o ServerAliveInterval=15 -o ServerAliveCountMax=4 -o LogLevel=ERROR" + extra + `"`
}

// SSHWithKey is SSH with the private key of the checkout.
func SSHWithKey(id string) string {
	return SSH(id, " -i "+KeyFile(id)+" -o IdentitiesOnly=yes")
}

// OwnKey are the options for the key of root in the place where git runs.
const OwnKey = " -i /root/.ssh/id_rsa"
