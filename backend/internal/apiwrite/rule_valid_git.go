package apiwrite

import (
	"net/netip"
	"net/url"
	"regexp"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

const invalidCharacters = "The :attribute contains invalid characters."

var (
	ipv6HostOf     = regexp.MustCompile(`^((?:https?|git)://|(?:ssh://)?[a-zA-Z0-9._-]+@)\[([0-9A-Fa-f:.]+)\]`)
	scpRepository  = regexp.MustCompile(`^[a-zA-Z0-9._-]+@(?:\[[0-9A-Fa-f:.]+\]|[a-zA-Z0-9.-]+):`)
	validSCP       = regexp.MustCompile(`^[A-Za-z0-9._-]+@(?:\[[0-9A-Fa-f:.]+\]|[a-zA-Z0-9.-]+):(?:\d+/)?/*[a-zA-Z0-9\-_.~%][a-zA-Z0-9\-_/.~%]*\n?$`)
	validSSH       = regexp.MustCompile(`^ssh://[a-zA-Z0-9._-]+@(\[[0-9A-Fa-f:.]+\]|[a-zA-Z0-9.-]+)(:[0-9]{1,5})?/[a-zA-Z0-9\-_/.~%]+\n?$`)
	validGitURL    = regexp.MustCompile(`^git://(\[[0-9A-Fa-f:.]+\]|[a-zA-Z0-9.\-]+)(:[0-9]+)?[:/][a-zA-Z0-9\-_/.~%]+\n?$`)
	validHTTPPath  = regexp.MustCompile(`^[a-zA-Z0-9\-_/.@~%]+\n?$`)
	repositoryPath = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._-]*(/[a-zA-Z0-9._-]+)+\n?$`)
	validBranch    = regexp.MustCompile(`^[a-zA-Z0-9\-_/.]+$`)
	percentCode    = regexp.MustCompile(`%[0-9A-Fa-f]{2}`)
)

// GitRepositoryURL is App\Rules\ValidGitRepositoryUrl. With allowPath it also
// accepts "owner/name", which applications with a Git source store.
func GitRepositoryURL(allowPath bool) RuleFunc {
	return func(_ *Validation, _ string, value any) []string {
		if !Bool(value) {
			return nil
		}
		if message := gitRepositoryError(String(value), allowPath); message != "" {
			return []string{message}
		}
		return nil
	}
}

func gitRepositoryError(value string, allowPath bool) string {
	checked := value
	if match := ipv6HostOf.FindStringSubmatch(value); match != nil && isIPv6(match[2]) {
		checked = match[1] + "ipv6-host" + value[len(match[0]):]
	}
	checked = percentCode.ReplaceAllStringFunc(checked, func(code string) string {
		decoded, _ := url.PathUnescape(code)
		return decoded
	})
	if strings.ContainsFunc(checked, func(r rune) bool { return r < 0x20 || r == 0x7f }) || strings.ContainsAny(checked, ";|&$`(){}[]<>\"'\\!?*^%=+#") {
		return invalidCharacters
	}
	if strings.Contains(checked, "../") {
		return "The :attribute contains invalid patterns."
	}
	switch {
	case scpRepository.MatchString(value):
		if !validSCP.MatchString(value) {
			return "The :attribute is not a valid SSH repository URL."
		}
	case strings.HasPrefix(value, "ssh://"):
		if !validSSH.MatchString(value) {
			return "The :attribute is not a valid SSH repository URL."
		}
	case strings.HasPrefix(value, "http://"), strings.HasPrefix(value, "https://"):
		return httpRepositoryError(value)
	case strings.HasPrefix(value, "git://"):
		if !validGitURL.MatchString(value) {
			return "The :attribute is not a valid git:// URL."
		}
	case !allowPath || !repositoryPath.MatchString(value):
		return "The :attribute must start with https://, http://, git://, ssh://, or be an SSH URL (user@host:path)."
	}
	return ""
}

func httpRepositoryError(value string) string {
	if !php.ValidURL(value) {
		return "The :attribute is not a valid URL."
	}
	parts, _ := php.ParseURL(value)
	text := func(part *string) string {
		if part == nil {
			return ""
		}
		return *part
	}
	host := strings.Trim(phpvalue.ASCIILower(text(parts.Host)), "[]")
	switch path := text(parts.Path); {
	case host == "localhost", reservedIP(host), strings.HasSuffix(host, ".local"):
		return "The :attribute cannot point to internal hosts."
	case strings.Contains(text(parts.Host)+text(parts.User)+text(parts.Pass), "%"):
		return invalidCharacters
	case Bool(text(parts.Query)), Bool(text(parts.Fragment)):
		return "The :attribute should not contain query parameters or fragments."
	case Bool(path) && !validHTTPPath.MatchString(path):
		return "The :attribute path contains invalid characters."
	}
	return ""
}

func isIPv6(host string) bool {
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.Is6() && addr.Zone() == ""
}

var reservedRanges = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("169.254.0.0/16"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/127"), netip.MustParsePrefix("fe80::/10"),
}

// reservedIP is an address that FILTER_FLAG_NO_RES_RANGE refuses.
func reservedIP(host string) bool {
	addr, err := netip.ParseAddr(host)
	if err != nil || addr.Zone() != "" {
		return false
	}
	if addr.Is4In6() {
		return true
	}
	for _, prefix := range reservedRanges {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// GitBranch is App\Rules\ValidGitBranch.
func GitBranch(_ *Validation, _ string, value any) []string {
	if !Bool(value) {
		return nil
	}
	branch := phpvalue.Trim(String(value))
	message := ""
	switch {
	case strings.ContainsAny(branch, ";|&$`(){}<>\"'\\!*?[]~^: #"):
		message = invalidCharacters
	case strings.Contains(branch, ".."), strings.Contains(branch, "//"):
		message = "The :attribute contains invalid patterns."
	case strings.HasPrefix(branch, "/"), strings.HasSuffix(branch, "/"), strings.HasPrefix(branch, "."), strings.HasSuffix(branch, "."):
		message = "The :attribute cannot start or end with / or ."
	case !validBranch.MatchString(branch):
		message = "The :attribute contains invalid characters. Only letters, numbers, hyphens, underscores, forward slashes, and dots are allowed."
	case branch == "HEAD":
		message = "The :attribute cannot be HEAD."
	case strings.HasSuffix(branch, ".lock"):
		message = "The :attribute cannot end with .lock."
	default:
		return nil
	}
	return []string{message}
}
