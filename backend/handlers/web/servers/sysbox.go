package servers

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/activity"
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/remote"
	"app/internal/webaction"
	"app/internal/webauth"
)

const (
	sysboxVersion   = "0.7.1"
	daemonConfig    = "/etc/docker/daemon.json"
	dockerRuntimes  = `docker info --format '{{range $name, $runtime := .Runtimes}}{{$name}} {{end}}'`
	sysboxInstalled = "systemctl is-active --quiet sysbox-mgr sysbox-fs && test -x /usr/bin/fusermount3 && " + dockerRuntimes
)

var sysboxChecksums = map[string]string{
	"amd64": "9d6d5484f980d0a17f86c492c1262015c2afb66280bdb97215b79fde6a0261c5",
	"arm64": "04ca894ae0b53f0fa54eaacc173ce40363c9a95ea5450f773716a84ef650a69b",
}

// hasSysbox is InstallSysbox::isInstalled().
func (s *Server) hasSysbox(c *webauth.Context) (bool, error) {
	out, err := c.App.Write.Remote.Run(c, s.Server.Server, []string{sysboxInstalled}, remote.Opts{IgnoreErrors: true})
	return slices.Contains(strings.Split(strings.TrimSpace(out.Text), " "), "sysbox-runc"), err
}

// RunnersSysbox is ServerGithubRunnersController::sysbox().
func RunnersSysbox(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	installed, err := s.hasSysbox(c)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("installed", installed))
}

// RunnersInstallSysbox is ServerGithubRunnersController::installSysbox().
func RunnersInstallSysbox(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	if err := s.Authorize(c); err != nil {
		return nil, err
	}
	commands, err := s.sysboxCommands(c)
	var id int64
	if err == nil {
		err = c.Write(func(u *apiwrite.Unit) error {
			id, err = activity.Start(u, s.Server.Server, commands, activity.Options{})
			return err
		})
	}
	if err != nil {
		text, ok := webaction.Message(err)
		if !ok {
			return nil, err
		}
		return c.JSON(http.StatusUnprocessableEntity, inertia.P("message", text))
	}
	return c.JSON(http.StatusOK, inertia.P("activityId", id))
}

var kernelVersion = regexp.MustCompile(`\A(\d+)\.(\d+)`)

// kernelHasMounts tells whether the kernel is 5.12 or newer, which has the ID-mapped mounts that Sysbox needs.
func kernelHasMounts(kernel string) bool {
	version := kernelVersion.FindStringSubmatch(kernel)
	if version == nil {
		return false
	}
	major, _ := strconv.Atoi(version[1])
	minor, _ := strconv.Atoi(version[2])
	return major > 5 || major == 5 && minor >= 12
}

// sysboxCommands is InstallSysbox::handle() up to the start of the commands.
func (s *Server) sysboxCommands(c *webauth.Context) ([]string, error) {
	run := func(command string) (string, error) {
		out, err := c.App.Write.Remote.Run(c, s.Server.Server, []string{command}, remote.Opts{})
		return out.Text, err
	}
	found, err := run("command -v apt-get || true")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(found) == "" {
		return nil, webauth.Refusal("Automatic Sysbox installation is only available on Debian and Ubuntu servers. Install Sysbox manually: https://github.com/nestybox/sysbox/blob/master/docs/user-guide/install-package.md")
	}
	architecture, err := run("dpkg --print-architecture")
	if err != nil {
		return nil, err
	}
	architecture = strings.TrimSpace(architecture)
	checksum, known := sysboxChecksums[architecture]
	if !known {
		return nil, webauth.Refusal("Sysbox packages are not available for the " + architecture + " architecture.")
	}
	kernel, err := run("uname -r")
	if err != nil {
		return nil, err
	}
	if kernel = strings.TrimSpace(kernel); !kernelHasMounts(kernel) {
		return nil, webauth.Refusal("Sysbox needs Linux kernel 5.12 or newer. This server runs " + kernel + ".")
	}
	current, err := run("cat " + daemonConfig + " 2>/dev/null || true")
	if err != nil {
		return nil, err
	}
	bridge, err := run("docker network inspect bridge --format '{{range .IPAM.Config}}{{.Gateway}} {{.Subnet}}{{end}}'")
	if err != nil {
		return nil, err
	}
	config, err := withNetworkSettings(current, bridge)
	if err != nil {
		return nil, err
	}

	file := "/tmp/sysbox-ce_" + sysboxVersion + "_" + architecture + ".deb"
	const apt = "DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=300"
	commands := []string{"echo 'Installing Sysbox " + sysboxVersion + ".'"}
	if config != "" {
		commands = append(commands,
			"echo 'Saving the current Docker network settings in "+daemonConfig+" so that Docker does not restart.'",
			"mkdir -p /etc/docker",
			"cp "+daemonConfig+" "+daemonConfig+".before-sysbox 2>/dev/null || true",
			"echo "+base64.StdEncoding.EncodeToString([]byte(config))+" | base64 -d | tee "+daemonConfig+" > /dev/null")
	}
	return append(commands,
		"echo 'Downloading the Sysbox package.'",
		"curl -fsSL -o "+file+" https://github.com/nestybox/sysbox/releases/download/v"+sysboxVersion+"/sysbox-ce_"+sysboxVersion+".linux_"+architecture+".deb",
		"echo '"+checksum+"  "+file+"' | sha256sum -c -",
		"echo 'Installing the Sysbox package. Docker reloads its configuration, running containers are not restarted.'",
		apt+" update",
		apt+" install -y fuse3 "+file,
		"rm -f "+file,
		"systemctl is-active --quiet sysbox-mgr sysbox-fs",
		"test -x /usr/bin/fusermount3",
		dockerRuntimes+" | grep -qw sysbox-runc",
		"echo 'Sysbox is installed.'"), nil
}

var bridgeNetwork = regexp.MustCompile(`\A(\d{1,3}(?:\.\d{1,3}){3}) \d{1,3}(?:\.\d{1,3}){3}/(\d{1,2})\z`)

// withNetworkSettings is daemonConfigWithNetworkSettings(): the Docker configuration with the network settings that Docker
// uses now, or an empty text when it has both already.
func withNetworkSettings(current, bridge string) (string, error) {
	config := apiwrite.M()
	if strings.TrimSpace(current) != "" {
		value, _ := apiwrite.Decode([]byte(current))
		object, ok := value.(*apiwrite.Map)
		if !ok {
			return "", webauth.Refusal(daemonConfig + " is not a valid JSON object. Fix it, then install Sysbox again.")
		}
		config = object
	}
	address, pools := apiwrite.Filled(config.Get("bip")), apiwrite.Filled(config.Get("default-address-pools"))
	if address && pools {
		return "", nil
	}
	if !address {
		match := bridgeNetwork.FindStringSubmatch(strings.TrimSpace(bridge))
		if match == nil {
			return "", webauth.Refusal("Could not read the address of the default Docker bridge network.")
		}
		config.Set("bip", match[1]+"/"+match[2])
	}
	if !pools {
		var standard []any
		for octet := 17; octet <= 31; octet++ {
			standard = append(standard, apiwrite.M("base", "172."+strconv.Itoa(octet)+".0.0/16", "size", 16))
		}
		config.Set("default-address-pools", append(standard, apiwrite.M("base", "192.168.0.0/16", "size", 20)))
	}
	object, err := objects(config)
	if err != nil {
		return "", err
	}
	raw, err := apiwrite.Encode(object)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, raw, "", "    "); err != nil {
		return "", err
	}
	return strings.ReplaceAll(out.String(), `\/`, "/") + "\n", nil
}

// objects keeps every object an object: Encode writes a map without text keys as a list, as PHP does for an array.
func objects(value any) (any, error) {
	switch v := value.(type) {
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			var err error
			if out[i], err = objects(item); err != nil {
				return nil, err
			}
		}
		return out, nil
	case *apiwrite.Map:
		out := []byte("{")
		for i, key := range v.Keys() {
			name, err := apiwrite.Encode(key)
			if err != nil {
				return nil, err
			}
			item, err := objects(v.Get(key))
			if err != nil {
				return nil, err
			}
			text, err := apiwrite.Encode(item)
			if err != nil {
				return nil, err
			}
			if i > 0 {
				out = append(out, ',')
			}
			out = append(append(append(out, name...), ':'), text...)
		}
		return json.RawMessage(append(out, '}')), nil
	}
	return value, nil
}
