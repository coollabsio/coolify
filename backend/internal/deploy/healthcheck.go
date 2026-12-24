package deploy

import (
	"net/netip"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/remote"
)

var (
	checkCommand = apiwrite.Regex(`/^[a-zA-Z0-9 \-_.\/:=@,+]+$/`)
	checkMethod  = apiwrite.Regex(`/^[A-Z]+$/`)
	checkScheme  = apiwrite.Regex(`/^https?$/`)
	checkPath    = apiwrite.Regex(`#^[a-zA-Z0-9/\-_.~%,;]+$#`)
	checkHost    = apiwrite.Regex(`/^[a-zA-Z0-9.\-_]+$/`)
	checkIPv6    = apiwrite.Regex(`/^(?:\[[0-9a-fA-F:.]+\]|[0-9a-fA-F:.]+)$/`)
	controlByte  = apiwrite.Regex(`/[\x00-\x1F\x7F]/`)
)

// healthcheckCommand is generate_healthcheck_commands(). It is "" when no port is known.
func (d *deployment) healthcheckCommand() string {
	app := d.application
	if text := app.Text("health_check_command"); app.Text("health_check_type") == "cmd" && php.Truthy(text) {
		text = oneLine.Replace(text)
		if checkCommand.Match(text) && len(text) <= 1000 {
			d.healthcheckURL = text
			return text
		}
		d.line("Warning: Health check command contains invalid characters or exceeds max length. Falling back to HTTP healthcheck.")
	}

	port := php.Int(app.Text("health_check_port"))
	if !php.Truthy(app.Text("health_check_port")) {
		if app.Raw("ports_exposes") == nil {
			return ""
		}
		first, _, _ := strings.Cut(app.Text("ports_exposes"), ",")
		port = php.Int(first)
	}
	if yes(d.setting, "is_static") || d.buildPack == "static" {
		port = 80
	}

	valid := func(field string, pattern *apiwrite.Pattern, fallback string) string {
		if value := app.Text(field); pattern.Match(value) {
			return value
		}
		return fallback
	}
	method := valid("health_check_method", checkMethod, "GET")
	scheme := valid("health_check_scheme", checkScheme, "http")
	host := "localhost"
	if value := app.Text("health_check_host"); validCheckHost(value) {
		host = apiwrite.HostForURL(value)
	}
	path := "/"
	if php.Truthy(app.Text("health_check_path")) {
		path = valid("health_check_path", checkPath, "/")
	}
	address := scheme + "://" + host + ":" + php.String(port) + path
	url := remote.Quote(address)

	// curl -X HEAD waits for a response body that never comes, so HEAD needs -I. The wget fallback always sends GET:
	// existing applications pass only through it, and BusyBox wget cannot send most other methods.
	curl, wget := " -X "+remote.Quote(method), ""
	if method == "HEAD" {
		curl = " -I"
	}
	if scheme == "https" {
		// The check runs inside the container, where applications often have a self-signed certificate.
		curl, wget = curl+" -k", " --no-check-certificate"
	}
	d.healthcheckURL = method + ": " + address

	status := "curl -s" + curl + " -f " + url + " > /dev/null || wget -q" + wget + " -O- " + url + " > /dev/null"
	code := ""
	if stored := app.Text("health_check_return_code"); php.IsNumeric(stored) && php.Int(stored) >= 400 && php.Int(stored) <= 599 {
		code = php.String(php.Int(stored))
	}
	if code != "" {
		d.healthcheckURL += " (or HTTP " + code + ")"
		// curl does not follow redirects, so its code is the final one. wget follows them, so the code must be in the last
		// response, which is never a 3xx.
		status = "curl -s -o /dev/null -w '%{http_code}'" + curl + " " + url + " | grep -qxE '[23][0-9][0-9]|" + code + "'" +
			" || wget -S" + wget + " -O /dev/null " + url + " 2>&1 | grep -qE 'HTTP/[0-9.]+ (2[0-9][0-9]|" + code + ")'"
	}

	expected := d.expectedCheckText(method)
	if expected == "" {
		return status + " || exit 1"
	}
	// The text can contain credentials, so the log does not show it.
	d.healthcheckURL += ", and the response must contain the expected text"
	// Docker Compose interpolates $ in the healthcheck, so $$ keeps a literal $.
	grep := " | grep -qF -- " + strings.ReplaceAll(remote.Quote(expected), "$", "$$")
	text := "curl -s" + curl + " " + url + grep + " || wget -q" + wget + " -O- " + url + " 2>/dev/null" + grep
	if code != "" {
		// BusyBox wget rejects --content-on-error, so it is a separate fallback after the plain wget.
		text += " || wget -q" + wget + " --content-on-error -O- " + url + " 2>/dev/null" + grep
	}
	return "{ " + status + "; } && { " + text + "; } || exit 1"
}

// expectedCheckText is expectedHealthCheckResponseText(). It is "" when the check reads no text.
func (d *deployment) expectedCheckText(method string) string {
	text := d.application.Text("health_check_response_text")
	switch {
	case text == "":
		return ""
	case method == "HEAD":
		d.line("Warning: A HEAD response has no body, so the healthcheck does not check the expected response text.")
		return ""
	case controlByte.Match(text) || len(text) > 255:
		d.line("Warning: The expected response text of the healthcheck contains control characters or is longer than 255 characters, so the healthcheck does not check it.")
		return ""
	}
	return text
}

// validCheckHost is ValidationPatterns::isValidHealthCheckHost().
func validCheckHost(host string) bool {
	if checkHost.Match(host) {
		return true
	}
	address, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return checkIPv6.Match(host) && err == nil && address.Is6()
}
