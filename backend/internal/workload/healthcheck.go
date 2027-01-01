package workload

import (
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/models"
)

var (
	healthCommandPattern = regexp.MustCompile(`^[a-zA-Z0-9 \-_.\/:=@,+]+$`)
	healthPathPattern    = regexp.MustCompile(`^[a-zA-Z0-9/\-_.~%,;]+$`)
	healthMethodPattern  = regexp.MustCompile(`^[A-Z]+$`)
	healthSchemePattern  = regexp.MustCompile(`^https?$`)
	healthHostName       = regexp.MustCompile(`^[a-zA-Z0-9.\-_]+$`)
	healthHostV6         = regexp.MustCompile(`^(?:\[[0-9a-fA-F:.]+\]|[0-9a-fA-F:.]+)$`)
	healthControl        = regexp.MustCompile(`[\x00-\x1F\x7F]`)
)

// HealthCheckFields are the form fields of a health check and their workload columns, in order.
var HealthCheckFields = [][2]string{
	{"healthCheckEnabled", "health_check_enabled"},
	{"healthCheckType", "health_check_type"},
	{"healthCheckCommand", "health_check_command"},
	{"healthCheckMethod", "health_check_method"},
	{"healthCheckScheme", "health_check_scheme"},
	{"healthCheckHost", "health_check_host"},
	{"healthCheckPort", "health_check_port"},
	{"healthCheckPath", "health_check_path"},
	{"healthCheckReturnCode", "health_check_return_code"},
	{"healthCheckResponseText", "health_check_response_text"},
	{"healthCheckInterval", "health_check_interval"},
	{"healthCheckTimeout", "health_check_timeout"},
	{"healthCheckRetries", "health_check_retries"},
	{"healthCheckStartPeriod", "health_check_start_period"},
	{"customHealthcheckFound", "custom_healthcheck_found"},
}

// HealthCheckValues is SaveResourceHealthCheck::fields() for the form.
func HealthCheckValues(w *models.NodeWorkload, canViewSecrets bool) *apiwrite.Map {
	out := apiwrite.M(
		"healthCheckEnabled", w.HealthCheckEnabled,
		"healthCheckType", w.HealthCheckType,
		"healthCheckCommand", w.HealthCheckCommand,
		"healthCheckMethod", w.HealthCheckMethod,
		"healthCheckScheme", w.HealthCheckScheme,
		"healthCheckHost", w.HealthCheckHost,
		"healthCheckPort", w.HealthCheckPort,
		"healthCheckPath", w.HealthCheckPath,
		"healthCheckReturnCode", w.HealthCheckReturnCode,
		"healthCheckResponseText", w.HealthCheckResponseText,
		"healthCheckInterval", w.HealthCheckInterval,
		"healthCheckTimeout", w.HealthCheckTimeout,
		"healthCheckRetries", w.HealthCheckRetries,
		"healthCheckStartPeriod", w.HealthCheckStartPeriod,
		"customHealthcheckFound", w.CustomHealthcheckFound,
	)
	if apiwrite.Blank(out.Get("healthCheckType")) {
		out.Set("healthCheckType", "http")
	}
	if !canViewSecrets {
		out.Set("healthCheckCommand", nil)
		out.Set("healthCheckResponseText", nil)
	}
	return out
}

func validHealthCheckHost(value string) bool {
	if healthHostName.MatchString(value) {
		return true
	}
	if !healthHostV6.MatchString(value) {
		return false
	}
	ip := net.ParseIP(strings.Trim(value, "[]"))
	return ip != nil && ip.To4() == nil
}

// ValidateHealthCheck checks the form fields like SaveResourceHealthCheck::validationRules() with every field required.
func ValidateHealthCheck(in apiwrite.Input) (*apiwrite.Map, *apiwrite.Errors) {
	fields := []apiwrite.FieldRules{
		apiwrite.F("healthCheckEnabled", "required|boolean"),
		apiwrite.F("healthCheckType", "required|string|in:http,cmd"),
		apiwrite.F("healthCheckCommand", "nullable|string|max:1000", `regex:/^[a-zA-Z0-9 \-_.\/:=@,+]+$/`),
		apiwrite.F("healthCheckPath", "required|string", `regex:#^[a-zA-Z0-9/\-_.~%,;]+$#`),
		apiwrite.F("healthCheckPort", "nullable|integer|min:1|max:65535"),
		apiwrite.F("healthCheckHost", "required|string"),
		apiwrite.F("healthCheckMethod", "required|string|in:GET,HEAD,POST,OPTIONS"),
		apiwrite.F("healthCheckReturnCode", "required|integer|between:100,599"),
		apiwrite.F("healthCheckScheme", "required|string|in:http,https"),
		apiwrite.F("healthCheckResponseText", "nullable|string|max:255", `not_regex:/[\x00-\x1F\x7F]/`),
		apiwrite.F("healthCheckInterval", "required|integer|min:1"),
		apiwrite.F("healthCheckTimeout", "required|integer|min:1"),
		apiwrite.F("healthCheckRetries", "required|integer|min:1"),
		apiwrite.F("healthCheckStartPeriod", "required|integer"),
		apiwrite.F("customHealthcheckFound", "required|boolean"),
	}
	errs := in.Validate(apiwrite.Messages{
		"healthCheckHost.required": "The health check host field is required.",
		"healthCheckPath.required": "The health check path field is required.",
	}, fields...)
	if !errs.Has("healthCheckHost") && !apiwrite.Blank(in.Get("healthCheckHost")) && !validHealthCheckHost(in.Text("healthCheckHost")) {
		errs.Add("healthCheckHost", "The health check host must be a hostname, an IPv4 address, or an IPv6 address.")
	}
	if errs.Any() {
		return nil, errs
	}
	values := apiwrite.M()
	for _, field := range HealthCheckFields {
		name := field[0]
		value := in.Get(name)
		switch name {
		case "healthCheckEnabled", "customHealthcheckFound":
			value = in.Boolean(name, false)
		case "healthCheckReturnCode", "healthCheckInterval", "healthCheckTimeout", "healthCheckRetries", "healthCheckStartPeriod":
			value = apiwrite.Int(value)
		case "healthCheckPort":
			if !apiwrite.Blank(value) {
				value = strconv.FormatInt(apiwrite.Int(value), 10)
			} else {
				value = nil
			}
		case "healthCheckCommand", "healthCheckResponseText":
			value = optional(in.Text(name))
		default:
			value = in.Text(name)
		}
		values.Set(name, value)
	}
	return values, errs
}

// SaveHealthCheck is SaveResourceHealthCheck::handle(). The caller authorized update and validated the fields.
func SaveHealthCheck(u *apiwrite.Unit, id int64, values *apiwrite.Map) error {
	workload, err := models.Lock[models.NodeWorkload](u.Ctx, id)
	if err != nil || workload == nil {
		return err
	}
	changes := apiwrite.M()
	for _, field := range HealthCheckFields {
		changes.Set(field[1], values.Get(field[0]))
	}
	return models.Update(u.Ctx, workload, changes)
}

// healthCheckCommand is HealthCheckCommand::command().
func healthCheckCommand(command *string) string {
	if command == nil {
		return ""
	}
	text := strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(*command)
	if text == "" || !healthCommandPattern.MatchString(text) || len(text) > 1000 {
		return ""
	}
	return text
}

func shellQuote(text string) string {
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

func sanitizeHealth(value string, pattern *regexp.Regexp, fallback string) string {
	if pattern.MatchString(value) {
		return value
	}
	return fallback
}

// healthCheckHTTP is HealthCheckCommand::http() for the fields that NodeWorkload::healthCheck() passes.
func healthCheckHTTP(method, scheme, host string, port int64, path string) (string, string) {
	method = sanitizeHealth(method, healthMethodPattern, "GET")
	scheme = sanitizeHealth(scheme, healthSchemePattern, "http")
	if !validHealthCheckHost(host) {
		host = "localhost"
	} else {
		host = apiwrite.HostForURL(host)
	}
	if path == "" || !healthPathPattern.MatchString(path) {
		path = "/"
	}
	url := shellQuote(fmt.Sprintf("%s://%s:%d%s", scheme, host, port, path))
	description := fmt.Sprintf("%s: %s://%s:%d%s", method, scheme, host, port, path)
	curlOptions := " -X " + shellQuote(method)
	if method == "HEAD" {
		curlOptions = " -I"
	}
	wgetOptions := ""
	if scheme == "https" {
		curlOptions += " -k"
		wgetOptions += " --no-check-certificate"
	}
	check := fmt.Sprintf("curl -s%s -f %s > /dev/null || wget -q%s -O- %s > /dev/null", curlOptions, url, wgetOptions, url)
	return check + " || exit 1", description
}

// workloadHealthCheck is NodeWorkload::healthCheck().
func workloadHealthCheck(w *models.NodeWorkload, u *apiwrite.Unit) (*apiwrite.Map, error) {
	if !w.HealthCheckEnabled {
		if w.StackHealthCheck == nil {
			return nil, nil
		}
		// The one of the Compose file.
		check, _ := w.StackHealthCheck.Decode().(*apiwrite.Map)
		return check, nil
	}
	command := ""
	if w.HealthCheckType == "cmd" {
		command = healthCheckCommand(w.HealthCheckCommand)
	}
	var checkCommand, description string
	if command != "" {
		if engine := Engine(w); engine != nil && w.EnableSSL {
			command = engine.WithSSLHealthCheck(command, text(w.SSLMode))
		}
		checkCommand, description = command, command
	} else {
		port := int64(0)
		if w.HealthCheckPort != nil && phpvalue.Trim(*w.HealthCheckPort) != "" {
			port = apiwrite.Int(*w.HealthCheckPort)
		}
		if port == 0 {
			port = firstDomainPort(w)
		}
		if port < 1 || port > 65535 {
			return nil, nil
		}
		checkCommand, description = healthCheckHTTP(w.HealthCheckMethod, w.HealthCheckScheme, w.HealthCheckHost, port, w.HealthCheckPath)
	}
	clamp := func(value, low, high int64) int64 {
		return min(max(value, low), high)
	}
	return apiwrite.M(
		"command", checkCommand,
		"description", description,
		"interval_seconds", clamp(w.HealthCheckInterval, 1, 3600),
		"timeout_seconds", clamp(w.HealthCheckTimeout, 1, 3600),
		"retries", clamp(w.HealthCheckRetries, 1, 100),
		"start_period_seconds", clamp(w.HealthCheckStartPeriod, 0, 3600),
	), nil
}

// healthCheckFromConfiguration reads a stored health_check map.
func healthCheckFromConfiguration(configuration *apiwrite.Map) *apiwrite.Map {
	value, ok := configuration.Get("health_check").(*apiwrite.Map)
	if !ok || value == nil || value.Len() == 0 {
		return nil
	}
	return value
}
