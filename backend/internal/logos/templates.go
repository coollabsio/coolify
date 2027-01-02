package logos

import (
	"path"
	"regexp"
	"strings"

	"app/internal/apiwrite"
	"app/internal/composestore"
	"app/internal/inertia"
	"app/internal/webauth"
)

var extension = regexp.MustCompile(`(\.\w+)$`)

// TemplateProps is service_logo_urls().
func TemplateProps(c *webauth.Context, logo any) inertia.Props {
	standard := AssetURL(c, "svgs/default.webp")
	name, _ := logo.(string)
	if name == "" || path.Base(name) == "default.webp" {
		return inertia.P("logo", standard, "logo_dark", nil, "logo_cdn_url", standard, "logo_default_url", standard)
	}
	if rest, ok := strings.CutPrefix(name, "svg/"); ok {
		name = "svgs/" + rest
	}
	name = strings.TrimLeft(name, "/")
	var dark any
	if file := extension.ReplaceAllString(name, "-dark$1"); file != name {
		if url, exists := versionedFile(c, file); exists {
			dark = url
		}
	}
	return inertia.P("logo", Versioned(c, name), "logo_dark", dark, "logo_cdn_url", serviceLogoCDN+name, "logo_default_url", standard)
}

// Templates is get_service_templates().
func Templates(c *webauth.Context) (catalog []composestore.Entry, err error) {
	err = c.Write(func(u *apiwrite.Unit) error {
		catalog, err = composestore.Catalog(u)
		return err
	})
	return catalog, err
}
