package webresource

import (
	"errors"
	"net/http"
	"path"
	"slices"

	"app/internal/apiwrite"
	"app/internal/containerlogs"
	"app/internal/databaseops"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/proxy"
	"app/internal/remote"
	"app/internal/webauth"
	"app/internal/webplace"
)

func init() {
	kinds := []string{"database"}
	AddAction(kinds, "general.init-scripts.add", Action("", databaseAction(ofType("postgresql", (*databaseEditor).addScript))))
	AddAction(kinds, "general.init-scripts.save", Action("", databaseAction(ofType("postgresql", (*databaseEditor).saveScript))))
	AddAction(kinds, "general.init-scripts.delete", Action("", databaseAction(ofType("postgresql", (*databaseEditor).deleteScript))))
	AddAction(kinds, "general.keep-data-volume", Action("", databaseAction(ofType("clickhouse", (*databaseEditor).keepVolume))))
	AddAction(kinds, "general.proxy-logs", Action("", databaseAction((*databaseEditor).proxyLogs)))
	AddAction(kinds, "general.proxy-logs.copy", Action("", databaseAction(func(e *databaseEditor) (*webauth.Response, error) { return e.exportProxyLogs(false) })))
	AddAction(kinds, "general.proxy-logs.download", Action("", databaseAction(func(e *databaseEditor) (*webauth.Response, error) { return e.exportProxyLogs(true) })))
}

// ofType is a 404 for another engine, before the policy.
func ofType(kind string, fn func(*databaseEditor) (*webauth.Response, error)) func(*databaseEditor) (*webauth.Response, error) {
	return func(e *databaseEditor) (*webauth.Response, error) {
		if e.kind != kind {
			return nil, webauth.NotFound
		}
		if err := e.Authorize("update"); err != nil {
			return nil, err
		}
		return fn(e)
	}
}

const scriptName = "init script filename"

// errScript is a 500, because PHP does not catch the TypeError of a script that is not an object.
var errScript = errors.New("an init script is not an object")

// scripts are the init scripts, which can have broken items. A text instead of a list is a 500.
func (p *Page) scripts() ([]any, error) {
	switch stored := p.Record.Get("init_scripts").(type) {
	case nil:
		return nil, nil
	case []any:
		return stored, nil
	case *apiwrite.Map:
		list := []any{}
		for _, key := range stored.Keys() {
			list = append(list, stored.Get(key))
		}
		return list, nil
	}
	return nil, errors.New("the init scripts are not a list")
}

// nameless tells whether PHP stops at a script without a filename when it looks at these scripts.
func nameless(scripts []any) (missing bool, err error) {
	for _, item := range scripts {
		script, ok := item.(*apiwrite.Map)
		if !ok {
			return false, errScript
		}
		if !script.Has("filename") {
			return true, nil
		}
	}
	return false, nil
}

func missingKey(name string) string { return E(`Undefined array key "` + name + `"`) }

func named(name any) func(any) bool {
	return func(item any) bool {
		script, ok := item.(*apiwrite.Map)
		return ok && script.Get("filename") == name
	}
}

func (e *databaseEditor) storeScripts(scripts []any, number bool) error {
	for i, item := range scripts {
		if !number {
			break
		}
		script, ok := item.(*apiwrite.Map)
		if !ok {
			return errScript
		}
		script.Set("index", int64(i))
	}
	if err := e.set(e.Record, "init_scripts", scripts); err != nil {
		return err
	}
	return e.Unit.Save(e.Record)
}

func (e *databaseEditor) addScript() (*webauth.Response, error) {
	if err := invalid(e.in.Validate(nil, apiwrite.F("new_filename", "required|string"), apiwrite.F("new_content", "required|string"))); err != nil {
		return nil, err
	}
	name := e.in.Text("new_filename")
	if err := proxy.CheckFileName(name, scriptName); err != nil {
		return Error(e.Context, E(err.Error()))
	}
	scripts, err := e.scripts()
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(scripts, named(name)) {
		return Error(e.Context, "Filename already exists.")
	}
	if err := e.storeScripts(append(scripts, apiwrite.M("index", int64(len(scripts)), "filename", name, "content", e.in.Get("new_content"))), false); err != nil {
		return nil, err
	}
	return Toasts(e.Context, inertia.P("saved", true), Toast{"success", "Success", "Init script added."})
}

// removeScript deletes the file of a script on the server. path.Base keeps the command in the directory of the scripts.
func (e *databaseEditor) removeScript(name string) error {
	if name = path.Base(name); name == "." || name == "/" {
		name = ""
	}
	_, err := e.Run("rm -f " + remote.Quote("/data/coolify/databases/"+e.Record.UUID()+"/docker-entrypoint-initdb.d/"+name))
	return err
}

func (e *databaseEditor) saveScript() (*webauth.Response, error) {
	if err := invalid(e.in.Validate(nil, apiwrite.F("originalFilename", "required|string"), apiwrite.F("filename", "nullable|string"), apiwrite.F("content", "nullable|string"))); err != nil {
		return nil, err
	}
	original, name := e.in.Get("originalFilename"), e.in.Get("filename")
	scripts, err := e.scripts()
	if err != nil {
		return nil, err
	}
	if host, err := e.Host(); err != nil || host == nil {
		return nil, errOr(err, webauth.NotFound)
	}
	at := slices.IndexFunc(scripts, named(original))
	if name != original && slices.ContainsFunc(scripts, named(name)) {
		return Error(e.Context, "A script with this filename already exists.")
	}
	if at < 0 || name != original {
		if err := proxy.CheckFileName(apiwrite.String(name), scriptName); err != nil {
			return Error(e.Context, E(err.Error()))
		}
	}
	if at >= 0 && name != original {
		if err := e.removeScript(apiwrite.String(original)); err != nil {
			return Error(e.Context, E(err.Error()))
		}
	}
	looked := scripts
	if at >= 0 {
		looked = scripts[:at]
	}
	if missing, err := nameless(looked); err != nil {
		return nil, err
	} else if missing {
		return Error(e.Context, missingKey("filename"))
	}
	if at >= 0 && !scripts[at].(*apiwrite.Map).Has("index") {
		return Error(e.Context, missingKey("index"))
	}
	script := apiwrite.M("index", int64(0), "filename", name, "content", e.in.Get("content"))
	if at < 0 {
		scripts = append(scripts, script)
	} else {
		scripts[at] = script
	}
	if err := e.storeScripts(scripts, true); err != nil {
		return nil, err
	}
	return Toasts(e.Context, inertia.P("saved", true), Toast{"success", "Success", "Init script saved and updated."})
}

func errOr(err, other error) error {
	if err != nil {
		return err
	}
	return other
}

func (e *databaseEditor) deleteScript() (*webauth.Response, error) {
	if err := invalid(e.in.Validate(nil, apiwrite.F("filename", "required|string"))); err != nil {
		return nil, err
	}
	name := e.in.Get("filename")
	scripts, err := e.scripts()
	if err != nil {
		return nil, err
	}
	if host, err := e.Host(); err != nil || host == nil {
		return nil, errOr(err, webauth.NotFound)
	}
	if !slices.ContainsFunc(scripts, named(name)) {
		return Toasts(e.Context, nil)
	}
	if err := e.removeScript(apiwrite.String(name)); err != nil {
		return Error(e.Context, E(err.Error()))
	}
	if missing, err := nameless(scripts); err != nil {
		return nil, err
	} else if missing {
		return Error(e.Context, missingKey("filename"))
	}
	if err := e.storeScripts(slices.DeleteFunc(scripts, named(name)), true); err != nil {
		return nil, err
	}
	return Success(e.Context, "Init script deleted from the database and the server.")
}

// keepVolume is keepAnonymousDataVolume().
func (e *databaseEditor) keepVolume() (*webauth.Response, error) {
	name, err := databaseops.AnonymousDataVolume(e.Unit, e.Record)
	if err != nil {
		return nil, err
	}
	if name == "" {
		return Toasts(e.Context, nil, Toast{"info", "Info", "This database already uses its data volume."})
	}
	const directory = "/var/lib/clickhouse"
	volume, err := webplace.First(e.Unit, "local_persistent_volume", "id", "resource_type=$1 AND resource_id=$2 AND mount_path=$3", e.Record.Model.Class, e.Record.ID(), directory)
	if err != nil {
		return nil, err
	}
	if volume == nil {
		_, err = e.Unit.Create("local_persistent_volume", apiwrite.M("name", name, "mount_path", directory, "resource_id", e.Record.ID(), "resource_type", e.Record.Model.Class))
	} else if err = e.set(volume, "name", name); err == nil {
		err = e.Page.save(volume)
	}
	if err != nil {
		return nil, err
	}
	return Success(e.Context, "The current data volume is now the data volume of this database. You can restart it safely.")
}

// proxyServer is the server of the proxy container. allowed is false for a user who cannot change the database. The
// server is nil when it cannot give logs.
func (e *databaseEditor) proxyServer() (server *logServer, allowed bool, err error) {
	allowed, err = e.Can("update")
	if err != nil || !allowed {
		return nil, false, err
	}
	host, err := e.Host()
	if err != nil || host == nil {
		return nil, false, err
	}
	if server, err = e.logServer(host.ID); err != nil {
		return nil, false, err
	}
	if server.TeamID != e.TeamID {
		return nil, false, nil
	}
	if !server.Functional() {
		return nil, true, nil
	}
	return server, true, nil
}

func (e *databaseEditor) viewProxy(server *logServer, flags string, limit int, timestamps bool) (string, error) {
	return containerlogs.View(e.Unit.Ctx, e.Unit.Remote, server.Server.Server, server.IsSwarm(), e.Record.UUID()+"-proxy", flags, limit, timestamps)
}

func (e *databaseEditor) proxyLogs() (*webauth.Response, error) {
	lines := logLines(e.in)
	server, allowed, err := e.proxyServer()
	if err != nil {
		return nil, err
	}
	logs := ""
	switch {
	case !allowed:
		logs = "Unauthorized."
	case server != nil:
		flags := "-n " + containerlogs.Tail(lines) + " -t"
		if text, ok := e.in.Get("since").(string); ok {
			if after, ok := containerlogs.SinceFlags(text); ok {
				flags = after
			}
		}
		if logs, err = e.viewProxy(server, flags, containerlogs.MaxDisplay, true); err != nil {
			return nil, err
		}
	}
	return e.JSON(http.StatusOK, inertia.P("logs", logs, "lines", lines))
}

func (e *databaseEditor) exportProxyLogs(download bool) (*webauth.Response, error) {
	if err := invalid(e.in.Validate(nil, apiwrite.F("hide_secrets", "nullable|boolean"))); err != nil {
		return nil, err
	}
	server, _, err := e.proxyServer()
	if err != nil {
		return nil, err
	}
	logs := ""
	if server != nil {
		timestamps, limit, flags := e.in.Boolean("timestamps", true), containerlogs.MaxDisplay, "-n "+containerlogs.Tail(logLines(e.in))
		if download {
			limit, flags = containerlogs.MaxDownload, ""
		}
		if timestamps {
			flags = phpvalue.Trim(flags + " -t")
		}
		if logs, err = e.viewProxy(server, flags, limit, timestamps); err != nil {
			return nil, err
		}
		if logs, err = e.exportText(e.in, logs, false); err != nil {
			return nil, err
		}
	}
	return e.JSON(http.StatusOK, inertia.P("logs", logs))
}
