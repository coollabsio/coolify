package clusterapplications

import (
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/workload"
	"app/models"
)

// Resources sets the CPU and memory limits and reservations of a cluster application.
func Resources(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Write, isApplication)
	if err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	if err := validate(in, []string{"cpu_limit", "cpu_reservation", "memory_limit_mb", "memory_reservation_mb"},
		apiwrite.F("cpu_limit", "nullable"), apiwrite.F("cpu_reservation", "nullable"),
		apiwrite.F("memory_limit_mb", "nullable"), apiwrite.F("memory_reservation_mb", "nullable")); err != nil {
		return nil, err
	}
	configuration := apiwrite.M()
	latest, err := models.First[models.NodeWorkloadRevision](c.Ctx, "id DESC", "node_workload_id=$1", found.ID)
	if err != nil {
		return nil, err
	}
	if latest != nil {
		if configuration, err = workload.ReadRevisionConfiguration(c.Unit, latest); err != nil {
			return nil, err
		}
	}
	resources := configuration.Child("resources")
	if resources == nil {
		resources = apiwrite.M()
	}
	current := map[string]any{
		"cpu_limit": resources.Get("cpu_limit"), "cpu_reservation": resources.Get("cpu_reservation"),
		"memory_limit_mb": nil, "memory_reservation_mb": nil,
	}
	if value := resources.Get("memory_limit_bytes"); value != nil {
		current["memory_limit_mb"] = apiwrite.Int(value) / (1 << 20)
	}
	if value := resources.Get("memory_reservation_bytes"); value != nil {
		current["memory_reservation_mb"] = apiwrite.Int(value) / (1 << 20)
	}
	values := apiwrite.M()
	for _, key := range []string{"cpu_limit", "cpu_reservation", "memory_limit_mb", "memory_reservation_mb"} {
		if in.Has(key) {
			values.Set(key, in.Get(key))
		} else {
			values.Set(key, current[key])
		}
	}
	saved, errs := workload.ResourceInput(values)
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if err := workload.SaveResources(c.Unit, found.ID, saved); err != nil {
		return nil, actionError(err)
	}
	list, err := present(c, []*models.NodeWorkload{found})
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, list[0])
}
