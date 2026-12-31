package workload

import (
	"crypto/rand"
	"encoding/base64"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/models"
	"go.laravel.com/str"
	"golang.org/x/crypto/bcrypt"
)

const (
	maxAllowedIPs      = 32
	maxHeaders         = 16
	maxHeaderValue     = 1024
	maxMaintenancePage = 256 << 10
	passwordCost       = 10 // Sentinel accepts 10 to 12.
)

var (
	headerName  = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]{1,64}$")
	headerValue = regexp.MustCompile(`^[\x20-\x7a\x7c\x7e]*$`) // Caddy replaces text in braces.
	separators  = regexp.MustCompile(`[\s,]+`)

	// Caddy or the proxy sets these headers.
	reservedHeaders = []string{"host", "connection", "upgrade", "keep-alive", "transfer-encoding", "content-length", "content-encoding",
		"te", "trailer", "forwarded", "via", "x-real-ip", "alt-svc", "http2-settings"}
)

// OptionFields are the fields of SettingsChange.Options, with the names of the REST API.
var OptionFields = []string{
	"is_http_basic_auth_enabled", "http_basic_auth_username", "http_basic_auth_password", "ingress_allowed_ips",
	"ingress_request_headers", "ingress_response_headers", "is_gzip_enabled", "is_stripprefix_enabled",
	"is_sticky_session_enabled", "sticky_session_cookie_name", "sticky_session_max_age", "is_maintenance_enabled", "maintenance_page",
}

var optionSwitches = []string{"is_http_basic_auth_enabled", "is_gzip_enabled", "is_stripprefix_enabled", "is_sticky_session_enabled", "is_maintenance_enabled"}

// checkOptions adds the columns of the changed options. Sentinel checks the same rules again. An empty password keeps the stored one.
func checkOptions(u *apiwrite.Unit, workload *models.NodeWorkload, in apiwrite.Input, values *apiwrite.Map) error {
	in = in.Only(OptionFields...)
	if (in.Has("is_maintenance_enabled") || in.Has("maintenance_page")) && !SupportsMaintenanceMode(workload) {
		return invalid("is_maintenance_enabled", "Maintenance mode is for an application, not for a preview or a service of a stack.")
	}
	switch apiwrite.String(in.Get("sticky_session_max_age")) {
	case "", "0":
		if in.Has("sticky_session_max_age") {
			in.Set("sticky_session_max_age", nil) // The cookie stays until the browser closes.
		}
	}
	errs := in.Validate(apiwrite.Messages{
		"http_basic_auth_username.regex":   `The username can have printable ASCII characters, but not ":".`,
		"http_basic_auth_password.min":     "The password must have at least 8 characters.",
		"http_basic_auth_password.max":     "The password can have at most 72 characters, because bcrypt reads only 72 bytes.",
		"http_basic_auth_password.regex":   "The password can have printable ASCII characters only.",
		"ingress_allowed_ips.max":          "Use at most 32 IP addresses or ranges.",
		"ingress_request_headers.max":      "Set at most 16 request headers.",
		"ingress_response_headers.max":     "Set at most 16 response headers.",
		"sticky_session_cookie_name.max":   "Use at most 64 characters.",
		"sticky_session_cookie_name.regex": "Use lowercase letters, digits, - and _, and start with a letter.",
		"sticky_session_max_age.min":       "Keep the cookie for at least 60 seconds, or leave it empty to keep it until the browser closes.",
		"sticky_session_max_age.max":       "Keep the cookie for at most 31536000 seconds (365 days).",
	},
		apiwrite.F("is_http_basic_auth_enabled", "sometimes|boolean"),
		apiwrite.F("http_basic_auth_username", "nullable|string|max:64", `regex:/\A[\x20-\x39\x3b-\x7e]*\z/`),
		apiwrite.F("http_basic_auth_password", "nullable|string|min:8|max:72", `regex:/\A[\x20-\x7e]*\z/`),
		apiwrite.F("ingress_allowed_ips", "nullable|array|max:32"),
		apiwrite.F("ingress_allowed_ips.*", "string|max:64"),
		apiwrite.F("ingress_request_headers", "nullable|array|max:16"),
		apiwrite.F("ingress_response_headers", "nullable|array|max:16"),
		apiwrite.F("is_gzip_enabled", "sometimes|boolean"),
		apiwrite.F("is_stripprefix_enabled", "sometimes|boolean"),
		apiwrite.F("is_sticky_session_enabled", "sometimes|boolean"),
		apiwrite.F("sticky_session_cookie_name", "nullable|string|max:64", `regex:/^[a-z][a-z0-9_-]{0,63}$/`),
		apiwrite.F("sticky_session_max_age", "nullable|integer|min:60|max:31536000"),
		apiwrite.F("is_maintenance_enabled", "sometimes|boolean"),
		apiwrite.F("maintenance_page", "nullable|string"),
	)
	if page := in.Text("maintenance_page"); len(page) > maxMaintenancePage {
		errs.Add("maintenance_page", "The maintenance page must not be larger than 256 KB.")
	} else if page != "" && !utf8.ValidString(page) {
		errs.Add("maintenance_page", "The maintenance page must be UTF-8 text.")
	}

	if in.Has("ingress_allowed_ips") && !errs.Has("ingress_allowed_ips") {
		var ranges []string
		items, _ := in.Get("ingress_allowed_ips").([]any)
		for _, item := range items {
			value := apiwrite.String(item)
			allowed := normalRange(value)
			if allowed == "" {
				errs.Add("ingress_allowed_ips", value+" is not an IP address or a CIDR range, like 203.0.113.0/24.")
				break
			}
			if !slices.Contains(ranges, allowed) {
				ranges = append(ranges, allowed)
			}
		}
		values.Set("ingress_allowed_ips", listOrNil(ranges))
	}
	for _, kind := range []string{"request", "response"} {
		field := "ingress_" + kind + "_headers"
		if !in.Has(field) || errs.Has(field) {
			continue
		}
		list, message := checkHeaders(in.Get(field), kind)
		if message != "" {
			errs.Add(field, message)
		}
		values.Set(field, listOrNil(list))
	}

	for _, field := range optionSwitches {
		if in.Has(field) {
			values.Set(field, in.Boolean(field, false))
		}
	}
	for _, field := range []string{"http_basic_auth_username", "sticky_session_cookie_name"} {
		if in.Has(field) {
			values.Set(field, optional(in.Text(field)))
		}
	}
	if in.Has("maintenance_page") {
		if page := in.Text("maintenance_page"); strings.TrimSpace(page) == "" {
			values.Set("maintenance_page", nil)
		} else {
			values.Set("maintenance_page", page)
		}
	}
	if in.Has("sticky_session_max_age") {
		var age any
		if in.Get("sticky_session_max_age") != nil {
			age = apiwrite.Int(in.Get("sticky_session_max_age"))
		}
		values.Set("sticky_session_max_age", age)
	}

	password := in.Text("http_basic_auth_password")
	if in.Boolean("is_http_basic_auth_enabled", workload.IsHTTPBasicAuthEnabled) {
		username := text(workload.HTTPBasicAuthUsername)
		if in.Has("http_basic_auth_username") {
			username = in.Text("http_basic_auth_username")
		}
		if apiwrite.Blank(username) {
			errs.Add("http_basic_auth_username", "Enter a username for basic auth.")
		}
		if password == "" && text(workload.HTTPBasicAuthPasswordHash) == "" {
			errs.Add("http_basic_auth_password", "Enter a password for basic auth, or generate one.")
		}
	}
	if errs.Any() {
		return &Invalid{errs}
	}

	if password != "" && (workload.HTTPBasicAuthPassword == nil || password != workload.HTTPBasicAuthPassword.Text(u.Crypt)) {
		// The hash stays the same until the password changes, because each new hash would change the routes.
		hash, err := bcrypt.GenerateFromPassword([]byte(password), passwordCost)
		if err != nil {
			return err
		}
		values.Set("http_basic_auth_password", password)
		values.Set("http_basic_auth_password_hash", string(hash))
	}
	cookie := text(workload.StickySessionCookieName)
	if values.Has("sticky_session_cookie_name") {
		cookie = apiwrite.String(values.Get("sticky_session_cookie_name"))
	}
	if cookie == "" && in.Boolean("is_sticky_session_enabled", workload.IsStickySessionEnabled) {
		values.Set("sticky_session_cookie_name", "lb_"+strings.ToLower(str.Random(10)))
	}
	return nil
}

func checkHeaders(value any, kind string) (list []*apiwrite.Map, message string) {
	items, _ := value.([]any)
	names := map[string]bool{}
	for _, item := range items {
		header, _ := item.(*apiwrite.Map)
		if header == nil {
			return nil, "Write each " + kind + " header with a name and a value."
		}
		name, text := strings.TrimSpace(apiwrite.String(header.Get("name"))), strings.TrimSpace(apiwrite.String(header.Get("value")))
		lower := strings.ToLower(name)
		switch {
		case name == "" && text == "":
			continue
		case !headerName.MatchString(name):
			return nil, name + " is not a valid " + kind + " header name. Use letters, digits, and - like X-Frame-Options."
		case slices.Contains(reservedHeaders, lower) || strings.HasPrefix(lower, "proxy-") || strings.HasPrefix(lower, "x-forwarded-"):
			return nil, "The " + kind + " header " + name + " cannot be set. The ingress sets connection, framing, proxy, and forwarding headers itself."
		case names[lower]:
			return nil, "The " + kind + " header " + name + " is set more than once."
		case len(text) > maxHeaderValue || !headerValue.MatchString(text):
			return nil, "The value of the " + kind + " header " + name + " can have at most 1024 printable ASCII characters, without { or }."
		}
		names[lower] = true
		list = append(list, apiwrite.M("name", name, "value", text))
	}
	return list, ""
}

// normalRange is an address, or a range with the host bits cleared. It is empty for another text.
func normalRange(value string) string {
	value = strings.TrimSpace(value)
	if address, err := netip.ParseAddr(value); err == nil && address.Zone() == "" {
		return address.String()
	}
	prefix, err := netip.ParsePrefix(value)
	switch {
	case err != nil:
		return ""
	case prefix.IsSingleIP():
		return prefix.Addr().String()
	}
	return prefix.Masked().String()
}

// SplitRanges reads the addresses of a text field. Lines, spaces and commas separate them.
func SplitRanges(text string) []any {
	list := []any{}
	for _, value := range separators.Split(text, -1) {
		if value != "" {
			list = append(list, value)
		}
	}
	return list
}

// GeneratePassword is a random password for basic auth.
func GeneratePassword() string {
	raw := make([]byte, 18)
	rand.Read(raw)
	return base64.RawURLEncoding.EncodeToString(raw)
}
