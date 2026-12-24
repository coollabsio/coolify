package servertransfer

import (
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/dockerconf"
	"app/internal/outbound"
	"app/internal/phpvalue"
)

// ValidateInstanceURL is ServerTransferMigrator::validateInstanceUrl(). The
// transfer sends credentials to the URL, so it must be a public https address,
// or a local one in development.
func ValidateInstanceURL(c *apiwrite.Call, address string) (string, error) {
	return validateInstanceURL(c.Unit, address, c.AdvancedSettingsURL())
}

// validateInstanceURL also works without a request. settings is the page that allows private addresses.
func validateInstanceURL(u *apiwrite.Unit, address, settings string) (string, error) {
	address = strings.TrimRight(phpvalue.Trim(address), "/")
	if address == "" || !outbound.ValidURL(address) {
		return "", Problem("A valid target instance URL is required (e.g. https://coolify.example.com).")
	}
	if localTarget(address) {
		return address, nil
	}
	if !strings.HasPrefix(strings.ToLower(address), "https:") {
		return "", Problem("The target instance URL must use https, because the transfer sends credentials.")
	}
	if message := u.HTTP.Validate(u.Ctx, outbound.Rule{}, ":attribute", address, settings); message != "" {
		if strings.Contains(message, " points to a local or private address ") {
			message = strings.Replace(message, ":attribute", "target_url", 1) // As in Call.SafeWebhookURL.
		}
		return "", Problem(strings.ReplaceAll(message, ":attribute", "target url"))
	}
	return address, nil
}

func localTarget(address string) bool {
	parsed, err := url.Parse(address)
	return dockerconf.Dev() && err == nil && slices.Contains([]string{"http", "https"}, strings.ToLower(parsed.Scheme)) &&
		slices.Contains([]string{"localhost", "127.0.0.1", "host.docker.internal"}, strings.ToLower(parsed.Hostname()))
}

var loopbackURL = regexp.MustCompile(`(?i)^(https?://)(?:localhost|127\.0\.0\.1)([:/]|$)`)

// normalizeTarget reaches an instance on the development host from a container.
func normalizeTarget(u *apiwrite.Unit, address, settings string) (string, error) {
	address, err := validateInstanceURL(u, address, settings)
	if err != nil || !localTarget(address) {
		return address, err
	}
	for _, file := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(file); err == nil {
			return loopbackURL.ReplaceAllString(address, "${1}host.docker.internal${2}"), nil
		}
	}
	return address, nil
}

func normalizeToken(token string) (string, error) {
	token = phpvalue.Trim(token)
	if len(token) >= 7 && strings.EqualFold(token[:7], "bearer ") {
		token = phpvalue.Trim(token[7:])
	}
	if token == "" {
		return "", Problem("A target instance API token is required (root or write + deploy).")
	}
	return token, nil
}

// AuditURL is auditUrl(): the URL without user info, query and fragment.
func AuditURL(address string) any {
	if address == "" {
		return nil
	}
	parts, ok := phpvalue.ParseURL(address)
	if !ok || parts.Scheme == "" || parts.Host == "" {
		return "[invalid-url]"
	}
	out := parts.Scheme + "://" + parts.Host
	if parts.HasPort {
		out += ":" + strconv.Itoa(parts.Port)
	}
	return out + parts.Path
}
