package apiwritelife

import "app/internal/apiwrite"

// Redeploy is DeployController::deploy_resource() for an application or a service that the caller may deploy. As in PHP, a
// full queue or a start in progress is not an error.
func Redeploy(c *apiwrite.Call, target *apiwrite.Resource) error {
	_, err := deployTarget(c, target, options{cancel: "none"})
	return err
}
