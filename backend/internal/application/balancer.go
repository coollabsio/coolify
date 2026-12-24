package application

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/phpvalue"
)

// strategy is one case of App\Enums\LoadBalancerStrategy.
type strategy struct{ label, traefik, minimumTraefik, caddy string }

var strategies = map[string]strategy{
	"round_robin":       {label: "Round robin", caddy: "round_robin"},
	"least_connections": {"Least connections", "p2c", "3.4", "least_conn"},
	"least_time":        {"Fastest response", "leasttime", "3.6", ""},
	"client_ip":         {"Client IP", "hrw", "3.6", "client_ip_hash"},
}

// ReplicasUnavailable is Application::replicasUnavailableReason(), "" without a reason.
func (a *Application) ReplicasUnavailable() (string, error) {
	if a.Raw("build_pack") == "dockercompose" {
		return "Set deploy.replicas for a service in the Compose file.", nil
	}
	if a.Server.Swarm {
		return "Set the replicas of a Swarm server on the Swarm page.", nil
	}
	if a.Exists {
		found, err := a.unit.Exists("additional_destinations a JOIN servers s ON s.id=a.server_id WHERE a.application_id=$1 AND s.deleted_at IS NULL", a.ID())
		if err != nil || found {
			return "Replicas run on one server. Remove the additional servers to use replicas.", err
		}
	}
	switch {
	case a.Raw("ports_mappings") != nil:
		return "Only one container can publish a host port. Remove the port mappings to use replicas.", nil
	case a.setting("is_consistent_container_name_enabled"):
		return "Replicas cannot share one container name. Turn off the consistent container name to use replicas.", nil
	case strings.Contains(a.Text("custom_docker_run_options"), "--ip"):
		return "Replicas cannot share one IP address. Remove the custom IP address to use replicas.", nil
	}
	return "", nil
}

// StrategyUnavailable is ApplicationLoadBalancer::strategyUnavailableReason().
func (a *Application) StrategyUnavailable(name string) string {
	wanted := strategies[name]
	switch {
	case a.Server.ProxyType == "CADDY" && wanted.caddy == "":
		return "Caddy cannot pick the fastest replica."
	case a.Server.ProxyType != "TRAEFIK" || wanted.minimumTraefik == "":
		return ""
	case a.Server.traefik == "":
		return "Needs Traefik " + wanted.minimumTraefik + " or newer. Coolify does not know the Traefik version of this server yet."
	case phpvalue.CompareVersions(a.Server.traefik, wanted.minimumTraefik) < 0:
		return "Needs Traefik " + wanted.minimumTraefik + " or newer. This server runs Traefik " + a.Server.traefik + "."
	}
	return ""
}

// BalancerNotice is ApplicationLoadBalancer::fallbackNotice(), "" without one.
func (a *Application) BalancerNotice() (string, error) {
	if a.Server.ProxyType != "TRAEFIK" && a.Server.ProxyType != "CADDY" || a.Settings.Raw("is_container_label_readonly_enabled") == false {
		return "", nil
	}
	if reason, err := a.ReplicasUnavailable(); err != nil || reason != "" {
		return "", err
	}
	name := a.Text("load_balancer_strategy")
	reason := a.StrategyUnavailable(name)
	if reason == "" {
		return "", nil
	}
	return "Balancing the replicas with round robin instead of " + strategies[name].label + ". " + reason, nil
}

// balancerOptions are traefikOptions() and caddyOptions().
func (a *Application) balancerOptions() (traefik, caddy []compose.Option, err error) {
	if apiwrite.Int(a.Get("replicas")) <= 1 || a.Settings.Raw("is_container_label_readonly_enabled") == false ||
		a.Server.ProxyType != "TRAEFIK" && a.Server.ProxyType != "CADDY" {
		return nil, nil, nil
	}
	if reason, err := a.ReplicasUnavailable(); err != nil || reason != "" {
		return nil, nil, err
	}
	name := a.Text("load_balancer_strategy")
	if a.StrategyUnavailable(name) != "" {
		name = "round_robin"
	}
	effective := strategies[name]
	sticky := apiwrite.Bool(a.Get("is_sticky_session_enabled")) && name != "client_ip"
	cookie, maxAge := a.Text("sticky_session_cookie_name"), a.Text("sticky_session_max_age")
	add := func(list *[]compose.Option, name, value string) {
		if apiwrite.Bool(value) {
			*list = append(*list, compose.Option{Name: name, Value: value})
		}
	}
	if a.Server.ProxyType == "TRAEFIK" {
		add(&traefik, "strategy", effective.traefik)
		if sticky {
			add(&traefik, "sticky.cookie", "true")
			add(&traefik, "sticky.cookie.name", cookie)
			add(&traefik, "sticky.cookie.httponly", "true")
			if a.Server.traefik != "" && phpvalue.CompareVersions(a.Server.traefik, "3.0") >= 0 {
				add(&traefik, "sticky.cookie.maxage", maxAge)
			}
		}
		return traefik, nil, nil
	}
	if !sticky {
		return nil, []compose.Option{{Name: "lb_policy", Value: effective.caddy}}, nil
	}
	add(&caddy, "lb_policy", "cookie "+cookie)
	add(&caddy, "lb_policy.fallback", effective.caddy)
	if a.Server.caddy(10) && apiwrite.Bool(maxAge) {
		add(&caddy, "lb_policy.max_age", maxAge+"s")
	}
	return nil, caddy, nil
}
