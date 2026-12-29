package proxy

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/contain"
	"app/internal/remote"
)

const (
	parallelPortChecks = 10
	portCheckTimeout   = 10 * time.Second
)

// hostPort is a fixed port of the proxy on the host. Addresses is nil when the proxy binds all addresses.
type hostPort struct {
	number    int
	addresses []string
}

// ShouldStart is CheckProxy: it tells whether the proxy must be started, and saves a proxy that runs already. fromUI
// gives an error for a port that another process uses, and also checks a proxy that the user stopped.
func (p *Proxy) ShouldStart(fromUI bool) (bool, error) {
	kind := p.kind()
	if !p.State.Functional() || p.State.IsBuild() || (kind == "" || kind == "NONE" || php.Truthy(p.get("force_stop"))) && !fromUI {
		return false, nil
	}
	if kind == "NONE" {
		return false, Refusal("Proxy should not run. You selected the Custom Proxy.")
	}
	if p.State.IsSwarm() {
		status, err := p.status(container + "_traefik")
		if err != nil {
			return false, err
		}
		return status != "running", errors.Join(p.save("status", status), p.U.Commit())
	}
	status, err := p.status(container)
	if err != nil {
		return false, err
	}
	if status == "running" {
		return false, errors.Join(p.save("status", "running"), p.U.Commit())
	}
	if p.State.Settings.CloudflareTunnel {
		return false, nil
	}
	configuration, err := p.checkedConfiguration()
	if p.U.Ctx.Err() != nil {
		return false, p.U.Ctx.Err()
	}
	if err != nil {
		log.Printf("cannot check the ports of the proxy of server %d: %v", p.State.ID, err)
		return false, nil
	}
	ports, configured := hostPorts(configuration)
	if len(ports) == 0 {
		// Docker Compose resolves a port such as ${HTTP_PORT}:80 only at the start.
		return configured, nil
	}
	conflicts, err := p.conflicts(ports)
	if err != nil {
		return false, err
	}
	for i, port := range ports {
		if conflicts[i] && fromUI {
			return false, Refusal(fmt.Sprintf("Port %d is in use.<br>You must stop the process using this port.<br><br>Docs: <a target='_blank' class='dark:text-white hover:underline' href='https://coolify.io/docs'>https://coolify.io/docs</a><br>Discord: <a target='_blank' class='dark:text-white hover:underline' href='https://coolify.io/discord'>https://coolify.io/discord</a>", port.number))
		}
		if conflicts[i] {
			return false, nil
		}
	}
	return true, nil
}

// status is getContainerStatus().
func (p *Proxy) status(name string) (string, error) {
	if !p.State.IsSwarm() {
		out, err := p.runShort("timeout -k 5s 20s docker inspect --format '{{json .}}' " + remote.Quote(name))
		return containerState(out.Text), err
	}
	out, err := p.runShort("timeout -k 5s 20s docker service ls --filter " + remote.Quote("name="+name) + " --format '{{json .}}' ")
	return serviceState(out.Text), err
}

func (p *Proxy) runShort(command string) (remote.Output, error) {
	if err := p.U.Commit(); err != nil {
		return remote.Output{}, err
	}
	return p.U.Remote.Run(p.U.Ctx, p.State.Server, []string{command}, remote.Opts{IgnoreErrors: true, Timeout: 30 * time.Second})
}

// EnsureNetworks is ensureProxyNetworksExist() with its commands run. A container cannot join a missing network.
func (p *Proxy) EnsureNetworks() error {
	networks, _, err := p.networks()
	if err != nil {
		return err
	}
	_, err = p.run(true, p.ensureCommands(networks)...)
	return err
}

// conflicts runs one check for each port, at most ten at a time. A check that fails counts as a free port.
func (p *Proxy) conflicts(ports []hostPort) ([]bool, error) {
	if err := p.U.Commit(); err != nil {
		return nil, err
	}
	conflicts := make([]bool, len(ports))
	for start := 0; start < len(ports); start += parallelPortChecks {
		var group sync.WaitGroup
		for i := start; i < min(start+parallelPortChecks, len(ports)); i++ {
			group.Go(func() {
				if err := contain.Panic(func() error {
					out, err := p.U.Remote.Run(p.U.Ctx, p.State.Server, []string{portCheck(ports[i])}, remote.Opts{NoSudo: true, Timeout: portCheckTimeout, MaxAttempts: 1})
					conflicts[i] = err == nil && strings.HasPrefix(out.Text, "port_conflict|")
					return nil
				}); err != nil {
					log.Printf("proxy: a port check failed: %v", err)
				}
			})
		}
		group.Wait()
	}
	return conflicts, p.U.Ctx.Err()
}

// hostPorts is ProxyPortParser::hostAddressesByPort() for a configuration that CheckPorts accepts. It leaves out random
// ports, ranges, and ports that depend on a variable. configured tells whether the proxy has any port.
func hostPorts(configuration string) (ports []hostPort, configured bool) {
	parsed, _ := yaml.ParseWith(configuration, yaml.ParseOptions{Tags: true})
	parsed = yaml.WithoutTags(parsed)
	for _, service := range []string{"traefik", "caddy"} {
		list, _ := get(parsed, "services", service, "ports").(*php.Array)
		if list == nil {
			continue
		}
		for _, entry := range list.Values() {
			configured = true
			number, address := published(entry)
			if number == 0 {
				continue
			}
			if ip, err := netip.ParseAddr(address); err == nil {
				address = ip.String()
			}
			all := address == "" || address == "0.0.0.0" || address == "::"
			i := slices.IndexFunc(ports, func(port hostPort) bool { return port.number == number })
			switch {
			case i < 0 && all:
				ports = append(ports, hostPort{number, nil})
			case i < 0:
				ports = append(ports, hostPort{number, []string{address}})
			case all:
				ports[i].addresses = nil
			case ports[i].addresses != nil && !slices.Contains(ports[i].addresses, address):
				ports[i].addresses = append(ports[i].addresses, address)
			}
		}
	}
	return ports, configured
}

// published gives the host port and the host address of an entry, and 0 for a port that is not fixed.
func published(entry any) (int, string) {
	switch v := entry.(type) {
	case int:
		return v, ""
	case string:
		if v = variableDefault.ReplaceAllString(v, "$1"); portVariable.MatchString(v) || checkShortPort(v) != nil {
			return 0, ""
		}
		v, _, _ = strings.Cut(v, "/")
		if match := bracketPort.FindStringSubmatch(v); match != nil {
			return fixed(match[2]), match[1]
		}
		parts, address := strings.Split(v, ":"), ""
		if len(parts) == 3 {
			address, parts = parts[0], parts[1:]
		}
		return fixed(parts[0]), address
	case *php.Array:
		return publishedLong(v)
	}
	return 0, ""
}

func publishedLong(entry *php.Array) (int, string) {
	checks := []struct {
		field string
		check func(any) error
	}{{"target", checkNumberOrRange}, {"published", checkNumberOrRange}, {"host_ip", checkHostIP}, {"protocol", checkProtocol}}
	entry = entry.Clone()
	for _, c := range checks {
		text, _ := entry.Get(c.field).(string)
		if !portVariable.MatchString(text) {
			continue
		}
		text = variableDefault.ReplaceAllString(text, "$1")
		if portVariable.MatchString(text) || c.check(text) != nil {
			return 0, ""
		}
		entry.Set(c.field, text)
	}
	port := entry.Get("target")
	if entry.Has("published") {
		port = entry.Get("published")
	}
	address, _ := entry.Get("host_ip").(string)
	return fixed(port), address
}

func fixed(value any) int {
	if checkNumber(value) != nil {
		return 0
	}
	return php.Int(value)
}

// blockingListeners matches the listeners that stop the proxy from binding its addresses. Docker can bind a port on one
// address while another process listens on another one.
func (port hostPort) blockingListeners() string {
	if port.addresses == nil {
		return ""
	}
	patterns := []string{`0\.0\.0\.0`, `\*`, `\[::\]`, `::`}
	for _, address := range port.addresses {
		address = strings.ReplaceAll(address, ".", `\.`)
		patterns = append(patterns, address, `\[`+address+`\]`)
	}
	return fmt.Sprintf(` | grep -E %s`, remote.Quote(fmt.Sprintf(`(^|[[:space:]])(%s)(%%[^[:space:]]+)?:%d([[:space:]]|$)`, strings.Join(patterns, "|"), port.number)))
}

func portCheck(port hostPort) string {
	return strings.NewReplacer(
		"@container", container,
		"@docker", remote.Quote(fmt.Sprintf(`"%d/tcp"`, port.number)),
		"@socket", remote.Quote(fmt.Sprintf(":%d", port.number)),
		"@suffix", remote.Quote(fmt.Sprintf(":%d ", port.number)),
		"@filter", port.blockingListeners(),
		"@proc", remote.Quote(fmt.Sprintf("^ *[0-9]+: [0-9A-F]+:%04X [0-9A-F]+:[0-9A-F]+ 0A ", port.number)),
	).Replace(portCheckScript)
}

// portCheckScript is buildPortCheckScript(). The port of our own proxy is not a conflict.
const portCheckScript = `
            
            CONTAINER_ID=$(docker ps -a --filter name=@container --format '{{.ID}}');
            if [ ! -z "$CONTAINER_ID" ]; then
                if docker inspect $CONTAINER_ID --format '{{json .NetworkSettings.Ports}}' | grep -q @docker; then
                    echo 'proxy_using_port';
                    exit 0;
                fi;
            fi;
        
            
            # Try ss command first
            if command -v ss >/dev/null 2>&1; then
                ss_output=$(ss -Htuln state listening sport = @socket 2>/dev/null@filter);
                if [ -z "$ss_output" ]; then
                    echo 'port_free';
                    exit 0;
                fi;
                count=$(echo "$ss_output" | grep -c @suffix);
                if [ $count -eq 0 ]; then
                    echo 'port_free';
                    exit 0;
                fi;
                echo "port_conflict|$ss_output";
                exit 0;
            fi;
            
            # Try netstat as fallback
            if command -v netstat >/dev/null 2>&1; then
                netstat_output=$(netstat -tuln 2>/dev/null | grep @suffix@filter);
                if [ -z "$netstat_output" ]; then
                    echo 'port_free';
                    exit 0;
                fi;
                count=$(echo "$netstat_output" | grep -c 'LISTEN');
                if [ $count -eq 0 ]; then
                    echo 'port_free';
                    exit 0;
                fi;
                echo "port_conflict|$netstat_output";
                exit 0;
            fi;
            
            # Final fallback without tools: the kernel socket table
            if cat /proc/net/tcp /proc/net/tcp6 2>/dev/null | grep -qE @proc; then
                echo 'port_conflict|proc_net_tcp';
            else
                echo 'port_free';
            fi;
        `

func containerState(inspected string) string {
	line, _, _ := strings.Cut(inspected, "\n")
	var state struct{ State struct{ Status string } }
	if json.Unmarshal([]byte(line), &state) != nil {
		return "exited"
	}
	return cmp.Or(state.State.Status, "exited")
}

// serviceState is the state of a Docker service from its replicas, such as "1/1".
func serviceState(listed string) string {
	line, _, _ := strings.Cut(listed, "\n")
	var service struct{ Replicas string }
	if json.Unmarshal([]byte(line), &service) != nil {
		return "exited"
	}
	active, total, _ := strings.Cut(service.Replicas, "/")
	if php.Int(active) == php.Int(total) {
		return "running"
	}
	return "starting"
}
