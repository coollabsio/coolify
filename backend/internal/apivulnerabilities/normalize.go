package apivulnerabilities

import "app/internal/phpvalue"

// NormalizeImage gives one name to all spellings of an image, for example mysql:8 and docker.io/library/mysql:8. It is
// ImageStartPin::normalize().
func NormalizeImage(ref string) string {
	ref = phpvalue.Trim(ref)
	image, err := parseImage(ref)
	switch {
	case err != nil:
		return ref
	case image.digest != "":
		return image.name + "@" + image.digest
	}
	return image.name + ":" + image.effectiveTag()
}
