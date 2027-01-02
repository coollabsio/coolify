package cloudprovider

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/outbound"
	"app/internal/phpvalue"
)

// HostingerErrorPrefix starts the text of each error that Hostinger sent.
const HostingerErrorPrefix = "Hostinger API error: "

// Hostinger is HostingerService.
type Hostinger struct{ client }

func NewHostinger(http *outbound.Client, token string) *Hostinger {
	return &Hostinger{client{http: http, token: token, base: "https://developers.hostinger.com", header: map[string]string{"Accept": "application/json", "Content-Type": "application/json"}}}
}

func (h *Hostinger) request(ctx context.Context, method, path string, query url.Values, body *apiwrite.Map) (any, error) {
	retry := outbound.Retry{Times: 1}
	if method == http.MethodGet {
		retry = outbound.Retry{Times: 3, Delay: outbound.Backoff(100 * time.Millisecond), When: func(err error) bool {
			status := statusOf(err)
			return status == 0 || status >= 500
		}}
	}
	response, value, err := h.send(ctx, method, path, query, body, retry)
	if err != nil {
		return nil, err
	}
	if !response.Successful() {
		message := phpvalue.Dig(value, "message")
		if message == nil {
			message = phpvalue.Dig(value, "error")
		}
		switch message.(type) {
		case nil:
			message = "Unknown error"
		case []any, *apiwrite.Map:
			return nil, errShape
		}
		return nil, &CodeError{HostingerErrorPrefix + apiwrite.String(message), response.Status}
	}
	switch value.(type) {
	case nil:
		return []any{}, nil
	case []any, *apiwrite.Map:
		return value, nil
	}
	return nil, errShape
}

func (h *Hostinger) get(ctx context.Context, path string) (any, error) {
	return h.request(ctx, http.MethodGet, path, nil, nil)
}

func (h *Hostinger) data(ctx context.Context, path string) (any, error) {
	value, err := h.get(ctx, path)
	if err != nil {
		return nil, err
	}
	switch items := phpvalue.Dig(value, "data").(type) {
	case nil:
		return []any{}, nil
	case []any, *apiwrite.Map:
		return items, nil
	}
	return nil, errShape
}

func (h *Hostinger) DataCenters(ctx context.Context) (any, error) {
	return h.get(ctx, "/api/vps/v1/data-centers")
}
func (h *Hostinger) Templates(ctx context.Context) (any, error) {
	return h.get(ctx, "/api/vps/v1/templates")
}
func (h *Hostinger) PublicKeys(ctx context.Context) (any, error) {
	return h.data(ctx, "/api/vps/v1/public-keys")
}
func (h *Hostinger) PostInstallScripts(ctx context.Context) (any, error) {
	return h.data(ctx, "/api/vps/v1/post-install-scripts")
}

var kvmPlan = regexp.MustCompile(`-vps-kvm\d+$`)

// CatalogItems gives the KVM plans. Game Panel plans share the VPS category but
// are not offered for Coolify servers.
func (h *Hostinger) CatalogItems(ctx context.Context) (any, error) {
	value, err := h.request(ctx, http.MethodGet, "/api/billing/v1/catalog", url.Values{"category": {"VPS"}}, nil)
	if err != nil {
		return nil, err
	}
	items, err := list(value)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(items, func(item any) bool { return !kvmPlan.MatchString(apiwrite.String(phpvalue.Dig(item, "id"))) }), nil
}

func (h *Hostinger) AttachPublicKeys(ctx context.Context, id int64, keys []any) error {
	ids := make([]any, len(keys))
	for i, key := range keys {
		ids[i] = apiwrite.Int(key)
	}
	_, err := h.request(ctx, http.MethodPost, "/api/vps/v1/public-keys/attach/"+strconv.FormatInt(id, 10), nil, apiwrite.M("ids", ids))
	return err
}

// PurchaseVirtualMachine orders and pays for a VPS. It never sends the order twice.
func (h *Hostinger) PurchaseVirtualMachine(ctx context.Context, item string, setup *apiwrite.Map) (*apiwrite.Map, error) {
	// Hostinger accepts only a fully qualified hostname and uses its own default otherwise.
	if !strings.Contains(apiwrite.String(setup.Get("hostname")), ".") {
		setup.Delete("hostname")
	}
	machines, err := h.VirtualMachines(ctx)
	if err != nil {
		return nil, err
	}
	existing := make([]any, len(machines))
	for i, machine := range machines {
		existing[i] = phpvalue.Dig(machine, "id")
	}
	value, err := h.request(ctx, http.MethodPost, "/api/vps/v1/virtual-machines", nil, apiwrite.M("item_id", item, "setup", setup))
	if err != nil {
		// Hostinger can charge for the VPS before its setup fails, so keep the VPS if one was created.
		machines, listErr := h.VirtualMachines(ctx)
		machine := find(machines, func(m *apiwrite.Map) bool { return !slices.Contains(existing, m.Get("id")) })
		if listErr != nil || machine == nil {
			return nil, err
		}
		return h.setupPurchased(ctx, machine, setup), nil
	}
	machine, _ := phpvalue.Dig(value, "virtual_machine").(*apiwrite.Map)
	if !apiwrite.Bool(machine.Get("id")) {
		order := "unknown"
		if id := phpvalue.Dig(value, "id"); id != nil {
			order = apiwrite.String(id)
		}
		return nil, &CodeError{"Hostinger order " + order + " is waiting for payment. Finish the VPS setup in hPanel.", http.StatusAccepted}
	}
	return machine, nil
}

func (h *Hostinger) setupPurchased(ctx context.Context, machine, setup *apiwrite.Map) *apiwrite.Map {
	if machine.Get("state") != "initial" {
		return machine
	}
	value, err := h.request(ctx, http.MethodPost, virtualMachine(apiwrite.Int(machine.Get("id")))+"/setup", nil, setup)
	if ready, shapeErr := object(value); err == nil && shapeErr == nil {
		return ready
	}
	return machine
}

func virtualMachine(id int64) string {
	return "/api/vps/v1/virtual-machines/" + strconv.FormatInt(id, 10)
}

func (h *Hostinger) VirtualMachine(ctx context.Context, id int64) (*apiwrite.Map, error) {
	value, err := h.get(ctx, virtualMachine(id))
	if err != nil {
		return nil, err
	}
	return object(value)
}

func (h *Hostinger) VirtualMachines(ctx context.Context) ([]any, error) {
	value, err := h.get(ctx, "/api/vps/v1/virtual-machines")
	if err != nil {
		return nil, err
	}
	return list(value)
}

func (h *Hostinger) StartVirtualMachine(ctx context.Context, id int64) error {
	_, err := h.request(ctx, http.MethodPost, virtualMachine(id)+"/start", nil, nil)
	return err
}

func (h *Hostinger) DisableAutoRenewal(ctx context.Context, subscription string) error {
	_, err := h.request(ctx, http.MethodDelete, "/api/billing/v1/subscriptions/"+subscription+"/auto-renewal/disable", nil, nil)
	return err
}

// WaitForPublicIP reads the VPS again for up to 10 seconds. The setup usually
// takes longer, so the status check fills in the address later.
func (h *Hostinger) WaitForPublicIP(ctx context.Context, machine *apiwrite.Map) (*apiwrite.Map, error) {
	return h.waitFor(ctx, machine, 10, func(m *apiwrite.Map) bool { return HostingerIP(m) != "" }, func(id any) (*apiwrite.Map, error) {
		return h.VirtualMachine(ctx, apiwrite.Int(id))
	})
}

// HostingerIP is getPublicIpAddress(): the public address, IPv4 first, or "".
func HostingerIP(machine *apiwrite.Map) string {
	for _, version := range []string{"ipv4", "ipv6"} {
		addresses, _ := list(machine.Get(version))
		if found := find(addresses, func(a *apiwrite.Map) bool { return text(a.Get("address")) != "" }); found != nil {
			return text(found.Get("address"))
		}
	}
	return ""
}

// FindVirtualMachineByIP returns nil when no VPS of the account has the address.
func (h *Hostinger) FindVirtualMachineByIP(ctx context.Context, ip string) (*apiwrite.Map, error) {
	machines, err := h.VirtualMachines(ctx)
	if err != nil {
		return nil, err
	}
	return find(machines, func(machine *apiwrite.Map) bool {
		for _, version := range []string{"ipv4", "ipv6"} {
			addresses, _ := list(machine.Get(version))
			if find(addresses, func(a *apiwrite.Map) bool { return a.Get("address") == ip }) != nil {
				return true
			}
		}
		return false
	}), nil
}
