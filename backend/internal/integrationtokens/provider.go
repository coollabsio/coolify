package integrationtokens

import (
	"errors"
	"slices"

	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/outbound"
)

var (
	dnsProviders  = []string{"cloudflare", "hetzner", "digitalocean"}
	providerNames = map[string]string{"cloudflare": "Cloudflare", "hetzner": "Hetzner DNS", "digitalocean": "DigitalOcean DNS",
		"doppler": "Doppler", "infisical": "Infisical", "vault": "HashiCorp Vault"}
)

func IsDNSProvider(provider string) bool { return slices.Contains(dnsProviders, provider) }

// ProviderError is the reply for a failed request to the provider of a token.
func ProviderError(provider string, err error) error {
	var connection *outbound.ConnectionError
	var refused *dns.Error
	switch {
	case errors.As(err, &connection):
		return apiwrite.FailMessage(502, "Could not connect to the "+providerNames[provider]+" API. Check the network connection of Coolify and try again.")
	case errors.As(err, &refused):
		return apiwrite.FailMessage(400, refused.Message)
	}
	return err
}

// Provider is $token->providerName(), and whether the provider is a DNS provider.
func Provider(provider string) (name string, forDNS bool) {
	return providerNames[provider], IsDNSProvider(provider)
}
