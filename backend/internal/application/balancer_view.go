package application

import "app/internal/phpvalue"

// Strategy is one choice of App\Enums\LoadBalancerStrategy.
type Strategy struct{ Value, Label, Description string }

// Strategies are the cases of LoadBalancerStrategy in the order of PHP.
var Strategies = []Strategy{
	{"round_robin", "Round robin", "Each replica in turn."},
	{"least_connections", "Least connections", "The replica with the fewest open requests."},
	{"least_time", "Fastest response", "The replica that answers fastest."},
	{"client_ip", "Client IP", "The IP address of the visitor picks the replica."},
}

// BalancerUnavailable is ApplicationLoadBalancer::unavailableReason(), "" without a reason.
func (a *Application) BalancerUnavailable() (string, error) {
	if a.Raw("build_pack") == "dockercompose" {
		return "Set the load balancer of a Compose service with Traefik or Caddy labels in the Compose file.", nil
	}
	if reason, err := a.ReplicasUnavailable(); err != nil || reason != "" {
		return "The load balancer shares the requests between replicas, and this application cannot use replicas.", err
	}
	if a.Server.ProxyType != "TRAEFIK" && a.Server.ProxyType != "CADDY" {
		return "The load balancer needs Traefik or Caddy as the proxy of the server.", nil
	}
	if a.Settings.Raw("is_container_label_readonly_enabled") == false {
		return "Container labels are managed manually for this application. Switch label management back to Coolify, or add the load balancer labels yourself.", nil
	}
	return "", nil
}

// SupportsStickyMaxAge is ApplicationLoadBalancer::supportsStickySessionMaxAge().
func (a *Application) SupportsStickyMaxAge() bool {
	switch a.Server.ProxyType {
	case "TRAEFIK":
		return a.Server.traefik != "" && phpvalue.CompareVersions(a.Server.traefik, "3.0") >= 0
	case "CADDY":
		return a.Server.caddy(10)
	}
	return false
}
