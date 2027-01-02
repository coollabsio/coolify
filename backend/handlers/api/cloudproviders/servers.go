package cloudproviders

import (
	"errors"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/cloudprovider"
	"app/internal/cloudservers"
	"app/internal/phpvalue"
	"app/models"
)

// slowReply is longer than the longest wait for a provider.
const slowReply = 10 * time.Minute

const validationNeedsDeploy = "Instant validation installs Docker and starts the proxy on the new server, so it needs a token with the deploy permission."

func needsDeploy(o *cloudservers.Order, reason string) error {
	if o.P.HasAbility("deploy") {
		return nil
	}
	return apiwrite.FailMessage(403, "Missing required permissions: deploy. "+reason)
}

// CreateServer is POST /api/v1/servers/<provider>.
func CreateServer(provider string) apiwrite.Handler {
	k := cloudservers.Kinds[provider]
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		// VultrController has no authorize('create'). Its token lookup denies a
		// member too, but only after the validation.
		if provider != "vultr" {
			if err := c.AuthorizeAdmin(""); err != nil {
				return nil, err
			}
		}
		in, err := c.Body()
		if err != nil {
			return nil, err
		}
		var allowed []string
		for _, rule := range k.Rules {
			if !strings.Contains(rule.Name, "*") {
				allowed = append(allowed, rule.Name)
			}
		}
		if errs := in.Validate(apiwrite.APIMessages(nil), k.Rules...).Extra(in, allowed...); errs.Any() {
			return nil, apiwrite.Invalid(errs)
		}
		o := &cloudservers.Order{Call: c, In: in, Provider: provider}
		if provider == "hostinger" && in.Filled("post_install_script_id") || slices.ContainsFunc(k.Root, func(field string) bool { return apiwrite.Bool(in.Get(field)) }) {
			if err := needsDeploy(o, k.RootReason); err != nil {
				return nil, err
			}
		}
		o.Validate = c.P.HasAbility("deploy")
		if in.Filled("instant_validate") {
			o.Validate = in.Boolean("instant_validate", false)
		}
		validation := func() error {
			if o.Validate {
				return needsDeploy(o, validationNeedsDeploy)
			}
			return nil
		}
		// Only HostingerController checks the permission before the limit.
		if provider == "hostinger" {
			if err := validation(); err != nil {
				return nil, err
			}
		}
		reached, err := c.ServerLimitReached(c.P.TeamID)
		if err != nil {
			return nil, err
		}
		if reached {
			return nil, apiwrite.FailMessage(400, "Server limit reached for your subscription.")
		}
		if err := validation(); err != nil {
			return nil, err
		}
		if k.Check != nil {
			if err := k.Check(o); err != nil {
				return nil, err
			}
		}
		if err := lookUp(o); err != nil {
			return nil, err
		}
		// From here the request must finish: the provider bills the new server.
		if err := c.Detach(); err != nil {
			return nil, err
		}
		c.SlowReply(slowReply)
		response, err := k.Create(o)
		if err != nil {
			return orderFailed(o, err)
		}
		return response, nil
	}
}

func lookUp(o *cloudservers.Order) (err error) {
	name := o.In.Text("name")
	if !apiwrite.Bool(name) {
		if name, err = apiwrite.RandomName(); err != nil {
			return err
		}
	}
	o.Name = phpvalue.ASCIILower(phpvalue.Trim(name))
	if o.Token, err = providerToken(o.Call, o.In, o.Provider); err != nil {
		return err
	}
	o.Key, err = models.LoadOwned[models.PrivateKey](o.Ctx, o.P.TeamID, "uuid=$2", o.In.Text("private_key_uuid"))
	if err == nil && o.Key == nil {
		err = apiwrite.NotFound("Private key")
	}
	return err
}

// orderFailed gives the reply for an error of the order. The rows of the last
// transaction are gone.
func orderFailed(o *cloudservers.Order, err error) (*apiwrite.Response, error) {
	if o.Tx == nil {
		return nil, err // The outcome of a commit is unknown.
	}
	if err := o.Restart(); err != nil {
		return nil, err
	}
	message := "Failed to create " + cloudprovider.Labels[o.Provider] + " server."
	if errors.Is(err, cloudservers.ErrServerLimit) {
		return apiwrite.Message(400, "Server limit reached for your subscription.")
	}
	if limit, ok := errors.AsType[*cloudprovider.RateLimitError](err); ok {
		return rateLimited(limit)
	}
	if failure, ok := errors.AsType[*cloudprovider.APIError](err); ok {
		return providerFailure(failure, message)
	}
	if failure, ok := errors.AsType[*cloudprovider.CodeError](err); ok && failure.Code == 202 {
		return apiwrite.Message(202, failure.Message)
	}
	return apiwrite.Message(500, message)
}
