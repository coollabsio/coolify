package domains

import (
	"net"
	"slices"
	"strings"

	"app/handlers/web/resources"
	"app/internal/config"
	"app/internal/dns"
	"app/internal/domainconnect"
	"app/internal/webauth"
	"app/models"
)

// Cloudflare Domain Connect works only on Coolify Cloud.
const (
	noDomainConnect    = "Automated DNS configuration is only available on Coolify Cloud when Domain Connect is configured."
	noDomainConnectKey = "Automated DNS configuration is only available on Coolify Cloud when a Domain Connect private key is configured."
	noDomainYet        = "Add at least one domain before configuring DNS on Cloudflare."
)

// connectKey is the signing key of the instance settings, or else of the environment. It is empty without one.
func (s *domainSet) connectKey() (string, error) {
	if !s.Unit.Cloud {
		return "", nil
	}
	settings, err := models.Load[models.InstanceSettings](s.Unit.Ctx, "id=0")
	if err != nil {
		return "", err
	}
	key := ""
	if settings != nil {
		key = settings.DomainConnectPrivateKey.Text(s.Unit.Crypt)
	}
	if strings.TrimSpace(key) == "" {
		key = config.Get().Domains.PrivateKey
	}
	if strings.TrimSpace(key) == "" {
		return "", nil
	}
	return domainconnect.NormalizeKey(key), nil
}

func OpenCloudflare(p *resources.Page) (*webauth.Response, error) {
	typed, err := candidates(p)
	if err != nil {
		return nil, err
	}
	s, err := changeable(p)
	if err != nil {
		return nil, err
	}
	key, err := s.connectKey()
	if err != nil {
		return nil, err
	}
	r, names := &domainResult{}, s.hostnames(true, typed...)
	switch {
	case key == "":
		r.toast("error", noDomainConnect)
	case len(names) == 0:
		r.toast("error", noDomainYet)
	case s.addresses.First() == "":
		r.toast("error", dns.NoPublicAddressMessage)
	}
	return domainAnswer(p, r, "cloudflareOpen", len(r.toasts) == 0, "cloudflareHosts", names)
}

func ApplyCloudflare(p *resources.Page) (*webauth.Response, error) {
	typed, err := candidates(p)
	if err != nil {
		return nil, err
	}
	s, err := changeable(p)
	if err != nil {
		return nil, err
	}
	key, err := s.connectKey()
	if err != nil {
		return nil, err
	}
	r := &domainResult{}
	open := s.connect(r, key, s.hostnames(true, typed...))
	return domainAnswer(p, r, "cloudflareOpen", open)
}

// connect adds the addresses that the browser opens. It tells whether the dialog stays open.
func (s *domainSet) connect(r *domainResult, key string, names []string) bool {
	address := s.addresses.First()
	switch {
	case key == "":
		r.toast("error", noDomainConnectKey)
		return true
	case s.address == nil || net.ParseIP(*s.address) == nil:
		r.toast("error", "A resolvable server IP is required before autoconfiguring DNS. Set a public IP on the server (or instance settings for localhost).")
		return true
	case address == "":
		r.toast("error", dns.NoPublicAddressMessage)
		return false
	case len(names) == 0:
		r.toast("error", noDomainYet)
		return true
	}
	var urls []string
	for _, name := range names {
		url, err := domainconnect.URL(key, name, address)
		if err != nil {
			r.toast("error", err.Error())
			return true
		}
		if !slices.Contains(urls, url) {
			urls = append(urls, url)
		}
	}
	r.urls = urls
	return false
}
