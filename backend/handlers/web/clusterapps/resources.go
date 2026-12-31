package clusterapps

import (
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

var resourceFields = map[string]string{
	"cpu_limit": "cpuLimit", "cpu_reservation": "cpuReservation",
	"memory_limit_mb": "memoryLimitMb", "memory_reservation_mb": "memoryReservationMb",
}

func (p *page) resources() (inertia.Props, error) {
	configuration := apiwrite.M()
	latest, err := models.First[models.NodeWorkloadRevision](p.unit.Ctx, "id DESC", "node_workload_id=$1", p.workload.ID)
	if err != nil {
		return nil, err
	}
	if latest != nil {
		if configuration, err = workload.ReadRevisionConfiguration(p.unit, latest); err != nil {
			return nil, err
		}
	}
	form := workload.ResourceForm(configuration)
	props := inertia.P()
	for _, field := range []string{"cpu_limit", "cpu_reservation", "memory_limit_mb", "memory_reservation_mb"} {
		props = append(props, inertia.Prop{Name: resourceFields[field], Value: form.Get(field)})
	}
	return inertia.P("form", props, "url", p.link("project.cluster-application.resource-limits.save")), nil
}

// SaveResources is ClusterResourceLimitsSection::saveResources().
var SaveResources = changing(func(p *page, in apiwrite.Input) (*webauth.Response, error) {
	input := apiwrite.M(
		"cpu_limit", in.Get("cpuLimit"), "cpu_reservation", in.Get("cpuReservation"),
		"memory_limit_mb", in.Get("memoryLimitMb"), "memory_reservation_mb", in.Get("memoryReservationMb"),
	)
	values, errs := workload.ResourceInput(input)
	if errs.Any() {
		return nil, mappedErrors(&workload.Invalid{Errors: errs}, resourceFields, "")
	}
	if err := workload.SaveResources(p.unit, p.workload.ID, values); err != nil {
		return nil, mappedErrors(err, resourceFields, "")
	}
	return resources.Success(p.Context, "Resource settings saved. Redeploy to apply them.")
})
