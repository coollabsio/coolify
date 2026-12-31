package clusteradmin

import (
	"cmp"
	"errors"
	"strings"

	"app/internal/apiwrite"
	"app/internal/nodesetup"
	"app/internal/phpvalue"
	"app/internal/registrylogins"
	"app/models"
)

// SaveSettings is ManageNodeClusterSettings::updateSettings() and UpdateNodeCluster. in has the keys name, description,
// cidr, wireguard_interface and wireguard_port.
func SaveSettings(u *apiwrite.Unit, cluster *models.NodeCluster, in apiwrite.Input) (*models.NodeCluster, error) {
	var uniqueErr error
	taken := apiwrite.RuleFunc(func(_ *apiwrite.Validation, _ string, value any) []string {
		name := apiwrite.String(value)
		if name == "" {
			return nil
		}
		found, err := models.ExistsOwned[models.NodeCluster](u.Ctx, cluster.TeamID, "name=$2 AND id<>$3", name, cluster.ID)
		if err != nil {
			uniqueErr = err
			return nil
		}
		if found {
			return []string{"The :attribute has already been taken."}
		}
		return nil
	})
	err := check(in, nil,
		apiwrite.F("name", "required", "string", "max:255", taken),
		apiwrite.F("description", "nullable", "string", "max:1000"),
		apiwrite.F("cidr", "required", apiwrite.RuleFunc(nodesetup.ValidateCIDRRule)),
		apiwrite.F("wireguard_interface", "required", "regex:/^[a-zA-Z0-9_.-]{1,15}$/"),
		apiwrite.F("wireguard_port", "required", "integer", "between:1,65535"),
	)
	if err != nil || uniqueErr != nil {
		return nil, cmp.Or(err, uniqueErr)
	}
	locked, err := lockCluster(u, cluster.ID)
	if err != nil {
		return nil, err
	}
	name := in.Text("name")
	description := nullableText(in.Text("description"))
	cidrText := in.Text("cidr")
	parsed, err := nodesetup.ParseCIDR(cidrText)
	if err != nil {
		return nil, invalidField("cidr", err.Error())
	}
	cidr := parsed.String()
	iface := in.Text("wireguard_interface")
	port := apiwrite.Int(in.Get("wireguard_port"))
	if Activated(locked) {
		if cidr != locked.CIDR {
			return nil, invalidField("cidr", "This network setting cannot be changed on an active cluster.")
		}
		if iface != locked.WireGuardInterface {
			return nil, invalidField("wireguard_interface", "This network setting cannot be changed on an active cluster.")
		}
		if port != locked.WireGuardPort {
			return nil, invalidField("wireguard_port", "This network setting cannot be changed on an active cluster.")
		}
	}
	hasNodes, err := models.Exists[models.Node](u.Ctx, "node_cluster_id=$1", locked.ID)
	if err != nil {
		return nil, err
	}
	if cidr != locked.CIDR && hasNodes {
		return nil, invalidField("cidr", "Remove all servers from this cluster before changing its CIDR.")
	}
	if cidr != locked.CIDR {
		if err := nodesetup.CheckFree(u.Ctx, locked.TeamID, locked.ID, parsed); err != nil {
			if problem, ok := errors.AsType[*nodesetup.Problem](err); ok {
				return nil, invalidField(problem.Field, problem.Message)
			}
			return nil, err
		}
	}
	changes := apiwrite.M("name", name, "description", description, "cidr", cidr, "wireguard_interface", iface, "wireguard_port", port)
	if cidr != locked.CIDR || iface != locked.WireGuardInterface || port != locked.WireGuardPort {
		changes.Set("desired_revision", locked.DesiredRevision+1)
	}
	if err := models.Update(u.Ctx, locked, changes); err != nil {
		return nil, err
	}
	return locked, nil
}

func nullableText(text string) any {
	if phpvalue.Trim(text) == "" {
		return nil
	}
	return text
}

// SavePressurePolicy is ManageNodeClusterSettings::updatePressurePolicy().
func SavePressurePolicy(u *apiwrite.Unit, cluster *models.NodeCluster, in apiwrite.Input) (*models.NodeCluster, error) {
	if err := check(in, nil,
		apiwrite.F("cpu_pressure_threshold", "required", "integer", "between:1,100"),
		apiwrite.F("memory_pressure_threshold", "required", "integer", "between:1,100"),
		apiwrite.F("disk_pressure_threshold", "required", "integer", "between:1,100"),
		apiwrite.F("resource_stale_after_minutes", "required", "integer", "between:1,60"),
	); err != nil {
		return nil, err
	}
	locked, err := lockCluster(u, cluster.ID)
	if err != nil {
		return nil, err
	}
	err = models.Update(u.Ctx, locked, apiwrite.M(
		"cpu_pressure_threshold", apiwrite.Int(in.Get("cpu_pressure_threshold")),
		"memory_pressure_threshold", apiwrite.Int(in.Get("memory_pressure_threshold")),
		"disk_pressure_threshold", apiwrite.Int(in.Get("disk_pressure_threshold")),
		"resource_stale_after_minutes", apiwrite.Int(in.Get("resource_stale_after_minutes")),
	))
	return locked, err
}

// SaveFailover is ManageNodeClusterSettings::updateFailover().
func SaveFailover(u *apiwrite.Unit, cluster *models.NodeCluster, in apiwrite.Input) (*models.NodeCluster, error) {
	if err := check(in, nil,
		apiwrite.F("failover_delay_seconds", "required", "integer", "between:0,86400"),
		apiwrite.F("is_failover_paused", "required", "boolean"),
	); err != nil {
		return nil, err
	}
	locked, err := lockCluster(u, cluster.ID)
	if err != nil {
		return nil, err
	}
	err = models.Update(u.Ctx, locked, apiwrite.M(
		"failover_delay_seconds", apiwrite.Int(in.Get("failover_delay_seconds")),
		"is_failover_paused", in.Boolean("is_failover_paused", false),
	))
	return locked, err
}

var externalRepositoryRules = func() []any {
	rules := append([]any{"required"}, apiwrite.RulesOf("dockerImageNameRules()")[1:]...)
	return append(rules, "not_regex:/@/", `not_regex:/:[^\/]*$/`, "not_regex:/^localhost\\//")
}()

// SaveImageStorage is ManageNodeClusterSettings::updateImageStorage(). It returns true when the storage changed from
// an earlier choice. Images in the previous storage are not copied.
func SaveImageStorage(u *apiwrite.Unit, cluster *models.NodeCluster, in apiwrite.Input) (bool, error) {
	storage := in.Get("image_storage")
	external := storage == "external"
	repositoryRules := []any{"nullable"}
	if external {
		repositoryRules = externalRepositoryRules
	}
	messages := apiwrite.Messages{
		"image_repository.not_regex":                "Enter a repository without a tag or digest, outside the cluster, for example ghcr.io/acme/coolify-builds.",
		"attributes.image_storage":                  "image storage",
		"attributes.image_repository":               "repository",
		"attributes.image_registry_credential_uuid": "registry credential",
	}
	err := check(in, messages,
		apiwrite.F("image_storage", "required", "in:external,local"),
		apiwrite.F("image_repository", repositoryRules...),
		apiwrite.F("image_registry_credential_uuid", "nullable", "string"),
	)
	if err != nil {
		return false, err
	}
	var repository any
	var credentialID any
	if external {
		text := strings.TrimSpace(in.Text("image_repository"))
		repository = text
		if uuid := in.Text("image_registry_credential_uuid"); uuid != "" {
			credential, err := models.FirstOwned[models.RegistryCredential](u.Ctx, cluster.TeamID, "", "uuid=$2", uuid)
			if err != nil {
				return false, err
			}
			if credential == nil {
				return false, invalidField("image_registry_credential_uuid", "Select a registry credential of this team.")
			}
			if registry := registryFromImage(text); credential.Registry != registry {
				return false, invalidField("image_registry_credential_uuid", "This credential is for "+credential.Registry+", but the repository is in "+registry+".")
			}
			credentialID = credential.ID
		}
	}
	previous := cluster.ImageStorage
	locked, err := lockCluster(u, cluster.ID)
	if err != nil {
		return false, err
	}
	err = models.Update(u.Ctx, locked, apiwrite.M("image_storage", storage, "image_repository", repository, "image_registry_credential_id", credentialID))
	if err != nil {
		return false, err
	}
	changed := previous != nil && *previous != apiwrite.String(storage)
	return changed, nil
}

// registryFromImage is DockerRegistryLogins::registryFromImage().
func registryFromImage(image string) string {
	image = strings.TrimSpace(image)
	first, _, found := strings.Cut(image, "/")
	if image == "" || !found {
		return registrylogins.DockerHub
	}
	if strings.ContainsAny(first, ".:") || first == "localhost" {
		return registrylogins.Normalize(first)
	}
	return registrylogins.DockerHub
}
