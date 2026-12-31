// Package clusters has the REST API routes of the clusters: their settings, servers, firewall rules, network and
// Sentinel upgrades. The two read routes of /clusters are in handlers/api/nodes.
package clusters

import (
	"errors"
	"net/http"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusteradmin"
	"app/internal/clusternode"
	"app/internal/nodenetwork"
	"app/internal/nodesetup"
	"app/internal/phpvalue"
	"app/models"
)

const slowTime = 30 * time.Minute

func findCluster(c *apiwrite.Call) (*models.NodeCluster, error) {
	cluster, err := models.FirstOwned[models.NodeCluster](c.Ctx, c.P.TeamID, "", "uuid=$2", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if cluster == nil || !clusternode.View(c.P) {
		return nil, apiwrite.NotFound("Cluster")
	}
	return cluster, nil
}

// waiting ends the transaction before the handler waits for a server, and keeps the connection of the client open.
func waiting(c *apiwrite.Call) error {
	c.SlowReply(slowTime)
	return c.Commit()
}

func authorizeUpdate(c *apiwrite.Call) error {
	if !c.P.Admin {
		return apiwrite.Denied("")
	}
	return nil
}

func answer(err error) error {
	if invalid, ok := errors.AsType[*clusteradmin.Invalid](err); ok {
		errs := apiwrite.NewErrors()
		for _, item := range invalid.Errors {
			errs.Add(item.Field, item.Message)
		}
		return apiwrite.Invalid(errs)
	}
	if refusal, ok := errors.AsType[clusteradmin.Refusal](err); ok {
		return apiwrite.FailMessage(http.StatusBadRequest, string(refusal))
	}
	return err
}

func validate(in apiwrite.Input, allowed []string, fields ...apiwrite.FieldRules) error {
	errs := in.Validate(apiwrite.APIMessages(nil), fields...).Extra(in, allowed...)
	if errs.Any() {
		return apiwrite.Invalid(errs)
	}
	return nil
}

// Store is POST /clusters.
func Store(c *apiwrite.Call) (*apiwrite.Response, error) {
	if err := c.AuthorizeAdmin(""); err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	var uniqueErr error
	taken := apiwrite.RuleFunc(func(_ *apiwrite.Validation, _ string, value any) []string {
		name := apiwrite.String(value)
		if name == "" {
			return nil
		}
		found, err := models.ExistsOwned[models.NodeCluster](c.Ctx, c.P.TeamID, "name=$2", name)
		if err != nil {
			uniqueErr = err
			return nil
		}
		if found {
			return []string{"The :attribute has already been taken."}
		}
		return nil
	})
	err = validate(in, []string{"name", "description", "cidr"},
		apiwrite.F("name", "required", "string", "max:255", taken),
		apiwrite.F("description", "nullable", "string", "max:1000"),
		apiwrite.F("cidr", "nullable", "string", "max:64", apiwrite.RuleFunc(nodesetup.ValidateCIDRRule)),
	)
	if err != nil || uniqueErr != nil {
		if uniqueErr != nil {
			return nil, uniqueErr
		}
		return nil, err
	}
	var description, cidr *string
	if text := in.Text("description"); phpvalue.Filled(text) {
		description = &text
	}
	if text := in.Text("cidr"); phpvalue.Filled(text) {
		cidr = &text
	}
	var cluster *models.NodeCluster
	err = c.Block("node-cluster:cidr-allocation", 10*time.Second, 5*time.Second, func() error {
		created, err := nodesetup.CreateCluster(c.Unit, c.P.TeamID, c.P.UserID, in.Text("name"), description, cidr)
		if problem, ok := errors.AsType[*nodesetup.Problem](err); ok {
			return apiwrite.InvalidField(problem.Field, problem.Message)
		}
		cluster = created
		return err
	})
	if errors.Is(err, apiwrite.ErrLockTimeout) {
		return nil, apiwrite.FailMessage(http.StatusBadRequest, "Another cluster is being created. Try again.")
	}
	if err != nil {
		return nil, err
	}
	if err := c.Audit("api.cluster.created", apiwrite.M("team_id", c.P.TeamID, "cluster_uuid", cluster.UUID, "cluster_name", cluster.Name)); err != nil {
		return nil, err
	}
	body, err := clusterResponse(c, cluster)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(http.StatusCreated, body)
}

// Update is PATCH /clusters/{uuid}.
func Update(c *apiwrite.Call) (*apiwrite.Response, error) {
	cluster, err := findCluster(c)
	if err != nil {
		return nil, err
	}
	if err := authorizeUpdate(c); err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	allowed := []string{"name", "description", "cidr", "wireguard_interface", "wireguard_port", "cpu_pressure_threshold",
		"memory_pressure_threshold", "disk_pressure_threshold", "resource_stale_after_minutes",
		"image_storage", "image_repository", "image_registry_credential_uuid"}
	err = validate(in, allowed,
		apiwrite.F("name", "sometimes", "string", "max:255"),
		apiwrite.F("description", "sometimes", "nullable", "string", "max:1000"),
		apiwrite.F("cidr", "sometimes", "string"),
		apiwrite.F("wireguard_interface", "sometimes", "string"),
		apiwrite.F("wireguard_port", "sometimes", "integer"),
		apiwrite.F("cpu_pressure_threshold", "sometimes", "integer"),
		apiwrite.F("memory_pressure_threshold", "sometimes", "integer"),
		apiwrite.F("disk_pressure_threshold", "sometimes", "integer"),
		apiwrite.F("resource_stale_after_minutes", "sometimes", "integer"),
		apiwrite.F("image_storage", "sometimes", "string"),
		apiwrite.F("image_repository", "sometimes", "nullable", "string"),
		apiwrite.F("image_registry_credential_uuid", "sometimes", "nullable", "string"),
	)
	if err != nil {
		return nil, err
	}
	if len(in.Keys()) == 0 {
		return nil, apiwrite.FailMessage(http.StatusUnprocessableEntity, "At least one field must be provided.")
	}
	hasAny := func(names ...string) bool {
		for _, name := range names {
			if in.Has(name) {
				return true
			}
		}
		return false
	}
	if hasAny("name", "description", "cidr", "wireguard_interface", "wireguard_port") {
		var description any
		if cluster.Description != nil {
			description = *cluster.Description
		}
		if in.Has("description") {
			if text := in.Text("description"); phpvalue.Filled(text) {
				description = text
			} else {
				description = nil
			}
		}
		values := apiwrite.Input{Map: apiwrite.M(
			"name", valueOr(in, "name", cluster.Name),
			"description", description,
			"cidr", valueOr(in, "cidr", cluster.CIDR),
			"wireguard_interface", valueOr(in, "wireguard_interface", cluster.WireGuardInterface),
			"wireguard_port", valueOr(in, "wireguard_port", cluster.WireGuardPort),
		)}
		updated, err := clusteradmin.SaveSettings(c.Unit, cluster, values)
		if err != nil {
			return nil, answer(err)
		}
		cluster = updated
		if err := c.Commit(); err != nil {
			return nil, err
		}
	}
	if hasAny("cpu_pressure_threshold", "memory_pressure_threshold", "disk_pressure_threshold", "resource_stale_after_minutes") {
		values := apiwrite.Input{Map: apiwrite.M(
			"cpu_pressure_threshold", valueOr(in, "cpu_pressure_threshold", cluster.CPUPressureThreshold),
			"memory_pressure_threshold", valueOr(in, "memory_pressure_threshold", cluster.MemoryPressureThreshold),
			"disk_pressure_threshold", valueOr(in, "disk_pressure_threshold", cluster.DiskPressureThreshold),
			"resource_stale_after_minutes", valueOr(in, "resource_stale_after_minutes", cluster.ResourceStaleAfterMinutes),
		)}
		updated, err := clusteradmin.SavePressurePolicy(c.Unit, cluster, values)
		if err != nil {
			return nil, answer(err)
		}
		cluster = updated
		if err := c.Commit(); err != nil {
			return nil, err
		}
	}
	if hasAny("image_storage", "image_repository", "image_registry_credential_uuid") {
		var storage, repository, credential any
		if cluster.ImageStorage != nil {
			storage = *cluster.ImageStorage
		}
		if cluster.ImageRepository != nil {
			repository = *cluster.ImageRepository
		}
		if cluster.ImageRegistryCredentialID != nil {
			found, err := models.FirstOwned[models.RegistryCredential](c.Ctx, cluster.TeamID, "", "id=$2", *cluster.ImageRegistryCredentialID)
			if err != nil {
				return nil, err
			}
			if found != nil {
				credential = found.UUID
			}
		}
		if in.Has("image_storage") {
			storage = in.Get("image_storage")
		}
		if in.Has("image_repository") {
			repository = in.Get("image_repository")
		}
		if in.Has("image_registry_credential_uuid") {
			credential = in.Get("image_registry_credential_uuid")
		}
		values := apiwrite.Input{Map: apiwrite.M("image_storage", storage, "image_repository", repository, "image_registry_credential_uuid", credential)}
		if _, err := clusteradmin.SaveImageStorage(c.Unit, cluster, values); err != nil {
			return nil, answer(err)
		}
		reloaded, err := models.First[models.NodeCluster](c.Ctx, "", "id=$1", cluster.ID)
		if err != nil {
			return nil, err
		}
		if reloaded != nil {
			cluster = reloaded
		}
	}
	fields := make([]any, len(in.Keys()))
	for i, key := range in.Keys() {
		fields[i] = key
	}
	if err := c.Audit("api.cluster.updated", apiwrite.M("team_id", cluster.TeamID, "cluster_uuid", cluster.UUID, "fields", fields)); err != nil {
		return nil, err
	}
	body, err := clusterResponse(c, cluster)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(http.StatusOK, body)
}

func valueOr(in apiwrite.Input, key string, fallback any) any {
	if in.Has(key) {
		return in.Get(key)
	}
	return fallback
}

// Destroy is DELETE /clusters/{uuid}.
func Destroy(c *apiwrite.Call) (*apiwrite.Response, error) {
	cluster, err := findCluster(c)
	if err != nil {
		return nil, err
	}
	if err := authorizeUpdate(c); err != nil {
		return nil, err
	}
	if err := waiting(c); err != nil {
		return nil, err
	}
	if err := clusteradmin.DeleteCluster(c.Ctx, c.Acting(), clusternode.Link(), cluster); err != nil {
		return nil, answer(err)
	}
	if err := c.Audit("api.cluster.deleted", apiwrite.M("team_id", cluster.TeamID, "cluster_uuid", cluster.UUID, "cluster_name", cluster.Name)); err != nil {
		return nil, err
	}
	return apiwrite.Message(http.StatusOK, "Cluster deleted.")
}

func clusterResponse(c *apiwrite.Call, cluster *models.NodeCluster) (*apiwrite.Map, error) {
	nodes, err := models.List[models.Node](c.Ctx, "id", "node_cluster_id=$1", cluster.ID)
	if err != nil {
		return nil, err
	}
	var credential any
	if cluster.ImageRegistryCredentialID != nil {
		found, err := models.FirstOwned[models.RegistryCredential](c.Ctx, cluster.TeamID, "", "id=$2", *cluster.ImageRegistryCredentialID)
		if err != nil {
			return nil, err
		}
		if found != nil {
			credential = found.UUID
		}
	}
	servers := make([]any, len(nodes))
	for i, node := range nodes {
		servers[i] = apiwrite.M("uuid", node.UUID, "name", node.Name, "role", node.Role,
			"is_ingress", node.IsIngress, "is_builder", node.IsBuilder, "is_usable", node.IsUsable)
	}
	_, base := nodenetwork.GeneratedDomain(cluster, nodes)
	return apiwrite.M(
		"uuid", cluster.UUID, "name", cluster.Name, "description", cluster.Description, "cidr", cluster.CIDR,
		"network_status", cluster.NetworkStatus, "last_reconciled_at", models.JSONTime(cluster.LastReconciledAt),
		"wireguard_interface", cluster.WireGuardInterface, "wireguard_port", cluster.WireGuardPort,
		"cpu_pressure_threshold", cluster.CPUPressureThreshold, "memory_pressure_threshold", cluster.MemoryPressureThreshold,
		"disk_pressure_threshold", cluster.DiskPressureThreshold, "resource_stale_after_minutes", cluster.ResourceStaleAfterMinutes,
		"image_storage", cluster.ImageStorage, "image_repository", cluster.ImageRepository, "image_registry_credential_uuid", credential,
		"generated_domain_base", phpvalue.OrNil(base), "servers", servers,
		"created_at", models.JSONTime(cluster.CreatedAt), "updated_at", models.JSONTime(cluster.UpdatedAt),
	), nil
}
