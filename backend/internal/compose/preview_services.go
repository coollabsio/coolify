package compose

import "app/internal/compose/php"

// PublicServiceNames are the names of the services that can have a preview
// domain: those without a database image. It gives the error of a file that is
// not valid YAML, and no names for a file without services.
func PublicServiceNames(source string) (names []string, hasServices bool, err error) {
	document, err := ParseDocument(source)
	if err != nil {
		return nil, false, err
	}
	services, ok := get(document, "services").(*php.Array)
	if !ok || services.Len() == 0 {
		return nil, false, nil
	}
	for _, key := range services.Keys() {
		if !isDatabase(text(get(services.Get(key), "image")), nil) {
			names = append(names, php.String(key))
		}
	}
	return names, true, nil
}
