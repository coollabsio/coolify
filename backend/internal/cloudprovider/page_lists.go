package cloudprovider

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/outbound"
	"app/internal/phpvalue"
)

// lists collects the lists of a provider account. After the first error it asks for no more.
type lists struct {
	ctx context.Context
	out *apiwrite.Map
	err error
}

// load gets a list and sorts it by the fields of its items.
func (l *lists) load(name string, get func(context.Context) ([]any, error), by ...string) {
	if l.err != nil {
		return
	}
	var list []any
	if list, l.err = get(l.ctx); list == nil {
		list = []any{}
	}
	if len(by) > 0 {
		slices.SortStableFunc(list, func(a, b any) int { return compare(sortKey(a, by), sortKey(b, by)) })
	}
	l.out.Set(name, list)
}

// PageLists are the lists of the provider account for the "New server" page: Provision<provider>Server::providerData().
func PageLists(ctx context.Context, http *outbound.Client, provider, secret string) (*apiwrite.Map, error) {
	l := &lists{ctx: ctx, out: apiwrite.M()}
	switch provider {
	case "hetzner":
		api := NewHetzner(http, secret)
		l.load("locations", api.Locations)
		l.load("serverTypes", func(ctx context.Context) ([]any, error) { return api.ServerTypes(ctx, nil, true) })
		l.load("images", func(ctx context.Context) ([]any, error) {
			images, err := api.Images(ctx)
			return slices.DeleteFunc(images, func(image any) bool {
				return Get(image, "type") != "system" || Get(image, "deprecated") == true
			}), err
		}, "name")
		l.load("sshKeys", api.SSHKeys)
		l.load("firewalls", api.Firewalls, "name")
		l.load("networks", api.Networks, "name")
	case "vultr":
		api := NewVultr(http, secret)
		l.load("regions", api.Regions, "id")
		l.load("plans", api.Plans, "monthly_cost")
		l.load("operatingSystems", api.OperatingSystems, "name")
		l.load("sshKeys", api.SSHKeys)
	case "digitalocean":
		api := NewDigitalOcean(http, secret)
		l.load("regions", api.Regions)
		l.load("sizes", api.Sizes)
		l.load("images", api.Images, "distribution", "name")
		l.load("sshKeys", api.SSHKeys)
	case "hostinger":
		l.hostinger(NewHostinger(http, secret))
	}
	return l.out, l.err
}

// hostinger also derives the lists of the form: the template groups, the prices and the default template.
func (l *lists) hostinger(api *Hostinger) {
	from := func(get func(context.Context) (any, error)) func(context.Context) ([]any, error) {
		return func(ctx context.Context) ([]any, error) {
			list, err := get(ctx)
			return Items(list), err
		}
	}
	// Some tokens cannot read the keys and scripts, and the form works without them.
	readable := func(get func(context.Context) (any, error)) func(context.Context) ([]any, error) {
		return func(ctx context.Context) ([]any, error) {
			list, _ := get(ctx)
			return Items(list), nil
		}
	}
	l.load("dataCenters", from(api.DataCenters))
	l.load("templates", from(api.Templates), "name")
	l.load("prices", from(api.CatalogItems))
	l.load("publicKeys", readable(api.PublicKeys))
	l.load("postInstallScripts", readable(api.PostInstallScripts))
	if l.err != nil {
		return
	}
	system, apps := []any{}, []any{}
	var standard any
	for _, template := range Items(l.out.Get("templates")) {
		name := apiwrite.String(Get(template, "name"))
		if strings.Contains(name, " with ") {
			apps = append(apps, template)
			continue
		}
		system = append(system, template)
		if standard == nil && name == "Ubuntu 24.04 LTS" {
			standard = apiwrite.Int(Get(template, "id"))
		}
	}
	l.out.Delete("templates")
	l.out.Set("osTemplates", system)
	l.out.Set("appTemplates", apps)
	l.out.Set("defaultTemplateId", standard)
	l.out.Set("prices", priceOptions(Items(l.out.Get("prices"))))
}

// price is one billing period of a Hostinger plan.
type price struct {
	raw    any
	name   string
	size   int64
	months float64
}

// priceOptions are the prices of the catalog, sorted by plan size, then by billing period.
func priceOptions(catalog []any) []any {
	var prices []price
	for _, item := range catalog {
		name := Get(item, "name")
		if name == nil {
			name = Get(item, "id")
		}
		// hostingercom-vps-kvm4 has the size 4.
		_, number, _ := strings.Cut(apiwrite.String(Get(item, "id")), "-vps-kvm")
		size, _ := strconv.ParseInt(number, 10, 64)
		for _, raw := range Items(Get(item, "prices")) {
			prices = append(prices, price{raw, apiwrite.String(name), size, months(raw)})
		}
	}
	slices.SortStableFunc(prices, func(a, b price) int { return cmp.Or(cmp.Compare(a.size, b.size), cmp.Compare(a.months, b.months)) })
	options := []any{}
	for _, p := range prices {
		options = append(options, apiwrite.M("value", Get(p.raw, "id"), "label", p.label()))
	}
	return options
}

func months(raw any) float64 {
	period := float64(apiwrite.Int(Get(raw, "period")))
	switch Get(raw, "period_unit") {
	case "day":
		return period / 30
	case "week":
		return period * 7 / 30
	case "year":
		return period * 12
	case "none":
		return 1 << 62
	}
	return period
}

func (p price) label() string {
	field := func(standard any, names ...string) any {
		for _, name := range names {
			if value := Get(p.raw, name); value != nil {
				return value
			}
		}
		return standard
	}
	first := apiwrite.Int(field(int64(0), "first_period_price", "price"))
	renewal := apiwrite.Int(field(first, "price"))
	period, unit := apiwrite.Int(field(int64(1), "period")), apiwrite.String(field("month", "period_unit"))
	if period != 1 && period != -1 {
		unit += "s"
	}
	currency := strings.ToUpper(apiwrite.String(field("USD", "currency")))
	return fmt.Sprintf("%s — %s %.2f for %d %s, then %s %.2f", p.name, currency, float64(first)/100, period, unit, currency, float64(renewal)/100)
}

// sortKey joins several fields with a space, as the page of DigitalOcean does.
func sortKey(item any, by []string) any {
	if len(by) == 1 {
		return Get(item, by[0])
	}
	parts := make([]string, len(by))
	for i, field := range by {
		parts[i] = apiwrite.String(Get(item, field))
	}
	return strings.Join(parts, " ")
}

// compare is <=> for the numbers and texts of a provider.
func compare(a, b any) int {
	x, textA := a.(string)
	y, textB := b.(string)
	if textA || textB {
		if !textA {
			x = apiwrite.String(a)
		}
		if !textB {
			y = apiwrite.String(b)
		}
		return phpvalue.Compare(x, y)
	}
	return cmp.Compare(apiwrite.Float(a), apiwrite.Float(b))
}

// OutOfStock tells whether Hetzner has the server type at the location, but cannot sell it now.
func OutOfStock(serverTypes []any, name, location string) bool {
	i := slices.IndexFunc(serverTypes, func(kind any) bool { return Get(kind, "name") == name })
	if i < 0 {
		return false
	}
	places := Items(Get(serverTypes[i], "locations"))
	i = slices.IndexFunc(places, func(place any) bool { return Get(place, "name") == location })
	return i >= 0 && Get(places[i], "available") == false
}

func Items(value any) []any {
	switch v := value.(type) {
	case []any:
		return v
	case *apiwrite.Map:
		out := []any{}
		for _, key := range v.Keys() {
			out = append(out, v.Get(key))
		}
		return out
	}
	return nil
}
