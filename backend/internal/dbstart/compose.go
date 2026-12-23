package dbstart

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Match Symfony YAML scalar styles and preserve insertion order. The golden
// contract includes file bytes, so equivalent YAML with reordered keys fails.
func yamlString(text string) string {
	if strings.ContainsAny(text, "\n\r\t") {
		return strconv.Quote(text)
	}
	_, parseErr := strconv.ParseFloat(text, 64)
	switch strings.ToLower(text) {
	case "", "null", "~", "true", "false", "y", "n", "yes", "no", "on", "off", ".inf", ".nan", "...":
	default:
		if parseErr != nil && !strings.ContainsAny(text, " '\":{}[],&*#?") && !strings.ContainsAny(text[:1], "-?|<>=!%@`") {
			return text
		}
	}
	single := "'" + strings.ReplaceAll(text, "'", "''") + "'"
	if double := strconv.Quote(text); len(double) < len(single) {
		return double
	}
	return single
}

var spaces = regexp.MustCompile(`[\s_-]+`)

func slug(text string) string {
	return strings.Trim(spaces.ReplaceAllString(strings.ToLower(text), "-"), "-")
}

type yamlFile struct{ strings.Builder }

func (f *yamlFile) line(depth int, text string) {
	f.WriteString(strings.Repeat("    ", depth))
	f.WriteString(text)
	f.WriteByte('\n')
}

func (f *yamlFile) list(depth int, key string, values []string) {
	f.line(depth, key+":")
	for _, value := range values {
		f.line(depth+1, "- "+yamlString(value))
	}
}

func (f *yamlFile) command(v any) {
	switch c := v.(type) {
	case string:
		f.line(2, "command: "+yamlString(c))
	case []string:
		f.list(2, "command", c)
	}
}

func (p *plan) compose(fixture map[string]any) string {
	project, _ := fixture["project"].(map[string]any)
	server, _ := fixture["server"].(map[string]any)
	name, _ := project["name"].(string)
	environment, _ := project["environment"].(string)
	if environment == "" {
		environment = "production"
	}
	ip, _ := server["ip"].(string)
	env := append(p.env, "COOLIFY_RESOURCE_UUID="+p.uuid, "COOLIFY_CONTAINER_NAME="+p.uuid)
	if p.db["include_coolify_default_variables"] != false {
		env = append(env, "COOLIFY_APP_NAME="+p.value("name"), "COOLIFY_PROJECT_NAME="+name, "COOLIFY_ENVIRONMENT_NAME="+environment, "COOLIFY_SERVER_IP="+ip)
	}

	var f yamlFile
	f.line(0, "services:")
	f.line(1, yamlString(p.uuid)+":")
	f.line(2, "image: "+yamlString(p.image))
	sql := p.kind == "postgresql" || p.kind == "mysql" || p.kind == "mariadb"
	if !sql {
		f.command(p.command)
	}
	f.line(2, "container_name: "+yamlString(p.uuid))
	f.list(2, "environment", env)
	f.line(2, "restart: unless-stopped")
	f.list(2, "networks", []string{p.network})
	if p.kind == "clickhouse" {
		f.line(2, "ulimits:")
		f.line(3, "nofile:")
		f.line(4, "soft: 262144")
		f.line(4, "hard: 262144")
	}
	resource := slug(p.value("name"))
	f.list(2, "labels", []string{"coolify.managed=true", "coolify.type=database", "coolify.databaseUuid=" + p.uuid, "coolify.resourceName=" + resource, "coolify.serviceName=" + resource, "coolify.projectName=" + slug(name), "coolify.environmentName=" + slug(environment), "coolify.database.subType=standalone-" + p.kind})
	if p.db["health_check_enabled"] != false {
		f.line(2, "healthcheck:")
		f.list(3, "test", p.health)
		f.line(3, "interval: "+p.option("health_check_interval", "15")+"s")
		f.line(3, "timeout: "+p.option("health_check_timeout", "5")+"s")
		f.line(3, "retries: "+p.option("health_check_retries", "5"))
		f.line(3, "start_period: "+p.option("health_check_start_period", "5")+"s")
	}
	f.line(2, "mem_limit: "+yamlString(p.option("limits_memory", "0")))
	f.line(2, "memswap_limit: "+yamlString(p.option("limits_memory_swap", "0")))
	f.line(2, "mem_swappiness: "+p.option("limits_memory_swappiness", "60"))
	f.line(2, "mem_reservation: "+yamlString(p.option("limits_memory_reservation", "0")))
	cpu := p.option("limits_cpus", "0")
	if !strings.Contains(cpu, ".") {
		cpu += ".0"
	}
	f.line(2, "cpus: "+cpu)
	f.line(2, "cpu_shares: "+p.option("limits_cpu_shares", "1024"))
	if cpuset := p.value("limits_cpuset"); cpuset != "" {
		f.line(2, "cpuset: "+yamlString(cpuset))
	}
	if ports := p.value("ports_mappings"); ports != "" {
		f.list(2, "ports", strings.Split(ports, ","))
	}
	f.list(2, "volumes", p.volumes)
	for _, b := range p.binds {
		f.line(3, "-")
		f.line(4, "type: bind")
		f.line(4, "source: "+yamlString(b.source))
		f.line(4, "target: "+yamlString(b.target))
		f.line(4, "read_only: "+strconv.FormatBool(b.readOnly))
	}
	if sql {
		f.command(p.command)
	}
	f.line(0, "networks:")
	f.line(1, yamlString(p.network)+":")
	f.line(2, "external: true")
	f.line(2, "name: "+yamlString(p.network))
	f.line(2, "attachable: true")
	f.line(0, "volumes:")
	for _, volume := range p.volumes {
		name, _, _ := strings.Cut(volume, ":")
		if strings.HasPrefix(name, "/") {
			continue
		}
		f.line(1, yamlString(name)+":")
		f.line(2, "name: "+yamlString(name))
		f.line(2, "external: false")
	}
	return f.String()
}

func (p *plan) option(key, fallback string) string {
	if value := p.db[key]; value != nil {
		return fmt.Sprint(value)
	}
	return fallback
}
