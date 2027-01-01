package access

import (
	"net/http"
	"path"
	"strings"
)

// routeAbilities mirrors routes/api.php. Each middleware group is required.
// A comma separates alternatives in a single ApiAbility middleware.
func routeAbilities(r *http.Request) []string {
	// Laravel Go supplies the matched ServeMux pattern. Do not let a slash
	// encoded inside a parameter change the ability required by the route.
	_, uri, matched := strings.Cut(r.Pattern, " ")
	if !matched {
		uri = r.URL.Path
	}
	uri = strings.TrimPrefix(uri, "/api/v1/")
	is := func(pattern string) bool {
		ok, _ := path.Match(pattern, uri)
		return ok
	}

	switch r.Method {
	case http.MethodGet, http.MethodHead:
		switch {
		case uri == "disable", is("servers/*/validate"), is("*/*/secret-manager/keys"):
			return []string{"write"}
		case uri == "servers/import/check":
			return []string{"write", "deploy"}
		case is("servers/*/transfer"):
			return []string{"read,write"}
		case is("servers/*/registries"), is("applications/*/logs"), is("services/*/logs"), is("databases/*/logs"),
			is("applications/*/previews/*/logs"), is("cluster-applications/*/logs"), is("cluster-databases/*/logs"),
			is("services/*/applications/*/logs"), is("services/*/databases/*/logs"):
			return []string{"read:sensitive"}
		case uri == "deploy", deploymentControl(uri):
			return []string{"deploy"}
		default:
			return []string{"read"}
		}
	case http.MethodDelete:
		if is("config/links/*") {
			return []string{"write", "delete"}
		}
		if is("servers/*/registries/*") {
			return []string{"delete", "deploy"}
		}
		return []string{"delete"}
	case http.MethodPatch:
		switch {
		case uri == "settings/email":
			return []string{"write:sensitive"}
		case is("servers/*/log-drains"), is("servers/*/sentinel"), is("cluster-stacks/*/services/*"):
			return []string{"write", "deploy"}
		}
	case http.MethodPost:
		switch {
		case is("servers/*/exec"), is("applications/*/exec"):
			return []string{"terminal"}
		case is("environments/*/config/plan"):
			return []string{"read"}
		case is("services/*/applications/*/logs"):
			return []string{"read:sensitive"}
		case is("config/revisions/*/approve"), is("applications/*/move-to-cluster"), is("services/*/move-to-cluster"), is("databases/*/move-to-cluster"):
			return []string{"write", "deploy", "delete"}
		case uri == "servers/import", is("servers/*/docker-cleanup/run"),
			is("servers/*/registries"), is("servers/*/registries/*/check"),
			is("cluster-applications/*/move"), is("cluster-moves/*/move-back"),
			is("config/links/*/apply"), is("config/revisions/*/retry"),
			is("applications/*/previews/*/approve"), is("*/*/storages/*/backups/run"),
			is("cluster-applications/*/volume-backups/*/run"), is("cluster-databases/*/volume-backups/*/run"), is("cluster-stacks/*/volume-backups/*/run"), is("cluster-databases/*/backups/*/run"),
			is("cluster-databases/*/backups/*/executions/*/restore"):
			return []string{"write", "deploy"}
		case uri == "deploy", is("deployments/*/cancel"), is("servers/*/proxy/restart"),
			is("applications/*/rollback"), is("cluster-applications/*/deploy"), is("cluster-applications/*/rollback"), is("cluster-applications/*/start"),
			is("cluster-applications/*/stop"), is("cluster-applications/*/restart"),
			is("cluster-stacks/*/deploy"), is("cluster-stacks/*/start"), is("cluster-stacks/*/stop"), is("cluster-stacks/*/restart"),
			is("cluster-databases/*/start"), is("cluster-databases/*/stop"), is("cluster-databases/*/restart"), is("applications/*/destinations/*/deploy"),
			is("applications/*/previews"), is("cluster-applications/*/previews"), is("*/*/scheduled-tasks/*/execute"), deploymentControl(uri):
			return []string{"deploy"}
		}
	}
	return []string{"write"}
}

func deploymentControl(uri string) bool {
	parts := strings.Split(uri, "/")
	switch parts[len(parts)-1] {
	case "start", "restart", "stop":
		if len(parts) == 3 {
			return parts[0] == "applications" || parts[0] == "services" || parts[0] == "databases"
		}
		return len(parts) == 5 && parts[0] == "services" && (parts[2] == "applications" || parts[2] == "databases")
	}
	return false
}
