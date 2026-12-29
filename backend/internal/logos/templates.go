package logos

import (
	"path"
	"strings"

	"app/internal/apiwrite"
	"app/internal/composestore"
	"app/internal/inertia"
	"app/internal/webauth"
)

// TemplateProps is service_logo_urls().
func TemplateProps(c *webauth.Context, logo any) inertia.Props {
	standard := AssetURL(c, "svgs/default.webp")
	name, _ := logo.(string)
	if name == "" || path.Base(name) == "default.webp" {
		return inertia.P("logo", standard, "logo_cdn_url", standard, "logo_default_url", standard)
	}
	if rest, ok := strings.CutPrefix(name, "svg/"); ok {
		name = "svgs/" + rest
	}
	name = strings.TrimLeft(name, "/")
	return inertia.P("logo", AssetURL(c, name), "logo_cdn_url", serviceLogoCDN+name, "logo_default_url", standard)
}

// Templates is get_service_templates().
func Templates(c *webauth.Context) (catalog []composestore.Entry, err error) {
	err = c.Write(func(u *apiwrite.Unit) error {
		catalog, err = composestore.Catalog(u)
		return err
	})
	return catalog, err
}
