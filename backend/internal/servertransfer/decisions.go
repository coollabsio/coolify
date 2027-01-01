package servertransfer

import (
	_ "embed"
	"encoding/json"
	"slices"
	"strings"
	"sync"
)

// decisions.json has the transfer decision for every model and column, as in
// ServerTransferCoverage.php. ServerTransferGoDecisionsTest fails for a new one.
//
//go:embed decisions.json
var decisionsJSON []byte

type decision struct {
	Columns  []string
	Fillable []string
	LeftOut  []string `json:"left_out"`
}

var decisions = sync.OnceValue(func() map[string]decision {
	var file struct{ Transferred map[string]decision }
	if err := json.Unmarshal(decisionsJSON, &file); err != nil {
		panic(err)
	}
	return file.Transferred
})

func decisionOf(kind string) decision {
	d, ok := decisions()[kind]
	if !ok {
		panic("no transfer decision for " + kind)
	}
	return d
}

func (d decision) has(column string) bool { return slices.Contains(d.Columns, column) }

// neverExported are the columns that the target sets itself for every model.
var neverExported = []string{"id", "created_at", "updated_at", "deleted_at"}

// attributes are the columns in the `attributes` object of a record: the
// fillable ones, and the hidden or guarded ones that the exporter adds.
func attributes(kind string) []string {
	d := decisionOf(kind)
	skipped, added := []string{}, []string{}
	switch {
	case kind == "application":
		skipped = []string{"environment_id", "destination_id", "destination_type", "source_id", "source_type", "private_key_id",
			"additional_servers_count", "additional_networks_count", "server_status"}
		added = []string{"http_basic_auth_password", "git_https_password", "manual_webhook_secret_github", "manual_webhook_secret_gitlab",
			"manual_webhook_secret_bitbucket", "manual_webhook_secret_gitea", "dockerfile", "docker_compose", "docker_compose_raw",
			"custom_labels", "is_maintenance_enabled", "maintenance_page", "config_key"}
	case kind == "service":
		skipped = []string{"environment_id", "destination_id", "destination_type", "server_id"}
		added = []string{"config_key", "config_meta", "docker_compose", "docker_compose_raw", "is_maintenance_enabled", "maintenance_page", "include_coolify_default_variables"}
	case kind == "service_application", kind == "service_database":
		skipped = []string{"service_id", "application_id"}
	default: // The standalone databases.
		skipped = []string{"environment_id", "destination_id", "destination_type"}
		added = []string{"config_key"}
		for _, column := range d.Columns {
			if strings.Contains(column, "password") {
				added = append(added, column)
			}
		}
		added = append(added, "include_coolify_default_variables")
	}
	list := []string{}
	for i, field := range slices.Concat(d.Fillable, added) {
		hidden := i >= len(d.Fillable)
		if d.has(field) && !slices.Contains(list, field) && (hidden || !slices.Contains(neverExported, field) && !slices.Contains(skipped, field)) {
			list = append(list, field)
		}
	}
	return list
}
