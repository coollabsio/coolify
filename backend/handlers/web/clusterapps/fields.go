package clusterapps

import (
	"errors"

	"app/internal/apiwrite"
	"app/internal/webauth"
	"app/internal/workload"
)

// mappedErrors turns the validation errors of a workload action into the field names of a form.
func mappedErrors(err error, fields map[string]string, fallback string) error {
	var invalid *workload.Invalid
	if !errors.As(err, &invalid) {
		return err
	}
	out := apiwrite.NewErrors()
	invalid.Errors.All(func(attribute, message string) {
		field, ok := fields[attribute]
		if !ok {
			field = fallback
		}
		if field == "" || out.Has(field) {
			return
		}
		out.Add(field, message)
	})
	return webauth.Errors(out)
}

func fieldErrors(errs *apiwrite.Errors) map[string]string {
	out := map[string]string{}
	errs.All(func(attribute, message string) {
		if _, exists := out[attribute]; !exists {
			out[attribute] = message
		}
	})
	return out
}
