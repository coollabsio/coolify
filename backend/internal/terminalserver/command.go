package terminalserver

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Coolify gives each session the text of an SSH command (remote.SessionCommand). This file reads the arguments from that
// text and accepts only the arguments that Coolify writes. So a wrong text cannot run a program or read a file in the
// container of Coolify, and cannot connect to a server that the user may not use.

var (
	sshCommand     = regexp.MustCompile(`ssh ([^\r\n\x{2028}\x{2029}]+?) '[^']+' << `)
	documentStart  = regexp.MustCompile(`<< (\S+)`)
	singleQuoted   = regexp.MustCompile(`'([^']*)'`)
	doubleQuoted   = regexp.MustCompile(`"([^"]*)"`)
	userAtHost     = regexp.MustCompile(`^[^@]+@[^@]+$`)
	destination    = regexp.MustCompile(`^[a-zA-Z0-9_.][a-zA-Z0-9._-]*@[^@]+$`)
	hostStart      = regexp.MustCompile(`^(?:[a-zA-Z0-9]|\[)`)
	identityFile   = regexp.MustCompile(`^/var/www/html/storage/app/ssh/keys/ssh_key@[a-zA-Z0-9_-]+$`)
	knownHostsFile = regexp.MustCompile(`^/var/www/html/storage/app/ssh/known_hosts/known_hosts_[a-zA-Z0-9_-]+$`)
	hostKeyAlias   = regexp.MustCompile(`^coolify-[a-zA-Z0-9_-]+$`)
	controlPath    = regexp.MustCompile(`^/var/www/html/storage/app/ssh/mux/mux_[a-zA-Z0-9_-]+$`)
	digits         = regexp.MustCompile(`^[0-9]+$`)
	attachCommand  = regexp.MustCompile(`(?:^|\s)docker\s+attach(?:\s|$)`)
)

var fixedOptions = map[string]string{
	"PasswordAuthentication": "no", "IdentitiesOnly": "yes", "ClearAllForwardings": "yes", "ForwardAgent": "no", "LogLevel": "ERROR",
	"ControlMaster": "auto", "ProxyCommand": "cloudflared access ssh --hostname %h",
}

var requiredOptions = []string{
	"StrictHostKeyChecking", "UserKnownHostsFile", "PasswordAuthentication", "IdentitiesOnly", "ClearAllForwardings", "ForwardAgent",
	"ConnectTimeout", "ServerAliveInterval", "RequestTTY", "LogLevel",
}

var sharedConnectionOptions = []string{"ControlMaster", "ControlPath", "ControlPersist"}

// sshArguments returns the arguments of ssh for the text of a command. The page shows the text of the error.
func sshArguments(command string, authorizedHosts []string) ([]string, error) {
	command = strings.ReplaceAll(command, "\n", " ")
	args := splitArguments(command)
	host := targetHost(args)
	if host == "" {
		return nil, errors.New("Invalid SSH command: No target host found")
	}
	if !authorized(host, authorizedHosts) {
		return nil, errors.New("Unauthorized: Target host " + host + " not in authorized list")
	}
	if !allowed(args, authorizedHosts) {
		return nil, errors.New("Invalid SSH command: Unsupported SSH arguments")
	}
	remote := documentContent(command)
	if strings.TrimSpace(remote) == "" {
		// Without a command, ssh opens a shell on the server, also for the terminal of a container.
		return nil, errors.New("Invalid SSH command: No remote command found")
	}
	return append(withoutSharedConnection(args), remote), nil
}

// splitArguments splits the text between ssh and the remote shell at the spaces outside of quotes.
func splitArguments(command string) []string {
	match := sshCommand.FindStringSubmatch(command)
	if match == nil {
		return nil
	}
	var args []string
	var current strings.Builder
	add := func() {
		if arg := strings.TrimSpace(current.String()); arg != "" {
			arg = doubleQuoted.ReplaceAllString(singleQuoted.ReplaceAllString(arg, "$1"), "$1")
			if arg == "RequestTTY=no" {
				arg = "RequestTTY=yes"
			}
			args = append(args, arg)
			current.Reset()
		}
	}
	var quote rune
	for _, char := range match[1] {
		switch {
		case quote == 0 && char == ' ':
			add()
			continue
		case quote == 0 && (char == '"' || char == '\''):
			quote = char
		case char == quote:
			quote = 0
		}
		current.WriteRune(char)
	}
	add()
	return args
}

// documentContent returns the remote command between the two delimiters: << \delimiter command delimiter
func documentContent(command string) string {
	match := documentStart.FindStringSubmatch(command)
	if match == nil || len(match[1]) < 2 {
		return ""
	}
	delimiter := match[1][1:]
	_, rest, found := strings.Cut(command, `<< \`+delimiter)
	if !found {
		return ""
	}
	content, _, found := strings.Cut(rest, delimiter)
	if !found {
		return ""
	}
	return content
}

func normalizeHost(host string) string {
	host = strings.TrimSpace(host)
	for len(host) >= 2 && (host[0] == '\'' || host[0] == '"') && host[len(host)-1] == host[0] {
		host = strings.TrimSpace(host[1 : len(host)-1])
	}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	return strings.ToLower(host)
}

func targetHost(args []string) string {
	for _, arg := range args {
		if !strings.Contains(arg, "storage/app/ssh/keys/") && userAtHost.MatchString(arg) {
			_, host, _ := strings.Cut(arg, "@")
			return normalizeHost(host)
		}
	}
	return ""
}

func authorized(host string, authorizedHosts []string) bool {
	host = normalizeHost(host)
	return host != "" && slices.ContainsFunc(authorizedHosts, func(other string) bool { return normalizeHost(other) == host })
}

func positive(value string) bool { return digits.MatchString(value) && strings.Trim(value, "0") != "" }

func allowedOption(name, value string) bool {
	if fixed, found := fixedOptions[name]; found {
		return value == fixed
	}
	switch name {
	case "StrictHostKeyChecking", "RequestTTY":
		return value == "yes" || value == "no"
	case "UserKnownHostsFile":
		return value == "/dev/null" || knownHostsFile.MatchString(value)
	case "HostKeyAlias":
		return hostKeyAlias.MatchString(value)
	case "ConnectTimeout", "ServerAliveInterval", "ControlPersist":
		return positive(value)
	case "ControlPath":
		return controlPath.MatchString(value)
	}
	return false
}

// allowed tells whether the arguments are those that Coolify writes, each at most one time, with one destination after
// "--" that the user may use.
func allowed(args, authorizedHosts []string) bool {
	options := map[string]bool{}
	flags := map[string]bool{}
	for i := 0; i < len(args); i++ {
		if strings.ContainsAny(args[i], "\x00\r\n") {
			return false
		}
		flag := args[i]
		if flag == "--" {
			// ssh reads all that follows as the destination and the remote command.
			rest := args[i+1:]
			if len(rest) != 1 || !destination.MatchString(rest[0]) || strings.ContainsAny(rest[0], "\x00\r\n") {
				return false
			}
			host := targetHost(rest)
			return hostStart.MatchString(host) && authorized(host, authorizedHosts) && flags["-i"] && flags["-p"] && flags["-F"] && complete(options)
		}
		i++
		if i == len(args) || strings.ContainsAny(args[i], "\x00\r\n") {
			return false
		}
		value := args[i]
		if flag == "-o" {
			name, setting, found := strings.Cut(value, "=")
			if !found || options[name] || !allowedOption(name, setting) {
				return false
			}
			options[name] = true
			continue
		}
		if flags[flag] {
			return false
		}
		flags[flag] = true
		switch flag {
		case "-i":
			if !identityFile.MatchString(value) {
				return false
			}
		case "-p":
			port, err := strconv.Atoi(value)
			if err != nil || !digits.MatchString(value) || port < 1 || port > 65535 {
				return false
			}
		case "-F":
			if value != "/dev/null" {
				return false
			}
		default:
			return false
		}
	}
	return false
}

func complete(options map[string]bool) bool {
	for _, name := range requiredOptions {
		if !options[name] {
			return false
		}
	}
	shared := 0
	for _, name := range sharedConnectionOptions {
		if options[name] {
			shared++
		}
	}
	return shared == 0 || shared == len(sharedConnectionOptions)
}

// withoutSharedConnection removes the options that let ssh use the connection of the jobs: the end of a terminal must
// not end a deployment.
func withoutSharedConnection(args []string) []string {
	var result []string
	for i := 0; i < len(args); i++ {
		if args[i] == "-o" && i+1 < len(args) {
			if name, _, _ := strings.Cut(args[i+1], "="); slices.Contains(sharedConnectionOptions, name) {
				i++
				continue
			}
		}
		result = append(result, args[i])
	}
	return result
}
