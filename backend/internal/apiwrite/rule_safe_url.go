package apiwrite

import (
	"context"
	"net/http"
	"strings"

	"app/internal/outbound"
	"app/internal/phpvalue"
)

// AdvancedSettingsURL is route('settings.advanced') for this request.
func (c *Call) AdvancedSettingsURL() string { return requestRoot(c.R) + "/settings/advanced" }

// requestRoot is the root URL that Laravel builds from the request. TrustProxies
// accepts the forwarded headers of every proxy.
func requestRoot(r *http.Request) string {
	forwarded := func(name string) string {
		first, _, _ := strings.Cut(r.Header.Get(name), ",")
		return strings.TrimSpace(first)
	}
	scheme, host := "http", r.Host
	if proto := phpvalue.ASCIILower(forwarded("X-Forwarded-Proto")); proto == "https" || proto == "on" || proto == "ssl" || proto == "1" || proto == "" && r.TLS != nil {
		scheme = "https"
	}
	if name := forwarded("X-Forwarded-Host"); name != "" {
		host = name
	}
	if host == "" {
		host = "localhost" // One request from the comparison harness.
	}
	if port := forwarded("X-Forwarded-Port"); port != "" {
		if i := strings.LastIndexByte(host, ':'); i > strings.LastIndexByte(host, ']') {
			host = host[:i]
		}
		host += ":" + port
	}
	if standard := map[string]string{"http": ":80", "https": ":443"}[scheme]; strings.HasSuffix(host, standard) {
		host = strings.TrimSuffix(host, standard)
	}
	return scheme + "://" + host
}

// SafeWebhookURL is App\Rules\SafeWebhookUrl. Pass outbound.Rule{} for
// `new SafeWebhookUrl`, or c.HTTP.GitSource() for SafeWebhookUrl::forGitSource().
func (c *Call) SafeWebhookURL(rule outbound.Rule) RuleFunc {
	return SafeURL(c.Ctx, c.HTTP, rule, c.AdvancedSettingsURL())
}

// SafeURL is App\Rules\SafeWebhookUrl. settings is the URL of the advanced settings page.
func SafeURL(ctx context.Context, client *outbound.Client, rule outbound.Rule, settings string) RuleFunc {
	return func(_ *Validation, attribute string, value any) []string {
		text, ok := value.(string)
		if !ok {
			return []string{"The :attribute must be a valid URL."}
		}
		message := client.Validate(ctx, rule, ":attribute", text, settings)
		if message == "" {
			return nil
		}
		if strings.Contains(message, " points to a local or private address ") {
			// PHP puts the raw attribute name in only this message.
			message = strings.Replace(message, ":attribute", attribute, 1)
		}
		return []string{message}
	}
}

// SafeSMTPHost is App\Rules\SafeSmtpHost.
func (c *Call) SafeSMTPHost(_ *Validation, _ string, value any) []string {
	return SafeSMTPHost(c.Ctx, c.HTTP, value, c.AdvancedSettingsURL(), func() bool {
		admin, err := c.IsInstanceAdmin()
		return err == nil && admin
	})
}

// SafeSMTPHost is SafeSmtpHost for a user. settings is the URL of the advanced settings page, which only an instance admin can open.
func SafeSMTPHost(ctx context.Context, client *outbound.Client, value any, settings string, admin func() bool) []string {
	if Blank(value) {
		return nil
	}
	text, _ := value.(string)
	switch client.CheckSMTPHost(ctx, text) {
	case outbound.HostAllowed:
		return nil
	case outbound.HostInvalid:
		return []string{"The SMTP host must be a valid hostname or IP address."}
	case outbound.HostUnresolved:
		return []string{"The SMTP host could not be resolved."}
	case outbound.HostLinkLocal:
		return []string{"The SMTP host must not point to link-local addresses."}
	}
	if admin() {
		return []string{"The SMTP host points to a local or private address that is not allowed. Configure allowed internal targets: " + settings + "#endpoint-section"}
	}
	return []string{"The SMTP host points to a local or private address that is not allowed. Ask your Coolify administrator to allow this host."}
}

// IsInstanceAdmin is isInstanceAdmin(): an admin or owner of the root team, also
// when the token belongs to another team.
func (c *Call) IsInstanceAdmin() (bool, error) {
	return c.Exists("team_user WHERE team_id=0 AND user_id=$1 AND role IN ('admin','owner')", c.P.UserID)
}
