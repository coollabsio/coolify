package cloudprovider

import (
	"context"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/outbound"
	"app/internal/phpvalue"
)

// Hetzner is HetznerService.
type Hetzner struct{ client }

func NewHetzner(http *outbound.Client, token string) *Hetzner {
	return &Hetzner{client{http: http, token: token, base: "https://api.hetzner.cloud/v1"}}
}

func (h *Hetzner) request(ctx context.Context, method, path string, query url.Values, body *apiwrite.Map) (any, error) {
	response, value, err := h.send(ctx, method, path, query, body, outbound.Retry{Times: 3, Delay: untilReset, When: func(err error) bool {
		status := statusOf(err)
		return status == http.StatusTooManyRequests || (status == 0 || status >= 500) && method != http.MethodPost
	}})
	if err != nil {
		return nil, err
	}
	if !response.Successful() {
		message := any("Unknown error")
		if failure, ok := phpvalue.Dig(value, "error").(*apiwrite.Map); ok && failure.Has("message") {
			message = failure.Get("message")
		}
		fields, _ := list(phpvalue.Dig(value, "error.details.fields"))
		names := make([]any, len(fields))
		for i, field := range fields {
			names[i] = phpvalue.Dig(field, "name")
		}
		return nil, newAPIError("Hetzner", response, message, phpvalue.Dig(value, "error.code"), names)
	}
	return value, nil
}

func (h *Hetzner) pages(ctx context.Context, path, key string) ([]any, error) {
	all := []any{}
	for page := any(int64(1)); page != nil; {
		query := url.Values{"page": {apiwrite.String(page)}, "per_page": {"50"}}
		if key == "images" {
			query.Set("type", "system")
		}
		value, err := h.request(ctx, http.MethodGet, path, query, nil)
		if err != nil {
			return nil, err
		}
		items, err := list(phpvalue.Dig(value, key))
		if err != nil {
			return nil, err
		}
		all = append(all, items...)
		page = phpvalue.Dig(value, "meta.pagination.next_page")
	}
	return all, nil
}

func (h *Hetzner) resource(ctx context.Context, method, path, key string, body *apiwrite.Map) (*apiwrite.Map, error) {
	value, err := h.request(ctx, method, path, nil, body)
	if err != nil {
		return nil, err
	}
	return object(phpvalue.Dig(value, key))
}

func (h *Hetzner) Locations(ctx context.Context) ([]any, error) {
	return h.pages(ctx, "/locations", "locations")
}
func (h *Hetzner) Images(ctx context.Context) ([]any, error) {
	return h.pages(ctx, "/images", "images")
}
func (h *Hetzner) SSHKeys(ctx context.Context) ([]any, error) {
	return h.pages(ctx, "/ssh_keys", "ssh_keys")
}
func (h *Hetzner) Firewalls(ctx context.Context) ([]any, error) {
	return h.pages(ctx, "/firewalls", "firewalls")
}
func (h *Hetzner) Networks(ctx context.Context) ([]any, error) {
	return h.pages(ctx, "/networks", "networks")
}
func (h *Hetzner) Servers(ctx context.Context) ([]any, error) {
	return h.pages(ctx, "/servers", "servers")
}

// ServerTypes gives the types that can be ordered now. Each type keeps only the
// locations where it is in stock and not deprecated. A nil location means all.
func (h *Hetzner) ServerTypes(ctx context.Context, location *string, includeOutOfStock bool) ([]any, error) {
	types, err := h.pages(ctx, "/server_types", "server_types")
	if err != nil {
		return nil, err
	}
	var broken error
	out, err := filter(types, func(item *apiwrite.Map) bool {
		if item.Get("deprecated") == true {
			return false
		}
		places, err := list(item.Get("locations"))
		if err == nil {
			places, err = filter(places, func(place *apiwrite.Map) bool {
				return !apiwrite.Bool(place.Get("deprecation")) && (includeOutOfStock || trueOrMissing(place, "available"))
			})
		}
		if err != nil {
			broken = err
			return false
		}
		item.Set("locations", places)
		if location == nil {
			return len(places) > 0
		}
		return find(places, func(place *apiwrite.Map) bool { return place.Get("name") == *location }) != nil
	})
	if broken != nil {
		return nil, broken
	}
	return out, err
}

func (h *Hetzner) UploadSSHKey(ctx context.Context, name, publicKey string) (*apiwrite.Map, error) {
	return h.resource(ctx, http.MethodPost, "/ssh_keys", "ssh_key", apiwrite.M("name", name, "public_key", publicKey))
}

// CreateServer orders a server. It is never sent again after an unknown outcome.
func (h *Hetzner) CreateServer(ctx context.Context, params *apiwrite.Map) (*apiwrite.Map, error) {
	return h.resource(ctx, http.MethodPost, "/servers", "server", params)
}

func hetznerServer(id int64) string { return "/servers/" + strconv.FormatInt(id, 10) }

func (h *Hetzner) EnableServerBackup(ctx context.Context, id int64) error {
	_, err := h.resource(ctx, http.MethodPost, hetznerServer(id)+"/actions/enable_backup", "action", nil)
	return err
}

func (h *Hetzner) PowerOnServer(ctx context.Context, id int64) error {
	_, err := h.resource(ctx, http.MethodPost, hetznerServer(id)+"/actions/poweron", "action", nil)
	return err
}

func (h *Hetzner) Server(ctx context.Context, id int64) (*apiwrite.Map, error) {
	return h.resource(ctx, http.MethodGet, hetznerServer(id), "server", nil)
}

func (h *Hetzner) DeleteServer(ctx context.Context, id int64) error {
	_, err := h.request(ctx, http.MethodDelete, hetznerServer(id), nil, nil)
	return err
}

// FindServerByIP returns nil when no server of the account has the address.
func (h *Hetzner) FindServerByIP(ctx context.Context, ip string) (*apiwrite.Map, error) {
	servers, err := h.Servers(ctx)
	if err != nil {
		return nil, err
	}
	ip = NormalizeIPAddress(ip)
	address, _ := netip.ParseAddr(ip)
	return find(servers, func(server *apiwrite.Map) bool {
		if v4 := text(phpvalue.Dig(server, "public_net.ipv4.ip")); v4 != "" && NormalizeIPAddress(v4) == ip {
			return true
		}
		// Hetzner returns the IPv6 network (2a01:4f8:c016:bd23::/64), not the server address.
		network, err := netip.ParsePrefix(text(phpvalue.Dig(server, "public_net.ipv6.ip")))
		return err == nil && address.Is6() && network.Contains(address)
	}), nil
}

// NormalizeIPAddress is normalizeIpAddress(): an IPv6 address without brackets
// in its short form.
func NormalizeIPAddress(value string) string {
	value = phpvalue.Trim(value)
	if address, err := netip.ParseAddr(strings.Trim(value, "[]")); err == nil && address.Is6() && address.Zone() == "" {
		return address.String()
	}
	return value
}

// HetznerServerIPv6 is hetznerServerIpv6(): the first address of the network
// that Hetzner reports, or "".
func HetznerServerIPv6(network string) string {
	text, _, isNetwork := strings.Cut(network, "/")
	address, err := netip.ParseAddr(text)
	if err != nil || !address.Is6() || address.Zone() != "" {
		return ""
	}
	if isNetwork {
		bytes := address.As16()
		bytes[15] |= 1
		address = netip.AddrFrom16(bytes)
	}
	return address.String()
}
