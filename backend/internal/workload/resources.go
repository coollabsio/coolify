package workload

import (
	"app/internal/apiwrite"
	"app/models"
)

const mib = 1 << 20

// ResourceInput is UpdateNodeWorkloadResources::fromInput(). input has the snake_case keys.
func ResourceInput(input *apiwrite.Map) (*apiwrite.Map, *apiwrite.Errors) {
	values := apiwrite.M()
	for _, key := range []string{"cpu_limit", "cpu_reservation", "memory_limit_mb", "memory_reservation_mb"} {
		value := input.Get(key)
		if apiwrite.Blank(value) {
			values.Set(key, nil)
		} else {
			values.Set(key, value)
		}
	}
	errs := (apiwrite.Input{Map: values}).Validate(nil,
		apiwrite.F("cpu_limit", "nullable|numeric|between:0.01,1024"),
		apiwrite.F("cpu_reservation", "nullable|numeric|between:0.01,1024"),
		apiwrite.F("memory_limit_mb", "nullable|integer|between:4,1048576"),
		apiwrite.F("memory_reservation_mb", "nullable|integer|between:4,1048576"),
	)
	if errs.Any() {
		return nil, errs
	}
	cpuLimit, cpuReservation := values.Get("cpu_limit"), values.Get("cpu_reservation")
	if cpuLimit != nil && cpuReservation != nil && apiwrite.Float(cpuReservation) > apiwrite.Float(cpuLimit) {
		errs.Add("cpu_reservation", "CPU reservation cannot be greater than the CPU limit.")
	}
	memoryLimit, memoryReservation := values.Get("memory_limit_mb"), values.Get("memory_reservation_mb")
	if memoryLimit != nil && memoryReservation != nil && apiwrite.Int(memoryReservation) > apiwrite.Int(memoryLimit) {
		errs.Add("memory_reservation_mb", "Memory reservation cannot be greater than the memory limit.")
	}
	if errs.Any() {
		return nil, errs
	}
	resources := apiwrite.M()
	if cpuLimit != nil {
		resources.Set("cpu_limit", apiwrite.Float(cpuLimit))
	}
	if cpuReservation != nil {
		resources.Set("cpu_reservation", apiwrite.Float(cpuReservation))
	}
	if memoryLimit != nil {
		resources.Set("memory_limit_bytes", apiwrite.Int(memoryLimit)*mib)
	}
	if memoryReservation != nil {
		resources.Set("memory_reservation_bytes", apiwrite.Int(memoryReservation)*mib)
	}
	return resources, errs
}

// ResourceForm is UpdateNodeWorkloadResources::toInput() for the form.
func ResourceForm(configuration *apiwrite.Map) *apiwrite.Map {
	resources := child(configuration, "resources")
	text := func(key string) string {
		value := resources.Get(key)
		if value == nil {
			return ""
		}
		return apiwrite.String(value)
	}
	megabytes := func(key string) string {
		value := resources.Get(key)
		if value == nil {
			return ""
		}
		return apiwrite.String(apiwrite.Int(value) / mib)
	}
	return apiwrite.M("cpu_limit", text("cpu_limit"), "cpu_reservation", text("cpu_reservation"),
		"memory_limit_mb", megabytes("memory_limit_bytes"), "memory_reservation_mb", megabytes("memory_reservation_bytes"))
}

// SaveResources is UpdateNodeWorkloadResources::handle().
func SaveResources(u *apiwrite.Unit, workloadID int64, resources *apiwrite.Map) error {
	workload, err := models.Lock[models.NodeWorkload](u.Ctx, workloadID)
	if err != nil || workload == nil {
		return err
	}
	latest, err := latestRevision(u.Ctx, workload.ID)
	if err != nil {
		return err
	}
	if latest == nil {
		return refuse("The application has no image to deploy.")
	}
	current, err := models.Lock[models.NodeWorkloadRevision](u.Ctx, latest.ID)
	if err != nil || current == nil {
		return err
	}
	configuration, err := openMap(u.Crypt, &current.Configuration)
	if err != nil {
		return err
	}
	existing := child(configuration, "resources")
	same, err := sameJSON(existing, resources)
	if err != nil {
		return err
	}
	if same {
		return nil
	}
	// Only the non-nil resources are stored, in the order of fromInput().
	kept := apiwrite.M()
	for _, key := range []string{"cpu_limit", "cpu_reservation", "memory_limit_bytes", "memory_reservation_bytes"} {
		if value := resources.Get(key); value != nil {
			kept.Set(key, value)
		}
	}
	if kept.Len() == 0 {
		configuration.Delete("resources")
	} else {
		configuration.Set("resources", kept)
	}
	environment, err := openMap(u.Crypt, current.Environment)
	if err != nil {
		return err
	}
	secrets, err := openMap(u.Crypt, current.Secrets)
	if err != nil {
		return err
	}
	_, err = createRevision(u, workload.ID, text(current.Image), configuration, environment, secrets)
	return err
}
