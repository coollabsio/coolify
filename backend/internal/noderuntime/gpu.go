package noderuntime

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/phpvalue"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
)

// GPURequest is NodeRuntimeOptions::gpuRequest(): a count, a number or all, or device IDs, which replace the count.
func GPURequest(count, deviceIDs string) (*apiwrite.Map, error) {
	var ids []string
	for _, id := range strings.Split(deviceIDs, ",") {
		if id = phpTrim(id); id != "" {
			ids = append(ids, id)
		}
	}
	if len(ids) > 0 {
		if len(ids) > MaxGPUDevices || slices.ContainsFunc(ids, func(id string) bool { return !gpuIDRule.MatchString(id) }) {
			return nil, errors.New("Device IDs are GPU indexes, like 0,1, or UUIDs, like GPU-4a6b..., at most 16.")
		}
		unique := []string{}
		for _, id := range ids {
			if !slices.Contains(unique, id) {
				unique = append(unique, id)
			}
		}
		list := make([]any, len(unique))
		for i, id := range unique {
			list[i] = id
		}
		return apiwrite.M("device_ids", list), nil
	}
	count = strings.ToLower(phpTrim(count))
	if count == "" || count == "all" {
		return apiwrite.M("count", "all"), nil
	}
	if !allDigits(count) {
		return nil, errors.New("The GPU count is a number from 1 to 16, or all.")
	}
	number, err := strconv.ParseInt(count, 10, 64)
	if err != nil || number < 1 || number > MaxGPUDevices {
		return nil, errors.New("The GPU count is a number from 1 to 16, or all.")
	}
	return apiwrite.M("count", number), nil
}

func allDigits(text string) bool {
	if text == "" {
		return false
	}
	for _, char := range text {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

// CDIDevices is NodeRuntimeOptions::cdiDevices(): the CDI names of a GPU request on a Node with the reported inventory.
func CDIDevices(gpu *apiwrite.Map, inventory []string, nodeName string) ([]string, error) {
	names := []string{}
	for _, item := range inventory {
		name := ""
		if len(item) > len("nvidia.com/gpu=") {
			name = item[len("nvidia.com/gpu="):]
		}
		if name != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("The server %s reports no NVIDIA GPU in its CDI specs.", nodeName)
	}
	if gpu == nil {
		return nil, nil
	}
	if deviceIDs := stringList(gpu.Get("device_ids")); deviceIDs != nil {
		missing := []string{}
		for _, id := range deviceIDs {
			if !slices.Contains(names, id) {
				missing = append(missing, id)
			}
		}
		if len(missing) > 0 {
			return nil, fmt.Errorf("The server %s has no GPU %s.", nodeName, strings.Join(missing, ", "))
		}
		out := make([]string, len(deviceIDs))
		for i, id := range deviceIDs {
			out[i] = "nvidia.com/gpu=" + id
		}
		return out, nil
	}
	countValue := gpu.Get("count")
	if countValue == nil {
		countValue = "all"
	}
	if count, ok := countValue.(string); ok && count == "all" {
		if !slices.Contains(names, "all") {
			return nil, fmt.Errorf("The CDI spec of the server %s has no device all.", nodeName)
		}
		return []string{"nvidia.com/gpu=all"}, nil
	}
	indexes := []string{}
	for _, name := range names {
		if allDigits(name) {
			indexes = append(indexes, name)
		}
	}
	sort.SliceStable(indexes, func(i, j int) bool {
		a, _ := strconv.Atoi(indexes[i])
		b, _ := strconv.Atoi(indexes[j])
		return a < b
	})
	count := apiwrite.Int(countValue)
	if int64(len(indexes)) < count {
		return nil, fmt.Errorf("The server %s has %d GPUs, and the application asks for %d.", nodeName, len(indexes), count)
	}
	out := make([]string, count)
	for i := int64(0); i < count; i++ {
		out[i] = "nvidia.com/gpu=" + indexes[i]
	}
	return out, nil
}

func stringList(value any) []string {
	switch list := value.(type) {
	case []string:
		return list
	case []any:
		out := make([]string, len(list))
		for i, item := range list {
			out[i] = apiwrite.String(item)
		}
		return out
	}
	return nil
}

// EnsureGPU checks that a Node allows the GPU request and has the devices, and gives the CDI names. Empty gpu gives nil.
func EnsureGPU(node *models.Node, gpu *apiwrite.Map) ([]string, error) {
	if gpu == nil || gpu.Len() == 0 {
		return nil, nil
	}
	if !node.IsGPUEnabled {
		return nil, fmt.Errorf("The application uses a GPU, and the server %s does not allow GPU workloads. A team admin can turn on Allow GPU workloads on the server page.", node.Name)
	}
	if supported, _ := clusternode.Supports(node, protocol.CapabilityWorkloadGPU); !supported {
		return nil, fmt.Errorf("Server %s does not support %s. Upgrade Sentinel and try again.", node.Name, protocol.CapabilityWorkloadGPU)
	}
	var inventory []string
	if list := stringList(clusternode.Metadata(node).Get("gpu_cdi_devices")); list != nil {
		inventory = list
	}
	return CDIDevices(gpu, inventory, node.Name)
}

// RuntimeSettings is NodeWorkload::runtimeSettings(): runtime_options, user_labels, and gpu of a revision configuration.
// A stack service or a database has none. An error has the text for the user.
func RuntimeSettings(workload *models.NodeWorkload) (*apiwrite.Map, error) {
	if workload.NodeStackID != nil || (workload.DatabaseType != nil && strings.TrimSpace(*workload.DatabaseType) != "") {
		return apiwrite.M(), nil
	}
	docker, err := ParseDockerRunOptions(phpvalue.OrEmpty(workload.CustomDockerRunOptions))
	if err != nil {
		return nil, err
	}
	labels, _, err := ParseLabels(phpvalue.OrEmpty(workload.CustomLabels))
	if err != nil {
		return nil, err
	}
	gpu := docker.GPU
	if workload.IsGPUEnabled {
		if gpu, err = GPURequest(phpvalue.OrEmpty(workload.GPUCount), phpvalue.OrEmpty(workload.GPUDeviceIDs)); err != nil {
			return nil, err
		}
	}
	out := apiwrite.M()
	if docker.RuntimeOptions.Len() > 0 {
		out.Set("runtime_options", docker.RuntimeOptions)
	}
	if len(labels) > 0 {
		out.Set("user_labels", LabelsMap(labels))
	}
	if gpu != nil && gpu.Len() > 0 {
		out.Set("gpu", gpu)
	}
	return out, nil
}
