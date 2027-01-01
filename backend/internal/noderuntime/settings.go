package noderuntime

import (
	"context"
	"database/sql"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/isolation"
	"app/internal/phpvalue"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
)

// Fields are the columns of UpdateNodeWorkloadRuntimeOptions::KEYS.
var Fields = []string{
	"custom_docker_run_options", "custom_labels", "is_gpu_enabled", "gpu_count", "gpu_device_ids",
	"pre_deployment_command", "post_deployment_command", "deployment_command_timeout",
}

func isDatabase(workload *models.NodeWorkload) bool {
	return workload.DatabaseType != nil && strings.TrimSpace(*workload.DatabaseType) != ""
}

// Update is UpdateNodeWorkloadRuntimeOptions::handle(). input has the column names of the fields that the request changes.
// The caller authorizes the update of the workload. userID is nil for a change without a user.
func Update(u *apiwrite.Unit, workload *models.NodeWorkload, input *apiwrite.Map, userID *int64) (*models.NodeWorkload, error) {
	if isDatabase(workload) || workload.NodeStackID != nil {
		errs := apiwrite.NewErrors()
		errs.Add("custom_docker_run_options", "A database or a stack service takes its container options from its own settings.")
		return nil, &Invalid{errs}
	}
	values := apiwrite.M()
	for _, key := range input.Keys() {
		if !slicesContains(Fields, key) {
			continue
		}
		values.Set(key, input.Get(key))
	}
	for _, key := range []string{"custom_docker_run_options", "custom_labels", "gpu_count", "gpu_device_ids", "pre_deployment_command", "post_deployment_command"} {
		if !values.Has(key) {
			continue
		}
		value := values.Get(key)
		if apiwrite.Filled(value) {
			values.Set(key, phpTrim(apiwrite.String(value)))
		} else {
			values.Set(key, nil)
		}
	}
	in := apiwrite.Input{Map: values}
	if errs := in.Validate(nil,
		apiwrite.F("custom_docker_run_options", "sometimes|nullable|string|max:16384"),
		apiwrite.F("custom_labels", "sometimes|nullable|string|max:300000"),
		apiwrite.F("is_gpu_enabled", "sometimes|boolean"),
		apiwrite.F("gpu_count", "sometimes|nullable|string|max:8"),
		apiwrite.F("gpu_device_ids", "sometimes|nullable|string|max:1400"),
		apiwrite.F("pre_deployment_command", "sometimes|nullable|string|max:16384"),
		apiwrite.F("post_deployment_command", "sometimes|nullable|string|max:16384"),
		apiwrite.F("deployment_command_timeout", "sometimes|integer|between:1,3600"),
	); errs.Any() {
		return nil, &Invalid{errs}
	}

	locked, err := models.Lock[models.NodeWorkload](u.Ctx, workload.ID)
	if err != nil {
		return nil, err
	}
	if locked == nil {
		return nil, sql.ErrNoRows
	}
	// The cast values of the columns.
	fill := apiwrite.M()
	for _, key := range values.Keys() {
		switch key {
		case "is_gpu_enabled":
			fill.Set(key, apiwrite.Bool(values.Get(key)))
		case "deployment_command_timeout":
			fill.Set(key, apiwrite.Int(values.Get(key)))
		default:
			fill.Set(key, values.Get(key))
		}
	}
	text := func(column string, stored *string) string {
		if fill.Has(column) {
			value := fill.Get(column)
			if value == nil {
				return ""
			}
			return apiwrite.String(value)
		}
		return phpvalue.OrEmpty(stored)
	}
	dockerText := text("custom_docker_run_options", locked.CustomDockerRunOptions)
	labelsText := text("custom_labels", locked.CustomLabels)
	gpuCount := text("gpu_count", locked.GPUCount)
	gpuIDs := text("gpu_device_ids", locked.GPUDeviceIDs)
	gpuEnabled := locked.IsGPUEnabled
	if fill.Has("is_gpu_enabled") {
		gpuEnabled = apiwrite.Bool(fill.Get("is_gpu_enabled"))
	}

	docker, err := ParseDockerRunOptions(dockerText)
	if err != nil {
		return nil, invalidField("custom_docker_run_options", err.Error())
	}
	if _, _, err := ParseLabels(labelsText); err != nil {
		return nil, invalidField("custom_labels", err.Error())
	}
	var gpu *apiwrite.Map
	if gpuEnabled {
		if gpu, err = GPURequest(gpuCount, gpuIDs); err != nil {
			return nil, invalidField("gpu_count", err.Error())
		}
	}
	if gpu == nil {
		gpu = docker.GPU
	}
	if refusal := isolation.Refusal(docker.RuntimeOptions, "This application"); refusal != "" && userID != nil {
		admin := false
		rows, err := models.Select[string](u.Ctx, "SELECT role FROM team_user WHERE user_id=$1 AND team_id=$2 AND role IN ('admin', 'owner')", *userID, locked.TeamID)
		if err != nil {
			return nil, err
		}
		admin = len(rows) > 0
		if !admin {
			return nil, invalidField("custom_docker_run_options", refusal)
		}
	}
	if gpu != nil && gpu.Len() > 0 {
		nodes, err := models.Select[models.Node](u.Ctx, `SELECT n.* FROM nodes n JOIN node_workload_nodes p ON p.node_id=n.id
 WHERE p.node_workload_id=$1 ORDER BY n.id`, locked.ID)
		if err != nil {
			return nil, err
		}
		for _, node := range nodes {
			if _, err := EnsureGPU(node, gpu); err != nil {
				if gpuEnabled {
					return nil, invalidField("is_gpu_enabled", err.Error())
				}
				return nil, invalidField("custom_docker_run_options", err.Error())
			}
		}
	}
	if err := models.Update(u.Ctx, locked, fill); err != nil {
		return nil, err
	}
	if err := models.Refresh(u.Ctx, locked); err != nil {
		return nil, err
	}
	return locked, nil
}

func invalidField(field, message string) error {
	errs := apiwrite.NewErrors()
	errs.Add(field, message)
	return &Invalid{errs}
}

func slicesContains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// EveryNodeSupports is ClusterGeneral::everyNodeSupports(): every Node of the clusters of a workload reports the capability.
func EveryNodeSupports(ctx context.Context, workloadID int64, capability string) (bool, error) {
	nodes, err := models.Select[models.Node](ctx, `SELECT n.* FROM nodes n WHERE n.node_cluster_id IN (
 SELECT n2.node_cluster_id FROM node_workload_nodes p JOIN nodes n2 ON n2.id=p.node_id
 WHERE p.node_workload_id=$1 AND n2.node_cluster_id IS NOT NULL) ORDER BY n.id`, workloadID)
	if err != nil {
		return false, err
	}
	if len(nodes) == 0 {
		return false, nil
	}
	for _, node := range nodes {
		if supported, _ := clusternode.Supports(node, capability); !supported {
			return false, nil
		}
	}
	return true, nil
}

// childMap is child($configuration, $key) for a decoded revision configuration.
func childMap(configuration *apiwrite.Map, key string) *apiwrite.Map {
	if configuration == nil {
		return apiwrite.M()
	}
	if value, ok := configuration.Get(key).(*apiwrite.Map); ok && value != nil {
		return value
	}
	return apiwrite.M()
}

// AdminTierRefusal is ContainerIsolation::ensureMayUseAdminTier(): the text for a user who is not an admin or owner of the team
// when the options use tier 2 values, or empty. userID is nil for a change without a user.
func AdminTierRefusal(u *apiwrite.Unit, userID *int64, team int64, runtimeOptions *apiwrite.Map, subject string) (string, error) {
	reason := isolation.Refusal(runtimeOptions, subject)
	if reason == "" || userID == nil {
		return "", nil
	}
	rows, err := models.Select[string](u.Ctx, "SELECT role FROM team_user WHERE user_id=$1 AND team_id=$2 AND role IN ('admin', 'owner')", *userID, team)
	if err != nil {
		return "", err
	}
	if len(rows) > 0 {
		return "", nil
	}
	return reason, nil
}

// EnsureRevision is EnsureNodeRuntimeOptions::handle(): the admin tier of the options, the workload.runtime_options.v2 capability
// for user labels and the v2 fields, and a GPU on the Node. It returns the text for the user, or an internal error.
func EnsureRevision(u *apiwrite.Unit, node *models.Node, configuration *apiwrite.Map, userID *int64, team int64, subject string) (string, error) {
	options := childMap(configuration, "runtime_options")
	reason, err := AdminTierRefusal(u, userID, team, options, subject)
	if err != nil || reason != "" {
		return reason, err
	}
	needsV2 := !apiwrite.Blank(configuration.Get("user_labels")) || slicesContainsFunc(v2Keys, func(key string) bool { return options.Has(key) })
	if needsV2 {
		if supported, _ := clusternode.Supports(node, protocol.CapabilityWorkloadRuntimeOptionsV2); !supported {
			return "Server " + node.Name + " does not support " + protocol.CapabilityWorkloadRuntimeOptionsV2 + ". Upgrade Sentinel and try again.", nil
		}
	}
	if gpu := childMap(configuration, "gpu"); gpu.Len() > 0 {
		if _, err := EnsureGPU(node, gpu); err != nil {
			return err.Error(), nil
		}
	}
	return "", nil
}

func slicesContainsFunc(list []string, match func(string) bool) bool {
	for _, item := range list {
		if match(item) {
			return true
		}
	}
	return false
}
