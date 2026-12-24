package apiwritecloud

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/cloudprovider"
)

// labels name the providers in messages.
var labels = map[string]string{"hetzner": "Hetzner", "digitalocean": "DigitalOcean", "vultr": "Vultr", "hostinger": "Hostinger"}

var tokenRules = []apiwrite.FieldRules{
	apiwrite.F("cloud_provider_token_uuid", "required_without:cloud_provider_token_id|string"),
	apiwrite.F("cloud_provider_token_id", "required_without:cloud_provider_token_uuid|string"),
}

// providerToken loads the token that the request names, and checks that the
// caller can use it.
func providerToken(c *apiwrite.Call, in apiwrite.Input, provider string) (*apiwrite.Record, error) {
	uuid := in.Get("cloud_provider_token_uuid")
	if uuid == nil {
		uuid = in.Get("cloud_provider_token_id")
	}
	token, err := c.Load("cloud_provider_token", "team_id=$1 AND uuid=$2 AND provider=$3", c.P.TeamID, apiwrite.String(uuid), provider)
	if err == nil && token == nil {
		err = apiwrite.NotFound(labels[provider] + " cloud provider token")
	}
	if err != nil {
		return nil, err
	}
	return token, c.AuthorizeAdmin("")
}

// fetch reads one list of a provider.
type fetch func(ctx context.Context, c *apiwrite.Call, token string) (any, error)

func hetzner(read func(*cloudprovider.Hetzner, context.Context) ([]any, error)) fetch {
	return func(ctx context.Context, c *apiwrite.Call, token string) (any, error) {
		return read(cloudprovider.NewHetzner(c.HTTP, token), ctx)
	}
}

func digitalOcean(read func(*cloudprovider.DigitalOcean, context.Context) ([]any, error)) fetch {
	return func(ctx context.Context, c *apiwrite.Call, token string) (any, error) {
		return read(cloudprovider.NewDigitalOcean(c.HTTP, token), ctx)
	}
}

func vultr(read func(*cloudprovider.Vultr, context.Context) ([]any, error)) fetch {
	return func(ctx context.Context, c *apiwrite.Call, token string) (any, error) {
		return read(cloudprovider.NewVultr(c.HTTP, token), ctx)
	}
}

func hostinger(read func(*cloudprovider.Hostinger, context.Context) (any, error)) fetch {
	return func(ctx context.Context, c *apiwrite.Call, token string) (any, error) {
		return read(cloudprovider.NewHostinger(c.HTTP, token), ctx)
	}
}

func hetznerServerTypes(ctx context.Context, c *apiwrite.Call, token string) (any, error) {
	var location *string
	if values := c.R.URL.Query()["location"]; len(values) > 0 {
		value := values[len(values)-1]
		if access.BridgeOf(ctx) != nil {
			location = &value // The middleware runs once, for the /mcp request.
		} else if value = apiwrite.Trim(value); value != "" {
			location = &value
		}
	}
	return cloudprovider.NewHetzner(c.HTTP, token).ServerTypes(ctx, location, false)
}

// hetznerImages leaves out snapshots, backups and deprecated images.
func hetznerImages(ctx context.Context, c *apiwrite.Call, token string) (any, error) {
	images, err := cloudprovider.NewHetzner(c.HTTP, token).Images(ctx)
	if err != nil {
		return nil, err
	}
	kept := []any{}
	for _, image := range images {
		kind := cloudprovider.Get(image, "type")
		if (kind == nil || kind == "system") && cloudprovider.Get(image, "deprecated") != true {
			kept = append(kept, image)
		}
	}
	return kept, nil
}

// List is one route that lists what a provider offers.
type List struct {
	Path     string
	Resource string // As in "Failed to fetch Hetzner <resource>."
	fetch    fetch
}

// Lists are the routes below /api/v1/<provider>/.
var Lists = map[string][]List{
	"hetzner": {
		{"locations", "locations", hetzner((*cloudprovider.Hetzner).Locations)},
		{"server-types", "server types", hetznerServerTypes},
		{"images", "images", hetznerImages},
		{"ssh-keys", "SSH keys", hetzner((*cloudprovider.Hetzner).SSHKeys)},
		{"firewalls", "firewalls", hetzner((*cloudprovider.Hetzner).Firewalls)},
		{"networks", "networks", hetzner((*cloudprovider.Hetzner).Networks)},
	},
	"digitalocean": {
		{"regions", "regions", digitalOcean((*cloudprovider.DigitalOcean).Regions)},
		{"sizes", "sizes", digitalOcean((*cloudprovider.DigitalOcean).Sizes)},
		{"images", "images", digitalOcean((*cloudprovider.DigitalOcean).Images)},
		{"ssh-keys", "SSH keys", digitalOcean((*cloudprovider.DigitalOcean).SSHKeys)},
	},
	"vultr": {
		{"regions", "regions", vultr((*cloudprovider.Vultr).Regions)},
		{"plans", "plans", vultr((*cloudprovider.Vultr).Plans)},
		{"os", "operating systems", vultr((*cloudprovider.Vultr).OperatingSystems)},
		{"ssh-keys", "SSH keys", vultr((*cloudprovider.Vultr).SSHKeys)},
	},
	"hostinger": {
		{"data-centers", "data centers", hostinger((*cloudprovider.Hostinger).DataCenters)},
		{"catalog", "catalog", hostinger((*cloudprovider.Hostinger).CatalogItems)},
		{"templates", "templates", hostinger((*cloudprovider.Hostinger).Templates)},
		{"ssh-keys", "SSH keys", hostinger((*cloudprovider.Hostinger).PublicKeys)},
		{"post-install-scripts", "post-install scripts", hostinger((*cloudprovider.Hostinger).PostInstallScripts)},
	},
}

var errToken = errors.New("cannot decrypt the cloud provider token")

// Handler is the route of the list at /api/v1/<provider>/<l.Path>.
func (l List) Handler(provider string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		in, err := c.All()
		if err != nil {
			return nil, err
		}
		rules := tokenRules
		if provider == "hetzner" && l.Path == "server-types" {
			rules = append(rules[:len(rules):len(rules)], apiwrite.F("location", "nullable|string"))
		}
		if errs := in.Validate(apiwrite.APIMessages(nil), rules...); errs.Any() {
			return nil, apiwrite.Invalid(errs)
		}
		token, err := providerToken(c, in, provider)
		if err != nil {
			return nil, err
		}
		if err := c.Commit(); err != nil {
			return nil, err
		}
		c.SlowReply(slowReply)
		var body any
		if secret, ok := token.Get("token").(string); ok {
			body, err = l.fetch(c.Ctx, c, secret)
		} else {
			err = errToken
		}
		if err != nil {
			return l.failed(provider, err)
		}
		return apiwrite.JSON(200, body)
	}
}

func (l List) failed(provider string, err error) (*apiwrite.Response, error) {
	message := "Failed to fetch " + labels[provider] + " " + l.Resource + "."
	switch provider {
	case "hetzner":
		if failure, ok := errors.AsType[*cloudprovider.APIError](err); ok {
			return providerFailure(failure, message)
		}
	case "hostinger":
		if limit, ok := errors.AsType[*cloudprovider.RateLimitError](err); ok {
			return rateLimited(limit)
		}
		status := cloudprovider.StatusOf(err)
		if reason, ok := strings.CutPrefix(err.Error(), cloudprovider.HostingerErrorPrefix); ok && (status == http.StatusUnauthorized || status == http.StatusForbidden) {
			return apiwrite.Message(403, "Hostinger denied access to "+l.Resource+": "+reason)
		}
	}
	return apiwrite.Message(500, message)
}

// providerFailure is CloudProviderApiException::toJsonResponse().
func providerFailure(failure *cloudprovider.APIError, message string) (*apiwrite.Response, error) {
	var code any
	if failure.Code != "" {
		code = failure.Code
	}
	return apiwrite.JSON(502, apiwrite.M("message", message+" "+failure.SafeMessage(), "provider_status", failure.Status, "provider_error_code", code))
}

func rateLimited(limit *cloudprovider.RateLimitError) (*apiwrite.Response, error) {
	response, err := apiwrite.Message(429, limit.Error())
	response.Header = http.Header{"Retry-After": {strconv.FormatInt(limit.RetryAfter, 10)}}
	return response, err
}
