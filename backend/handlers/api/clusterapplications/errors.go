package clusterapplications

import (
	"errors"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/workload"
)

// actionError maps the errors of a workload action to the API responses of runClusterAction.
func actionError(err error) error {
	if err == nil {
		return nil
	}
	var invalid *workload.Invalid
	if errors.As(err, &invalid) {
		return apiwrite.Invalid(invalid.Errors)
	}
	return answer(err)
}

// validate applies the API rules and reports input fields that are not in allowed.
func validate(in apiwrite.Input, fields []string, rules ...apiwrite.FieldRules) error {
	errs := in.Validate(apiwrite.APIMessages(nil), rules...)
	for _, key := range in.Keys() {
		if !contains(fields, key) {
			errs.Add(key, "This field is not allowed.")
		}
	}
	if errs.Any() {
		return apiwrite.Invalid(errs)
	}
	return nil
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func canReadSecrets(c *apiwrite.Call, workloadID int64) (bool, error) {
	if !c.P.HasAbility("read:sensitive") {
		return false, nil
	}
	return clusternode.AllowsWorkload(c.Ctx, c.P, clusternode.ReadSensitive, workloadID)
}
