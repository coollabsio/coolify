package previews

import "app/internal/apiwrite"

func init() {
	apiwrite.RegisterHook(kind, "deleted", func(u *apiwrite.Unit, preview *apiwrite.Record) error { return u.ReleaseManagedDNS(preview) })
}
