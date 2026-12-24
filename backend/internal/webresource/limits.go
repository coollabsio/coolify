package webresource

import (
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/webauth"
)

func init() {
	kinds := []string{"application", "database"}
	AddSection(Section{Routes: []string{"project.application.resource-limits", "project.database.resource-limits"}, Component: "ResourceLimits", Props: limitsProps})
	AddAction(kinds, "resource-limits.save", Action("update", saveLimits))
}

// Fields of the form, in the order of SaveResourceLimits::fields().
var limitFields = [][2]string{
	{"limitsCpus", "limits_cpus"}, {"limitsCpuset", "limits_cpuset"}, {"limitsCpuShares", "limits_cpu_shares"}, {"limitsMemory", "limits_memory"},
	{"limitsMemorySwap", "limits_memory_swap"}, {"limitsMemorySwappiness", "limits_memory_swappiness"}, {"limitsMemoryReservation", "limits_memory_reservation"},
}

func limitsProps(p *Page) (inertia.Props, error) {
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	form := inertia.Props{}
	for _, field := range limitFields {
		form = append(form, inertia.Prop{Name: field[0], Value: p.Record.Get(field[1])})
	}
	return inertia.P("canUpdate", update, "form", form, "url", p.Link("resource-limits.save")), nil
}

const memoryLimit = `regex:/^(0|\d+[bBkKmMgG])$/`

var limitRules = []apiwrite.FieldRules{
	apiwrite.F("limitsMemory", "required", "string", memoryLimit),
	apiwrite.F("limitsMemorySwap", "required", "string", memoryLimit),
	apiwrite.F("limitsMemorySwappiness", "required|integer|min:0|max:100"),
	apiwrite.F("limitsMemoryReservation", "required", "string", memoryLimit),
	apiwrite.F("limitsCpus", "nullable", "string", `regex:/^\d*\.?\d+$/`),
	apiwrite.F("limitsCpuset", "nullable", "string", `regex:/^\d+([,-]\d+)*$/`),
	apiwrite.F("limitsCpuShares", "nullable|integer|min:0"),
}

var limitMessages = apiwrite.Messages{
	"limitsMemory.string":            "The memory field must be a string.",
	"limitsMemorySwap.string":        "The swap field must be a string.",
	"limitsMemoryReservation.string": "The reservation field must be a string.",
	"limitsCpus.string":              "The cpus field must be a string.",
	"limitsCpuset.string":            "The cpuset field must be a string.",
	"limitsMemory.regex":             "Maximum Memory Limit must be a number followed by a unit (b, k, m, g). Example: 256m, 1g. Use 0 for unlimited.",
	"limitsMemorySwap.regex":         "Maximum Swap Limit must be a number followed by a unit (b, k, m, g). Example: 256m, 1g. Use 0 for unlimited.",
	"limitsMemoryReservation.regex":  "Soft Memory Limit must be a number followed by a unit (b, k, m, g). Example: 256m, 1g. Use 0 for unlimited.",
	"limitsCpus.regex":               "Number of CPUs must be a number (integer or decimal). Example: 0.5, 2.",
	"limitsCpuset.regex":             "CPU sets must be a comma-separated list of CPU numbers or ranges. Example: 0-2 or 0,1,3.",
	"limitsMemorySwappiness.integer": "Swappiness must be a whole number between 0 and 100.",
	"limitsMemorySwappiness.min":     "Swappiness must be between 0 and 100.",
	"limitsMemorySwappiness.max":     "Swappiness must be between 0 and 100.",
	"limitsCpuShares.integer":        "CPU Weight must be a whole number.",
	"limitsCpuShares.min":            "CPU Weight must be a positive number.",
}

func saveLimits(p *Page) (*webauth.Response, error) {
	in, fields := p.Form(), apiwrite.M()
	for _, field := range []string{"limitsMemory", "limitsMemorySwap", "limitsMemorySwappiness", "limitsMemoryReservation", "limitsCpus", "limitsCpuset", "limitsCpuShares"} {
		value := in.Get(field)
		empty := value == nil || value == ""
		switch field {
		case "limitsMemorySwappiness":
			if empty {
				value = int64(60)
			}
		case "limitsCpuShares":
			if empty {
				value = int64(1024)
			}
		case "limitsCpuset":
			if empty {
				value = nil
			}
		default:
			if !apiwrite.Bool(value) {
				value = "0"
			}
		}
		fields.Set(field, value)
	}
	if errs := (apiwrite.Input{Map: fields}).Validate(limitMessages, limitRules...); errs.Any() {
		var toasts []Toast
		errs.All(func(_, message string) { toasts = append(toasts, Toast{"error", "Error", E(message)}) })
		return Toasts(p.Context, inertia.P("form", fields), toasts...)
	}
	for _, field := range limitFields {
		value := fields.Get(field[0])
		if field[0] == "limitsCpuShares" || field[0] == "limitsMemorySwappiness" {
			value = apiwrite.Int(value)
		}
		if err := p.Record.Set(field[1], value); err != nil {
			return nil, err
		}
	}
	if err := p.save(p.Record); err != nil {
		return nil, err
	}
	return Success(p.Context, "Resource limits updated.")
}
