package apiwritelife

import "app/internal/apiwrite"

// Redeploy is DeployController::deploy_resource() for an application or a service that the caller may deploy. refusal is
// the reason when an application is not deployed. A start of a service that is in progress is not a refusal.
func Redeploy(c *apiwrite.Call, target *apiwrite.Resource) (refusal string, err error) {
	result, err := deployTarget(c, target, options{cancel: "none"})
	if err != nil || target.Model.Type != "application" || result.deployment != nil {
		return "", err
	}
	return result.message, nil
}
