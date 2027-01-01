package clusterapps

import (
	"errors"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/noderuntime"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
)

const runtimeOptionsSaved = "Container settings saved. Redeploy to apply the Docker options, labels, and GPU."

var runtimeFormFields = map[string]string{
	"custom_docker_run_options": "customDockerRunOptions", "custom_labels": "customLabels",
	"is_gpu_enabled": "gpuEnabled", "gpu_count": "gpuCount", "gpu_device_ids": "gpuDeviceIds",
	"pre_deployment_command": "preDeploymentCommand", "post_deployment_command": "postDeploymentCommand",
	"deployment_command_timeout": "deploymentCommandTimeout",
}

// runtimeOptionsProps is ClusterGeneralSection::props()['runtimeOptions']: nil for a service of a stack.
func runtimeOptionsProps(p *page) (any, error) {
	if p.workload.NodeStackID != nil {
		return nil, nil
	}
	sensitive, err := p.may(clusternode.ReadSensitive)
	if err != nil {
		return nil, err
	}
	supported, err := noderuntime.EveryNodeSupports(p.unit.Ctx, p.workload.ID, protocol.CapabilityWorkloadRuntimeOptionsV2)
	if err != nil {
		return nil, err
	}
	return inertia.P(
		"values", p.runtimeOptionsValues(sensitive),
		"supported", supported,
		"proxyLabels", runtimeProxyLabels(p.workload),
	), nil
}

func runtimeProxyLabels(workload *models.NodeWorkload) bool {
	_, proxy, err := noderuntime.ParseLabels(phpvalue.OrEmpty(workload.CustomLabels))
	return err == nil && proxy
}

func (p *page) runtimeOptionsValues(sensitive bool) inertia.Props {
	hidden := func(value *string) string {
		if !sensitive {
			return ""
		}
		return phpvalue.OrEmpty(value)
	}
	timeout := p.workload.DeploymentCommandTimeout
	if timeout == 0 {
		timeout = 300
	}
	return inertia.P(
		"customDockerRunOptions", hidden(p.workload.CustomDockerRunOptions),
		"customLabels", hidden(p.workload.CustomLabels),
		"gpuEnabled", p.workload.IsGPUEnabled,
		"gpuCount", phpvalue.OrEmpty(p.workload.GPUCount),
		"gpuDeviceIds", phpvalue.OrEmpty(p.workload.GPUDeviceIDs),
		"preDeploymentCommand", hidden(p.workload.PreDeploymentCommand),
		"postDeploymentCommand", hidden(p.workload.PostDeploymentCommand),
		"deploymentCommandTimeout", timeout,
	)
}

func runtimeInvalid(err error) error {
	var invalid *noderuntime.Invalid
	if !errors.As(err, &invalid) {
		return err
	}
	out := apiwrite.NewErrors()
	invalid.Errors.All(func(attribute, message string) {
		field := runtimeFormFields[attribute]
		if field == "" {
			field = "customDockerRunOptions"
		}
		if !out.Has(field) {
			out.Add(field, message)
		}
	})
	return webauth.Errors(out)
}

// SaveRuntimeOptions is ClusterGeneralSection::saveRuntimeOptions(): the Container options card.
var SaveRuntimeOptions = opened(func(p *page) (*webauth.Response, error) {
	if err := p.need(clusternode.Write); err != nil {
		return nil, err
	}
	in := p.Form()
	errs := apiwrite.NewErrors()
	text := func(form string) string {
		value := in.Get(form)
		switch v := value.(type) {
		case nil:
			return ""
		case string:
			return v
		default:
			errs.Add(form, "This field must be a text.")
			return ""
		}
	}
	input := apiwrite.M()
	for _, field := range []string{
		"customDockerRunOptions", "customLabels", "gpuCount", "gpuDeviceIds",
		"preDeploymentCommand", "postDeploymentCommand",
	} {
		snake := ""
		for key, form := range runtimeFormFields {
			if form == field {
				snake = key
				break
			}
		}
		input.Set(snake, text(field))
	}
	if in.Has("gpuEnabled") {
		input.Set("is_gpu_enabled", in.Get("gpuEnabled"))
	} else {
		input.Set("is_gpu_enabled", nil)
	}
	if in.Has("deploymentCommandTimeout") {
		input.Set("deployment_command_timeout", in.Get("deploymentCommandTimeout"))
	} else {
		input.Set("deployment_command_timeout", nil)
	}
	if errs.Any() {
		return nil, webauth.Errors(errs)
	}
	updated, err := noderuntime.Update(p.unit, p.workload, input, &p.User.ID)
	if err != nil {
		if _, ok := errors.AsType[*noderuntime.Invalid](err); ok {
			return nil, runtimeInvalid(err)
		}
		if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
			return resources.Error(p.Context, phpvalue.EscapeHTML(refusal.Message))
		}
		return nil, err
	}
	p.workload = updated
	sensitive, err := p.may(clusternode.ReadSensitive)
	if err != nil {
		return nil, err
	}
	return resources.Toasts(p.Context, inertia.P("saved", true, "values", p.runtimeOptionsValues(sensitive)),
		resources.Toast{Type: "success", Title: "Success", Text: runtimeOptionsSaved})
})
