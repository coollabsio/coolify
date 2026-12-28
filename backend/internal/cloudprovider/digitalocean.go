package cloudprovider

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"app/internal/apiwrite"
	"app/internal/outbound"
	"app/internal/phpvalue"
)

// DigitalOcean is DigitalOceanService.
type DigitalOcean struct{ client }

func NewDigitalOcean(http *outbound.Client, token string) *DigitalOcean {
	return &DigitalOcean{client{http: http, token: token, base: "https://api.digitalocean.com/v2", header: map[string]string{"Accept": "application/json"}}}
}

func (d *DigitalOcean) request(ctx context.Context, method, path string, query url.Values, body *apiwrite.Map) (*apiwrite.Map, error) {
	response, value, err := d.send(ctx, method, path, query, body, outbound.Retry{Times: 3, Delay: untilReset, When: knownOutcome(method)})
	if err != nil {
		return nil, err
	}
	if !response.Successful() {
		message := any("Unknown error")
		if failure, ok := value.(*apiwrite.Map); ok && failure.Has("message") {
			message = failure.Get("message")
		}
		return nil, newAPIError("DigitalOcean", response, message, phpvalue.Dig(value, "id"), nil)
	}
	return object(value)
}

func (d *DigitalOcean) pages(ctx context.Context, path, key, kind string) ([]any, error) {
	all := []any{}
	for page := 1; ; page++ {
		query := url.Values{"page": {strconv.Itoa(page)}, "per_page": {"50"}}
		if kind != "" {
			query.Set("type", kind)
		}
		value, err := d.request(ctx, http.MethodGet, path, query, nil)
		if err != nil {
			return nil, err
		}
		items, err := list(value.Get(key))
		if err != nil {
			return nil, err
		}
		all = append(all, items...)
		if apiwrite.Blank(phpvalue.Dig(value, "links.pages.next")) {
			return all, nil
		}
	}
}

func (d *DigitalOcean) available(ctx context.Context, path, key, kind, flag string) ([]any, error) {
	items, err := d.pages(ctx, path, key, kind)
	if err != nil {
		return nil, err
	}
	return filter(items, func(item *apiwrite.Map) bool { return trueOrMissing(item, flag) })
}

func (d *DigitalOcean) Regions(ctx context.Context) ([]any, error) {
	return d.available(ctx, "/regions", "regions", "", "available")
}
func (d *DigitalOcean) Sizes(ctx context.Context) ([]any, error) {
	return d.available(ctx, "/sizes", "sizes", "", "available")
}
func (d *DigitalOcean) Images(ctx context.Context) ([]any, error) {
	return d.available(ctx, "/images", "images", "distribution", "public")
}
func (d *DigitalOcean) SSHKeys(ctx context.Context) ([]any, error) {
	return d.pages(ctx, "/account/keys", "ssh_keys", "")
}
func (d *DigitalOcean) Droplets(ctx context.Context) ([]any, error) {
	return d.pages(ctx, "/droplets", "droplets", "")
}

func (d *DigitalOcean) resource(ctx context.Context, method, path, key string, body *apiwrite.Map) (*apiwrite.Map, error) {
	value, err := d.request(ctx, method, path, nil, body)
	if err != nil {
		return nil, err
	}
	return object(value.Get(key))
}

func (d *DigitalOcean) UploadSSHKey(ctx context.Context, name, publicKey string) (*apiwrite.Map, error) {
	return d.resource(ctx, http.MethodPost, "/account/keys", "ssh_key", apiwrite.M("name", name, "public_key", publicKey))
}

// CreateDroplet orders a server. PHP repeats this request after a 5xx or a
// timeout, which can order a second one. Go does not.
func (d *DigitalOcean) CreateDroplet(ctx context.Context, params *apiwrite.Map) (*apiwrite.Map, error) {
	return d.resource(ctx, http.MethodPost, "/droplets", "droplet", params)
}

func droplet(id int64) string { return "/droplets/" + strconv.FormatInt(id, 10) }

func (d *DigitalOcean) Droplet(ctx context.Context, id int64) (*apiwrite.Map, error) {
	return d.resource(ctx, http.MethodGet, droplet(id), "droplet", nil)
}

func (d *DigitalOcean) PowerOnDroplet(ctx context.Context, id int64) error {
	_, err := d.resource(ctx, http.MethodPost, droplet(id)+"/actions", "action", apiwrite.M("type", "power_on"))
	return err
}

func (d *DigitalOcean) DeleteDroplet(ctx context.Context, id int64) error {
	_, err := d.request(ctx, http.MethodDelete, droplet(id), nil, nil)
	return err
}

// WaitForPublicIP reads the droplet again for up to 30 seconds.
func (d *DigitalOcean) WaitForPublicIP(ctx context.Context, server *apiwrite.Map, ipv4, ipv6 bool) (*apiwrite.Map, error) {
	return d.waitFor(ctx, server, 30, func(m *apiwrite.Map) bool { return DropletIP(m, ipv4, ipv6) != "" }, func(id any) (*apiwrite.Map, error) {
		return d.Droplet(ctx, apiwrite.Int(id))
	})
}

// DropletIP is getPublicIpAddress(): the public address, IPv4 first, or "".
func DropletIP(server *apiwrite.Map, ipv4, ipv6 bool) string {
	ip := ""
	if ipv4 {
		ip = dropletIP(server, "v4")
	}
	if ip == "" && ipv6 {
		ip = dropletIP(server, "v6")
	}
	return ip
}

func dropletIP(server *apiwrite.Map, version string) string {
	networks, _ := list(phpvalue.Dig(server, "networks."+version))
	return text(find(networks, func(network *apiwrite.Map) bool {
		return network.Get("type") == "public" && text(network.Get("ip_address")) != ""
	}).Get("ip_address"))
}

// FindDropletByIP returns nil when no droplet of the account has the address.
func (d *DigitalOcean) FindDropletByIP(ctx context.Context, ip string) (*apiwrite.Map, error) {
	droplets, err := d.Droplets(ctx)
	if err != nil {
		return nil, err
	}
	return find(droplets, func(server *apiwrite.Map) bool {
		for _, version := range []string{"v4", "v6"} {
			networks, _ := list(phpvalue.Dig(server, "networks."+version))
			if find(networks, func(network *apiwrite.Map) bool { return network.Get("ip_address") == ip }) != nil {
				return true
			}
		}
		return false
	}), nil
}
