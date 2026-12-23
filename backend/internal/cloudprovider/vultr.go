package cloudprovider

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/outbound"
	"app/internal/phpvalue"
)

// Vultr is VultrService.
type Vultr struct{ client }

func NewVultr(http *outbound.Client, token string) *Vultr {
	return &Vultr{client{http: http, token: token, base: "https://api.vultr.com/v2"}}
}

func (v *Vultr) request(ctx context.Context, method, path string, query url.Values, body *apiwrite.Map) (*apiwrite.Map, error) {
	response, value, err := v.send(ctx, method, path, query, body, outbound.Retry{Times: 3, Delay: outbound.Backoff(100 * time.Millisecond), When: knownOutcome(method)})
	if err != nil {
		return nil, err
	}
	if !response.Successful() {
		message := any("Unknown error")
		if failure, ok := value.(*apiwrite.Map); ok && failure.Has("error") {
			message = failure.Get("error")
		}
		return nil, newAPIError("Vultr", response, message, nil, nil)
	}
	return object(value)
}

func (v *Vultr) pages(ctx context.Context, path, key string) ([]any, error) {
	all := []any{}
	query := url.Values{"per_page": {"100"}}
	for {
		value, err := v.request(ctx, http.MethodGet, path, query, nil)
		if err != nil {
			return nil, err
		}
		items, err := list(value.Get(key))
		if err != nil {
			return nil, err
		}
		all = append(all, items...)
		next, ok := phpvalue.ParseURL(text(Get(value, "meta.links.next")))
		parameters, _ := url.ParseQuery(next.Query)
		if !ok || !parameters.Has("cursor") {
			return all, nil
		}
		query.Set("cursor", parameters.Get("cursor"))
	}
}

func (v *Vultr) Regions(ctx context.Context) ([]any, error) {
	return v.pages(ctx, "/regions", "regions")
}
func (v *Vultr) Plans(ctx context.Context) ([]any, error) { return v.pages(ctx, "/plans", "plans") }
func (v *Vultr) OperatingSystems(ctx context.Context) ([]any, error) {
	return v.pages(ctx, "/os", "os")
}
func (v *Vultr) SSHKeys(ctx context.Context) ([]any, error) {
	return v.pages(ctx, "/ssh-keys", "ssh_keys")
}
func (v *Vultr) Instances(ctx context.Context) ([]any, error) {
	return v.pages(ctx, "/instances", "instances")
}

func (v *Vultr) resource(ctx context.Context, method, path, key string, body *apiwrite.Map) (*apiwrite.Map, error) {
	value, err := v.request(ctx, method, path, nil, body)
	if err != nil {
		return nil, err
	}
	return object(value.Get(key))
}

func (v *Vultr) UploadSSHKey(ctx context.Context, name, publicKey string) (*apiwrite.Map, error) {
	return v.resource(ctx, http.MethodPost, "/ssh-keys", "ssh_key", apiwrite.M("name", name, "ssh_key", publicKey))
}

// CreateInstance orders a server. PHP repeats this request after a 5xx or a
// timeout, which can order a second one. Go does not.
func (v *Vultr) CreateInstance(ctx context.Context, params *apiwrite.Map) (*apiwrite.Map, error) {
	if script := params.Get("user_data"); apiwrite.Bool(script) {
		params.Set("user_data", base64.StdEncoding.EncodeToString([]byte(apiwrite.String(script))))
	}
	return v.resource(ctx, http.MethodPost, "/instances", "instance", params)
}

// instance keeps "/" and "?" of an id inside the path segment, as rawurlencode() does.
func instance(id string) string {
	return "/instances/" + strings.ReplaceAll(url.QueryEscape(id), "+", "%20")
}

func (v *Vultr) Instance(ctx context.Context, id string) (*apiwrite.Map, error) {
	return v.resource(ctx, http.MethodGet, instance(id), "instance", nil)
}

func (v *Vultr) StartInstance(ctx context.Context, id string) error {
	_, err := v.request(ctx, http.MethodPost, instance(id)+"/start", nil, nil)
	return err
}

func (v *Vultr) DeleteInstance(ctx context.Context, id string) error {
	_, err := v.request(ctx, http.MethodDelete, instance(id), nil, nil)
	return err
}

// WaitForPublicIP reads the instance again for up to 6 seconds.
func (v *Vultr) WaitForPublicIP(ctx context.Context, server *apiwrite.Map, disableIPv4, ipv6 bool) (*apiwrite.Map, error) {
	return v.waitFor(ctx, server, 6, func(m *apiwrite.Map) bool { return VultrIP(m, disableIPv4, ipv6) != "" }, func(id any) (*apiwrite.Map, error) {
		return v.Instance(ctx, apiwrite.String(id))
	})
}

// VultrIP is getPublicIp(): the public address, IPv4 first, or "".
func VultrIP(server *apiwrite.Map, disableIPv4, ipv6 bool) string {
	usable := func(key string) string {
		if ip := text(server.Get(key)); ip != "0.0.0.0" && ip != "::" {
			return ip
		}
		return ""
	}
	ip := ""
	if !disableIPv4 {
		ip = usable("main_ip")
	}
	if ip == "" && ipv6 {
		ip = usable("v6_main_ip")
	}
	return ip
}

// FindInstanceByIP returns nil when no instance of the account has the address.
func (v *Vultr) FindInstanceByIP(ctx context.Context, ip string) (*apiwrite.Map, error) {
	instances, err := v.Instances(ctx)
	if err != nil {
		return nil, err
	}
	return find(instances, func(server *apiwrite.Map) bool {
		return server.Get("main_ip") == ip || server.Get("v6_main_ip") == ip
	}), nil
}
