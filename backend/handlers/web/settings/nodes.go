package settings

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/inertia"
	"app/internal/nodelink"
	"app/internal/nodetrust"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webform"
	"app/internal/webshell"
	"app/models"
)

var digitsAndDots = regexp.MustCompile(`^[\d.]+$`)

// SaveNodesEnabled is Web\Settings\AdvancedController::saveNodesEnabled() (Livewire saveNodesEnabled()).
func SaveNodesEnabled(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return nil, webauth.Forbidden
	}
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("enabled", "required", "boolean")); errs.Any() {
		return c.JSON(http.StatusUnprocessableEntity, inertia.P("message", errs.Summary(), "errors", errs))
	}
	enabled := in.Boolean("enabled", false)
	err := change(c, func(u *apiwrite.Unit, settings *apiwrite.Record) error {
		if err := settings.Set("is_nodes_enabled", enabled); err != nil {
			return err
		}
		return save(u, settings, settingsUpdated, "advanced")
	})
	if err != nil {
		if text, ok := webform.CommandErrorText(err); ok {
			webshell.FlashToast(c, webshell.Toast("error", text))
			return showAdvanced(c, nil, nil)
		}
		return nil, err
	}
	return c.Location(advancedPageURL(c)), nil
}

func advancedPageURL(c *webauth.Context) string {
	location := c.Path("settings.advanced")
	if sender, err := url.Parse(c.R.Header.Get("Referer")); err == nil &&
		strings.EqualFold(sender.Hostname(), webauth.Hostname(c.Host())) && sender.RawQuery != "" {
		location += "?" + sender.RawQuery
	}
	return location
}

func fluxHostRule(_ *apiwrite.Validation, _ string, value any) []string {
	host, ok := value.(string)
	if !ok {
		return nil
	}
	if net.ParseIP(host) != nil {
		return nil
	}
	if apiwrite.ValidHostname(nil, "host", host) == nil && !digitsAndDots.MatchString(host) {
		return nil
	}
	return []string{"Use a DNS name or an IP address without a scheme or port."}
}

// SaveFluxURL is Web\Settings\AdvancedController::saveFluxUrl() (Livewire saveFluxUrl()).
func SaveFluxURL(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return nil, webauth.Forbidden
	}
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("host", "nullable", "string"), apiwrite.F("port", "nullable", "string")); errs.Any() {
		return c.JSON(http.StatusUnprocessableEntity, inertia.P("message", errs.Summary(), "errors", errs))
	}
	var host *string
	if text := strings.TrimSpace(in.Text("host")); text != "" {
		value := strings.ToLower(text)
		host = &value
	}
	var portText any
	if text, ok := in.Get("port").(string); ok && strings.TrimSpace(text) != "" {
		portText = text
	}
	values := apiwrite.M("flux_host", nil, "flux_port", nil)
	if host != nil {
		values.Set("flux_host", *host)
	}
	if portText != nil {
		values.Set("flux_port", portText)
	}
	errs := (apiwrite.Input{Map: values}).Validate(nil,
		apiwrite.F("flux_host", "nullable", "string", "max:253", fluxHostRule),
		apiwrite.F("flux_port", "nullable", "integer", "min:1", "max:65535"))
	if errs.Any() {
		return c.JSON(http.StatusUnprocessableEntity, inertia.P("message", errs.Summary(), "errors", errs))
	}
	var port *int64
	if portText != nil {
		value := apiwrite.Int(portText)
		port = &value
	}
	err := change(c, func(u *apiwrite.Unit, settings *apiwrite.Record) error {
		if err := settings.Set("flux_host", host); err != nil {
			return err
		}
		if err := settings.Set("flux_port", port); err != nil {
			return err
		}
		return save(u, settings, settingsUpdated, "advanced")
	})
	if err != nil {
		if text, ok := webform.CommandErrorText(err); ok {
			return fluxURLError(c, text)
		}
		return nil, err
	}

	message := "Flux URL saved."
	ctx := c.Acting().Context(c)
	needRenew, identity, err := fluxURLCertificateNeedsRenew(ctx, c.Acting())
	if err != nil {
		return fluxURLError(c, err.Error())
	}
	if needRenew {
		err = c.Acting().InTx(ctx, func(u *apiwrite.Unit) error {
			_, err := nodelink.RenewCertificate(u.Ctx, u.Crypt)
			return err
		})
		if err != nil {
			if text, ok := webform.CommandErrorText(err); ok {
				return fluxURLError(c, text)
			}
			return fluxURLError(c, err.Error())
		}
		if err := nodetrust.ReloadCertificate(ctx); err != nil {
			return fluxURLError(c, err.Error())
		}
		message = "Flux URL saved. Flux restarted with a certificate for " + identity + "."
	}
	return c.JSON(http.StatusOK, inertia.P("host", nullableString(host), "toast", webshell.TitledToast("success", "Success", message)))
}

func fluxURLError(c *webauth.Context, message string) (*webauth.Response, error) {
	return c.JSON(http.StatusUnprocessableEntity, inertia.P("message", phpvalue.EscapeHTML(message)))
}

// fluxURLCertificateNeedsRenew is the check of UpdateFluxUrl::handle() after the save. identity is the first name of the
// server certificate, which is the host of the connection address.
func fluxURLCertificateNeedsRenew(ctx context.Context, s *apiwrite.Service) (bool, string, error) {
	address, err := nodelink.PublicURL(ctx)
	if err != nil {
		return false, "", err
	}
	identity := address.Hostname()
	active, err := models.First[models.FluxCertificate](ctx, "", "state='active'")
	if err != nil {
		return false, "", err
	}
	if active == nil {
		return false, identity, nil
	}
	identities := []string{}
	if decoded, ok := active.Identities.Decode().([]any); ok {
		for _, item := range decoded {
			if text, ok := item.(string); ok {
				identities = append(identities, text)
			}
		}
	}
	if contains(identities, identity) {
		return false, identity, nil
	}
	used, err := nodelink.InUse(ctx)
	if err != nil || !used {
		return false, identity, err
	}
	return true, identity, nil
}

func contains(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}

// AdvancedNodeProps are the nodes and flux props of Settings/Advanced (Web\Settings\AdvancedController::render()).
func AdvancedNodeProps(instance *models.InstanceSettings) (nodes, flux inertia.Props, err error) {
	nodes = inertia.P("enabled", instance != nil && instance.IsNodesEnabled)
	var host, port any
	if instance.FluxHost != nil {
		host = *instance.FluxHost
	}
	if instance.FluxPort != nil {
		port = strconv.FormatInt(*instance.FluxPort, 10)
	}
	var fluxURL, defaultHost any
	if value, err := fluxURLValue(instance); err == nil {
		fluxURL = value
	}
	if value := defaultFluxHost(instance); value != "" {
		defaultHost = value
	}
	flux = inertia.P(
		"host", host, "port", port, "defaultPort", strconv.Itoa(config.Get().Nodes.Port),
		"fluxUrl", fluxURL, "fluxDefaultHost", defaultHost,
		"fluxUrlFromEnvironment", config.Get().Nodes.PublicURL != "",
	)
	return nodes, flux, nil
}

func fluxURLValue(instance *models.InstanceSettings) (string, error) {
	if fixed := config.Get().Nodes.PublicURL; fixed != "" {
		trimmed := strings.TrimRight(fixed, "/")
		address, err := url.Parse(trimmed)
		if err != nil || address.Scheme != "https" || address.Hostname() == "" {
			return "", errors.New("FLUX_PUBLIC_URL must be an https URL")
		}
		return trimmed, nil
	}
	host := ""
	if instance.FluxHost != nil {
		host = *instance.FluxHost
	}
	if host == "" && instance.FQDN != nil {
		if address, err := url.Parse(*instance.FQDN); err == nil {
			host = address.Hostname()
		}
	}
	if host == "" {
		host = firstNonEmpty(instance.PublicIPv4, instance.PublicIPv6)
	}
	port := int64(config.Get().Nodes.Port)
	if instance.FluxPort != nil && *instance.FluxPort != 0 {
		port = *instance.FluxPort
	}
	if host == "" || port < 1 || port > 65535 {
		return "", errors.New("Flux URL configuration is invalid. Set the Flux URL in Settings > Advanced.")
	}
	return "https://" + net.JoinHostPort(host, strconv.FormatInt(port, 10)), nil
}

func defaultFluxHost(instance *models.InstanceSettings) string {
	host := ""
	if instance.FQDN != nil {
		if address, err := url.Parse(*instance.FQDN); err == nil {
			host = address.Hostname()
		}
	}
	if host == "" {
		host = firstNonEmpty(instance.PublicIPv4, instance.PublicIPv6)
	}
	return host
}

func firstNonEmpty(values ...*string) string {
	for _, value := range values {
		if value != nil && *value != "" {
			return *value
		}
	}
	return ""
}
