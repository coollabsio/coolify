package compose

import "app/internal/compose/php"

// IsExternalVolume is isComposeExternalVolume() for a volume of a parsed document.
func IsExternalVolume(declaration any) bool { return isExternalVolume(declaration) }

// ExternalVolumeNames is composeExternalVolumeDockerNames(): the Docker names of the external volumes in a Compose
// file. A file that is not valid has none.
func ExternalVolumeNames(raw string) []string {
	document, err := ParseDocument(raw)
	if err != nil {
		return nil
	}
	volumes, ok := get(document, "volumes").(*php.Array)
	if !ok {
		return nil
	}
	var names []string
	for _, key := range volumes.Keys() {
		if declaration := volumes.Get(key); isExternalVolume(declaration) {
			names = append(names, externalVolumeName(php.String(key), declaration.(*php.Array)))
		}
	}
	return names
}
