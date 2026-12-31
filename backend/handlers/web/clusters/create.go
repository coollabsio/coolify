package clusters

import (
	"errors"
	"time"

	"app/internal/apiwrite"
	"app/internal/nodesetup"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

// StoreServerCluster is ServerController::storeCluster().
func StoreServerCluster(c *webauth.Context) (*webauth.Response, error) {
	if c.Team == nil || !c.Team.Admin() {
		return nil, webauth.Forbidden
	}
	in := c.Form()
	var uniqueErr error
	taken := apiwrite.RuleFunc(func(_ *apiwrite.Validation, _ string, value any) []string {
		name := apiwrite.String(value)
		if name == "" {
			return nil
		}
		found, err := models.ExistsOwned[models.NodeCluster](c, c.Team.ID, "name=$2", name)
		if err != nil {
			uniqueErr = err
			return nil
		}
		if found {
			return []string{"The :attribute has already been taken."}
		}
		return nil
	})
	errs := in.Validate(nil,
		apiwrite.F("name", "required", "string", "max:255", taken),
		apiwrite.F("description", "nullable", "string", "max:1000"),
		apiwrite.F("cidr", "nullable", "string", "max:64", apiwrite.RuleFunc(nodesetup.ValidateCIDRRule)),
	)
	if errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if uniqueErr != nil {
		return nil, uniqueErr
	}
	var description, cidr *string
	if text := in.Text("description"); phpvalue.Filled(text) {
		description = &text
	}
	if text := in.Text("cidr"); phpvalue.Filled(text) {
		cidr = &text
	}
	err := c.Write(func(u *apiwrite.Unit) error {
		err := u.Block("node-cluster:cidr-allocation", 10*time.Second, 5*time.Second, func() error {
			_, err := nodesetup.CreateCluster(u, c.Team.ID, c.User.ID, in.Text("name"), description, cidr)
			if problem, ok := errors.AsType[*nodesetup.Problem](err); ok {
				return webauth.Fail(problem.Field, problem.Message)
			}
			return err
		})
		if errors.Is(err, apiwrite.ErrLockTimeout) {
			return webauth.Fail("name", "Another cluster is being created. Try again.")
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	c.Flash("clusterCreated", true)
	webshell.FlashToast(c, webshell.Toast("success", "Cluster created."))
	return c.Redirect(c.Path("server.index")), nil
}
