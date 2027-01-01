package vulnerabilities

import (
	"errors"
	"regexp"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

// imageRef is App\Services\ImageScan\ImageRef.
type imageRef struct{ name, tag, digest string }

var (
	errImage       = errors.New("Invalid image reference.") // PHP shows these texts.
	errTag         = errors.New("Invalid image tag.")
	errDigest      = errors.New("Invalid image digest.")
	tagAndDigest   = regexp.MustCompile(`\A([^@]+):([^:/@]+)(@[^@]+)\z`)
	digestWithTag  = regexp.MustCompile(`(?i):sha256?:`)
	digestSuffix   = regexp.MustCompile(`(?i)\A(.+)@sha256:([a-f0-9]{64})\z`)
	validTag       = regexp.MustCompile(`\A[A-Za-z0-9_][A-Za-z0-9._-]{0,127}\z`)
	validDigest    = regexp.MustCompile(`\Asha256:[a-f0-9]{64}\z`)
	validImageName = apiwrite.PatternOf("DOCKER_IMAGE_NAME_PATTERN")
)

func parseImage(ref string) (imageRef, error) {
	if m := tagAndDigest.FindStringSubmatch(ref); m != nil {
		if !validTag.MatchString(m[2]) {
			return imageRef{}, errTag
		}
		ref = m[1] + m[3]
	}
	if ref == "" || digestWithTag.MatchString(ref) {
		return imageRef{}, errImage
	}
	name := ref
	if m := digestSuffix.FindStringSubmatch(ref); m != nil {
		name = m[1]
	} else if colon := tagColon(ref); colon >= 0 {
		name = ref[:colon]
	}
	if phpvalue.Filled(name) && !validImageName.Match(name) {
		return imageRef{}, errImage
	}
	var image imageRef
	name = ref
	if before, digest, found := strings.Cut(ref, "@"); found {
		if !validDigest.MatchString(digest) {
			return imageRef{}, errDigest
		}
		name, image.digest = before, digest
	} else if colon := tagColon(ref); colon >= 0 {
		name, image.tag = ref[:colon], ref[colon+1:]
		if !validTag.MatchString(image.tag) {
			return imageRef{}, errTag
		}
	}
	registry, repository, found := strings.Cut(name, "/")
	if !found || !strings.ContainsAny(registry, ".:") && registry != "localhost" {
		registry, repository = "docker.io", name
	}
	if registry == "index.docker.io" {
		registry = "docker.io"
	}
	if registry == "docker.io" && !strings.Contains(repository, "/") {
		repository = "library/" + repository
	}
	image.name = registry + "/" + repository
	return image, nil
}

func (r imageRef) effectiveTag() string {
	if r.tag == "" {
		return "latest"
	}
	return r.tag
}

func tagColon(ref string) int {
	slash := strings.LastIndexByte(ref, '/') + 1
	if colon := strings.IndexByte(ref[slash:], ':'); colon >= 0 {
		return slash + colon
	}
	return -1
}

// bareName is ScanImage::imageName().
func bareName(ref string) string {
	name, _, _ := strings.Cut(ref, "@")
	name = phpvalue.ASCIILower(phpvalue.Trim(name))
	if colon := strings.LastIndexByte(name, ':'); colon > strings.LastIndexByte(name, '/') {
		return name[:colon]
	}
	return name
}

// runsImage is ResourceScans::sameImage(). An unknown image counts as the same image.
func runsImage(configured, scanned string) bool {
	configured, scanned = phpvalue.Trim(configured), phpvalue.Trim(scanned)
	if configured == "" || scanned == "" {
		return true
	}
	running, err := parseImage(configured)
	result, err2 := parseImage(scanned)
	switch {
	case err != nil || err2 != nil:
		return configured == scanned
	case running.name != result.name:
		return false
	case result.digest != "":
		return running.digest == "" || running.digest == result.digest
	case running.digest != "":
		return false
	}
	return running.effectiveTag() == result.effectiveTag()
}

// sameTaggedImage is UpdateResourceImage::sameImage(), which refuses digests.
func sameTaggedImage(a, b string) bool {
	first, err := parseImage(phpvalue.Trim(a))
	second, err2 := parseImage(phpvalue.Trim(b))
	return err == nil && err2 == nil && first.digest == "" && second.digest == "" &&
		first.name == second.name && first.effectiveTag() == second.effectiveTag()
}

const variablePattern = `(?:\$\{([A-Za-z_][A-Za-z0-9_]*)(?:(:?[-?+])([^}]*))?\}|\$([A-Za-z_][A-Za-z0-9_]*))`

var (
	variables      = regexp.MustCompile(variablePattern)
	variableOrText = regexp.MustCompile(`\$\$|` + variablePattern)
	wholeVariable  = regexp.MustCompile(`\A()` + variablePattern + `\z`)
	tagVariable    = regexp.MustCompile(`\A([^$:@\s\v]+(?::[0-9]+)?(?:/[^$:@\s\v]+)*):` + variablePattern + `\z`)
)

func variableKeys(images ...string) []string {
	var keys []string
	for _, image := range images {
		for _, m := range variables.FindAllStringSubmatch(image, -1) {
			keys = append(keys, m[1]+m[4])
		}
	}
	return keys
}

// interpolate reports false for a variable without a value.
func interpolate(image string, values map[string]string) (string, bool) {
	resolved := true
	text := variableOrText.ReplaceAllStringFunc(phpvalue.Trim(image), func(match string) string {
		if match == "$$" {
			return "$"
		}
		m := variables.FindStringSubmatch(match)
		value, operator := values[m[1]+m[4]], m[2]
		switch {
		case strings.HasSuffix(operator, "+"):
			if value != "" {
				return m[3]
			}
			return ""
		case value != "":
			return value
		case strings.HasSuffix(operator, "-"):
			return m[3]
		}
		resolved = false
		return ""
	})
	return text, resolved
}

// imageVariable is the one variable that sets an image or its tag.
type imageVariable struct{ prefix, key, fallback string }

func parseImageVariable(image string) *imageVariable {
	image = phpvalue.Trim(image)
	m := wholeVariable.FindStringSubmatch(image)
	if m == nil {
		m = tagVariable.FindStringSubmatch(image)
	}
	if m == nil || strings.HasSuffix(m[3], "+") {
		return nil
	}
	variable := &imageVariable{prefix: m[1], key: m[2] + m[5]}
	if strings.HasSuffix(m[3], "-") {
		variable.fallback = m[4]
	}
	return variable
}

func (v imageVariable) resolve(value string) string {
	if value == "" {
		value = v.fallback
	}
	if value != "" && v.prefix != "" {
		return v.prefix + ":" + value
	}
	return value
}
