// Package isolation has the allow list for the capabilities, sysctls and security options of a container on a Node. Sentinel has the
// same list and refuses the rest. It does not know the role of a user, so Coolify checks the values that need a team admin.
package isolation

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
)

var (
	// userCapabilities are in the default set of Podman. Every user who can change the resource may add them.
	userCapabilities = []string{"CHOWN", "DAC_OVERRIDE", "FOWNER", "FSETID", "KILL", "NET_BIND_SERVICE", "SETFCAP", "SETGID", "SETPCAP", "SETUID", "SYS_CHROOT"}
	// adminCapabilities and adminSysctls need a team admin or owner.
	adminCapabilities = []string{"NET_ADMIN", "NET_RAW", "SYS_PTRACE", "SYS_NICE", "SYS_RESOURCE", "IPC_LOCK"}

	userSysctls = []string{
		"net.core.somaxconn", "net.ipv4.ip_local_port_range", "net.ipv4.tcp_syncookies", "net.ipv4.ping_group_range",
		"net.ipv4.ip_unprivileged_port_start", "net.ipv4.tcp_keepalive_time", "net.ipv4.tcp_keepalive_intvl",
		"net.ipv4.tcp_keepalive_probes", "net.ipv4.tcp_fin_timeout", "kernel.shm_rmid_forced",
	}
	adminSysctls          = []string{"net.ipv4.ip_forward"}
	adminInterfaceSysctls = regexp.MustCompile(`^net\.ipv4\.conf\.(all|default|[a-z0-9]{1,15})\.(src_valid_mark|forwarding)$|^net\.ipv6\.conf\.(all|default|[a-z0-9]{1,15})\.forwarding$`)
	sysctlValue           = regexp.MustCompile(`^[0-9]{1,10}( [0-9]{1,10})?$`)

	linuxCapabilities = []string{
		"AUDIT_CONTROL", "AUDIT_READ", "AUDIT_WRITE", "BLOCK_SUSPEND", "BPF", "CHECKPOINT_RESTORE", "CHOWN",
		"DAC_OVERRIDE", "DAC_READ_SEARCH", "FOWNER", "FSETID", "IPC_LOCK", "IPC_OWNER", "KILL", "LEASE",
		"LINUX_IMMUTABLE", "MAC_ADMIN", "MAC_OVERRIDE", "MKNOD", "NET_ADMIN", "NET_BIND_SERVICE", "NET_BROADCAST",
		"NET_RAW", "PERFMON", "SETFCAP", "SETGID", "SETPCAP", "SETUID", "SYSLOG", "SYS_ADMIN", "SYS_BOOT",
		"SYS_CHROOT", "SYS_MODULE", "SYS_NICE", "SYS_PACCT", "SYS_PTRACE", "SYS_RAWIO", "SYS_RESOURCE", "SYS_TIME",
		"SYS_TTY_CONFIG", "WAKE_ALARM",
	}
	noNewPrivileges = []string{"no-new-privileges", "no-new-privileges:true", "no-new-privileges=true"}
)

const maxCapAdd, maxCapDrop, maxSysctls = 32, 64, 16

// Sysctl is a kernel setting of the network or IPC namespace of the container.
type Sysctl struct{ Name, Value string }

// Values are the options as the user wrote them, with their variables resolved.
type Values struct {
	CapAdd, CapDrop, SecurityOpt []string
	Sysctls                      []Sysctl
}

// Parse checks the values and adds them to options as "cap_drop", "cap_add", "no_new_privileges" and "sysctls". An error follows the
// subject, for example "uses cap_add SYS_ADMIN, which …". Values for an admin are allowed: the caller checks them with AdminValues.
func Parse(values Values, options *apiwrite.Map) error {
	var drop, add []string
	for _, capability := range values.CapDrop {
		name := normal(capability)
		if name != "ALL" && !slices.Contains(linuxCapabilities, name) {
			return fmt.Errorf("uses cap_drop %s, which is not a Linux capability", capability)
		}
		if !slices.Contains(drop, name) {
			drop = append(drop, name)
		}
	}
	for _, capability := range values.CapAdd {
		name := normal(capability)
		if !slices.Contains(userCapabilities, name) && !slices.Contains(adminCapabilities, name) {
			return fmt.Errorf("uses cap_add %s, which Nodes do not allow, because it gives the container too much control of its server. Allowed: %s, %s (the last six need a team admin)",
				capability, strings.Join(userCapabilities, ", "), strings.Join(adminCapabilities, ", "))
		}
		if slices.Contains(drop, name) {
			return fmt.Errorf("has %s in cap_add and in cap_drop", name)
		}
		if !slices.Contains(add, name) {
			add = append(add, name)
		}
	}
	for _, value := range values.SecurityOpt {
		if !slices.Contains(noNewPrivileges, strings.ToLower(value)) {
			return fmt.Errorf("uses security_opt %s, which Nodes do not allow. Only no-new-privileges is allowed, because other values lower the isolation of the container", value)
		}
	}
	var sysctls []any
	seen := map[string]bool{}
	for _, sysctl := range values.Sysctls {
		switch {
		case !slices.Contains(userSysctls, sysctl.Name) && !adminSysctl(sysctl.Name):
			return fmt.Errorf("uses sysctls %s, which Nodes do not allow. Allowed: %s, %s, and the forwarding and src_valid_mark sysctls of an interface (net.ipv4.ip_forward and the sysctls of an interface need a team admin)",
				sysctl.Name, strings.Join(userSysctls, ", "), strings.Join(adminSysctls, ", "))
		case !sysctlValue.MatchString(sysctl.Value):
			return fmt.Errorf("uses sysctls %s without a value of one or two numbers, like %s=1", sysctl.Name, sysctl.Name)
		case seen[sysctl.Name]:
			return fmt.Errorf("sets sysctls %s more than once", sysctl.Name)
		}
		seen[sysctl.Name] = true
		sysctls = append(sysctls, apiwrite.M("name", sysctl.Name, "value", sysctl.Value))
	}
	switch {
	case len(add) > maxCapAdd:
		return fmt.Errorf("uses cap_add more than %d times", maxCapAdd)
	case len(drop) > maxCapDrop:
		return fmt.Errorf("uses cap_drop more than %d times", maxCapDrop)
	case len(sysctls) > maxSysctls:
		return fmt.Errorf("uses sysctls more than %d times", maxSysctls)
	}
	if len(drop) > 0 {
		options.Set("cap_drop", drop)
	}
	if len(add) > 0 {
		options.Set("cap_add", add)
	}
	if len(values.SecurityOpt) > 0 {
		options.Set("no_new_privileges", true)
	}
	if len(sysctls) > 0 {
		options.Set("sysctls", sysctls)
	}
	return nil
}

// AdminValues are the values that only a team admin or owner may set, change or deploy, for example "--cap-add NET_ADMIN". options is
// the result of Parse, also after it was stored as JSON.
func AdminValues(options *apiwrite.Map) []string {
	if options == nil {
		return nil
	}
	var values []string
	for _, name := range Strings(options.Get("cap_add")) {
		if slices.Contains(adminCapabilities, normal(name)) {
			values = append(values, "--cap-add "+name)
		}
	}
	sysctls, _ := options.Get("sysctls").([]any)
	for _, item := range sysctls {
		if sysctl, ok := item.(*apiwrite.Map); ok && adminSysctl(apiwrite.String(sysctl.Get("name"))) {
			values = append(values, "--sysctl "+apiwrite.String(sysctl.Get("name")))
		}
	}
	return values
}

// Refusal is the text for a user who is not an admin, or empty when the options have no value for an admin.
func Refusal(options *apiwrite.Map, subject string) string {
	values := AdminValues(options)
	if len(values) == 0 {
		return ""
	}
	return subject + " uses " + strings.Join(values, ", ") + ", which only a team admin or owner can set, change, or deploy. They give the container more control of the network or the processes of its server."
}

// Strings reads a list of texts, also from decoded JSON.
func Strings(value any) []string {
	if list, ok := value.([]string); ok {
		return list
	}
	items, _ := value.([]any)
	list := make([]string, len(items))
	for i, item := range items {
		list[i] = apiwrite.String(item)
	}
	return list
}

func adminSysctl(name string) bool {
	return slices.Contains(adminSysctls, name) || adminInterfaceSysctls.MatchString(name)
}

// normal is a capability name in upper case and without "CAP_".
func normal(name string) string {
	return strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(name)), "CAP_")
}
