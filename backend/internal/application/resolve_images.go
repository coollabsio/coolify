package application

import (
	"slices"
	"strings"

	"app/internal/apivulnerabilities"
	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

// ResolveImages is resolveComposeImages() without duplicates: the images with the variables of the application, without
// the images that need a variable that has no value.
func ResolveImages(u *apiwrite.Unit, app *apiwrite.Record, preview bool, images []string) ([]string, error) {
	values, err := imageValues(u, app, preview, images...)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, image := range images {
		ref, ok := apivulnerabilities.InterpolateImage(image, values)
		if ref = phpvalue.Trim(ref); ok && ref != "" && !strings.Contains(ref, "$") && !slices.Contains(out, ref) {
			out = append(out, ref)
		}
	}
	return out, nil
}
