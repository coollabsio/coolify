package serverops

import (
	"regexp"
	"slices"
	"strings"

	"app/handlers/web/servers"
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/proxy"
	"app/internal/webaction"
	"app/internal/webauth"
)

// files gives the files of the proxy of a server, outside a transaction.
func files(c *webauth.Context, s *servers.Server) (proxy.Files, error) {
	env, err := webaction.Environment(c)
	return proxy.Files{Env: env, Server: s.Server}, err
}

// DynamicPage is ServerProxyDynamicController::show().
func DynamicPage(c *webauth.Context) (*webauth.Response, error) {
	s, missing, err := pageServer(c)
	if s == nil {
		return missing, err
	}
	path := func(action string) string { return serverPath(c, s, "server.proxy.dynamic-confs."+action) }
	return servers.Render(c, s, "server.proxy.dynamic-confs", "Server/Proxy/Dynamic", inertia.P(
		"title", "Proxy Dynamic Configuration | Coolify",
		"isFunctional", s.Functional(), "canUpdate", s.Admin(c), "isTraefik", s.ProxyType() == proxy.Traefik,
		"urls", inertia.P("list", path("list"), "save", path("save"), "delete", path("delete")),
	))
}

// DynamicList is ServerProxyDynamicController::list(). The contents can hold credentials, so only an editor gets them.
func DynamicList(c *webauth.Context) (*webauth.Response, error) {
	s, err := servers.Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	none := inertia.P("files", nil)
	if !s.Functional() {
		return toasts(c, nil, none)
	}
	f, err := files(c, s)
	if err != nil {
		return nil, err
	}
	editor := s.Admin(c)
	list, skipped, err := f.DynamicFiles(c, editor)
	if err != nil {
		return errorToast(c, err, none)
	}
	rows := []inertia.Props{}
	for _, file := range list {
		var content any
		if editor {
			content = file.Content
		}
		// The pipe comes from the keys of the Livewire properties, so a pipe in a name shows as a dot.
		key := strings.ReplaceAll(file.Name, ".", "|")
		name := strings.ReplaceAll(key, "|", ".")
		row := inertia.P("key", key, "name", name, "content", content, "managed", proxy.ManagedDynamicFile(name))
		if same := slices.IndexFunc(rows, func(r inertia.Props) bool { return r.Get("key") == key }); same >= 0 {
			rows[same] = row
			continue
		}
		rows = append(rows, row)
	}
	var shown []toast
	if len(skipped) > 0 {
		shown = append(shown, toast{"warning", phpvalue.EscapeHTML("Some dynamic configurations were not loaded because they exceed the safe display limits: " + strings.Join(skipped, ", "))})
	}
	if editor {
		shown = append(shown, toast{"success", "Dynamic configurations loaded."})
	}
	return toasts(c, shown, inertia.P("files", rows))
}

var dynamicNameCharacters = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

// validDynamicName is App\Rules\ValidProxyConfigFilename.
func validDynamicName(_ *apiwrite.Validation, _ string, value any) []string {
	name := phpvalue.Trim(apiwrite.String(value))
	switch {
	case value == "0" || value == "":
	case len(name) > 255:
		return []string{"The :attribute must not exceed 255 characters."}
	case strings.ContainsAny(name, `/\`):
		return []string{"The :attribute cannot contain path separators."}
	case strings.HasPrefix(name, "."):
		return []string{"The :attribute cannot start with a dot (hidden files not allowed)."}
	case !dynamicNameCharacters.MatchString(name):
		return []string{"The :attribute may only contain letters, numbers, dashes, underscores, and dots."}
	case name == "coolify.yaml" || name == "coolify.yml" || name == "Caddyfile":
		return []string{"The :attribute uses a reserved filename."}
	}
	return nil
}

// DynamicSave is ServerProxyDynamicController::save().
func DynamicSave(c *webauth.Context) (*webauth.Response, error) {
	s, err := servers.Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	in := c.Form()
	name, _ := in.Get("fileName").(string)
	failed := func(err error) (*webauth.Response, error) { return errorToast(c, err, inertia.P("fileName", name)) }
	if err := s.Authorize(c); err != nil {
		return failed(err)
	}
	checked := apiwrite.Input{Map: apiwrite.M("fileName", name, "value", in.Get("value"))}
	if errs := checked.Validate(nil, apiwrite.F("fileName", "required", apiwrite.RuleFunc(validDynamicName)), apiwrite.F("value", "required")); errs.Any() {
		return failed(webaction.InvalidForm{Errors: errs})
	}
	if err := proxy.CheckDynamicName(name); err != nil {
		return failed(err)
	}
	f, err := files(c, s)
	if err != nil {
		return nil, err
	}
	name = f.DynamicName(name)
	content, _ := in.Get("value").(string)
	content, err = f.SaveDynamic(c, name, content, in.Boolean("newFile", false))
	if err != nil {
		return failed(err)
	}
	return success(c, "Dynamic configuration saved.", inertia.P("saved", true, "fileName", name, "value", content))
}

// DynamicDelete is ServerProxyDynamicController::delete().
func DynamicDelete(c *webauth.Context, s *servers.Server) (*webauth.Response, error) {
	f, err := files(c, s)
	if err != nil {
		return nil, err
	}
	name, _ := c.Form().Get("fileName").(string)
	if err := f.DeleteDynamic(c, name); err != nil {
		return nil, err
	}
	return success(c, "File deleted.", inertia.P("deleted", true))
}
