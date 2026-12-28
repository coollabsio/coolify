package compose

import (
	"crypto/sha256"
	"encoding/hex"
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

var forbiddenInDomain = regexp.MustCompile("[`$;&|<>()\\\\\r\n]|\\{\\{|\\}\\}")

// DomainErrors is ValidationPatterns::validateApplicationDomains() of a text.
func DomainErrors(value string) []string {
	errs := []string{}
	for _, url := range domainList(&value) {
		parts, _ := php.ParseURL(url)
		switch host := strings.Trim(phpvalue.OrEmpty(parts.Host), "[]"); {
		case forbiddenInDomain.MatchString(url), !isValidDomain(url), blank(parts.Host):
			errs = append(errs, "Invalid URL: "+url)
		case parts.Port != nil && (*parts.Port < 1 || *parts.Port > 65535):
			errs = append(errs, "Invalid port for URL: "+url+". The port must be between 1 and 65535.")
		case !strings.Contains(host, ".") && !isIP(host):
			errs = append(errs, "Invalid URL: "+url+". The hostname must be a fully qualified domain name.")
		}
	}
	return errs
}

// NormalizeDomains is ValidationPatterns::normalizeApplicationDomains(). It is
// nil without a domain.
func NormalizeDomains(value string) *string {
	urls := domainList(&value)
	if len(urls) == 0 {
		return nil
	}
	for i, url := range urls {
		urls[i] = normalizeDomain(url)
	}
	return ptr(strings.Join(urls, ","))
}

// FileForCheck is the text that checkComposeFileOnServer() sends to Docker Compose.
func FileForCheck(source string) (text string, err error) {
	defer recoverError(&err)
	document := mustParse(source)
	services, _ := get(document, "services").(*php.Array)
	if services != nil {
		for _, name := range services.Keys() {
			service, ok := services.Get(name).(*php.Array)
			if !ok {
				continue
			}
			service.Delete("exclude_from_hc")
			for _, volume := range collect(service.Get("volumes")).Values() {
				if long, ok := volume.(*php.Array); ok {
					long.Delete("content")
					long.Delete("isDirectory")
					long.Delete("is_directory")
				}
			}
		}
	}
	return dumpDocument(document), nil
}

// HasNewFileContent is composeHasNewFileContent(): saving the file would write
// inline content on the server that no file storage of the service has yet.
func HasNewFileContent(s *Service, source string) (found bool, err error) {
	defer recoverError(&err)
	p := newServiceParser(s)
	services := collect(get(mustParse(source), "services"))
	for _, key := range services.Keys() {
		name := php.String(key)
		for _, item := range collect(get(services.Get(key), "volumes")).Values() {
			volume, ok := item.(*php.Array)
			if !ok || volume.Get("content") == nil || volume.Get("content") == "" {
				continue
			}
			part := s.part(name, false)
			if part == nil {
				part = s.part(name, true)
			}
			from, hasFrom := volume.Get("source").(string)
			target, hasTarget := volume.Get("target").(string)
			var stored *string
			if part != nil && hasFrom && hasTarget {
				_ = try(func() {
					var short *string
					if volume.Get("type") != "bind" {
						short = ptr("")
					}
					if file := p.findFile(mountOwner{Storages: &part.Storages, service: name}, from, target, short); file != nil {
						stored = file.Content
					}
				})
			}
			if stored == nil || *stored != php.String(volume.Get("content")) {
				return true, nil
			}
		}
	}
	return false, nil
}

// Fingerprint is TemplateFingerprint::hash().
func Fingerprint(source string) string {
	text := phpvalue.StrTrim(source)
	if document, err := ParseDocument(source); err == nil {
		if array, ok := document.(*php.Array); ok {
			text = php.EncodeJSON(sortedByKey(array))
		}
	}
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func sortedByKey(array *php.Array) *php.Array {
	keys := slices.Clone(array.Keys())
	slices.SortStableFunc(keys, php.Compare)
	out := php.NewArray()
	for _, key := range keys {
		value := array.Get(key)
		if nested, ok := value.(*php.Array); ok {
			value = sortedByKey(nested)
		}
		out.Set(key, value)
	}
	return out
}

func isIP(host string) bool {
	_, err := netip.ParseAddr(host)
	return err == nil
}
