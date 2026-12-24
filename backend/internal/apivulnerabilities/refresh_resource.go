package apivulnerabilities

import "app/internal/apiwrite"

// RefreshResource is ResourceScans::refreshSummaries(ResourceScans::current($resource)). kind is application, database or
// service. Unlike RefreshApplication, it also runs when the scan is off.
func RefreshResource(u *apiwrite.Unit, team int64, kind, uuid string) error {
	l := newLoader(u)
	l.team = team
	found, err := l.resources(kind, uuid)
	if err != nil {
		return err
	}
	for _, r := range found {
		r.scanned = true
		if r.app != nil {
			r.app.scanned = true
		}
	}
	if err := l.owners(found, true); err != nil {
		return err
	}
	for _, r := range found {
		for _, o := range r.owners {
			if err := l.refreshOwner(u, r, o); err != nil {
				return err
			}
		}
	}
	return nil
}
