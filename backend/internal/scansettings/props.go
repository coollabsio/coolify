package scansettings

import (
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/webauth"
)

// Props are ScanSettingsController::props(): the props of ScanSettings.svelte for a page that shows it. uuid is the uuid of
// the scope, the ID of a team as text, or nil for the instance.
func Props(c *webauth.Context, kind string, uuid any, embedded bool) (props inertia.Props, err error) {
	err = c.Write(func(u *apiwrite.Unit) error {
		props, err = PropsIn(c, u, kind, uuid, embedded)
		return err
	})
	return props, err
}

// PropsIn is Props for a page that has a transaction already.
func PropsIn(c *webauth.Context, u *apiwrite.Unit, kind string, uuid any, embedded bool) (inertia.Props, error) {
	s, err := Load(c, u, kind, uuid)
	if err != nil {
		return nil, err
	}
	state, err := s.State()
	return inertia.P("scopeType", kind, "scopeUuid", uuid, "embedded", embedded, "initial", state), err
}
