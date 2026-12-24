package apivulnerabilities

// ImageVariableKeys is ComposeImageVariable::keys() of several images.
func ImageVariableKeys(images ...string) []string { return variableKeys(images...) }

// InterpolateImage is ComposeImageVariable::interpolate(). It reports false for
// a variable without a value or fallback.
func InterpolateImage(image string, values map[string]string) (string, bool) {
	return interpolate(image, values)
}
