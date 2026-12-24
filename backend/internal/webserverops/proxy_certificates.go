package webserverops

import (
	"math"
	"slices"
	"strconv"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/proxy"
	"app/internal/webauth"
	"app/internal/webservers"
)

// certificatesPage is ServerProxyCertificatesController::show().
func certificatesPage(c *webauth.Context) (*webauth.Response, error) {
	s, err := webservers.Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	admin := s.Admin(c)
	path := func(action string) string { return serverPath(c, s, "server.proxy.certificates."+action) }
	return webservers.Render(c, s, "server.proxy.certificates", "Server/Proxy/Certificates", inertia.P(
		"title", "TLS Certificates | Coolify",
		"isFunctional", s.Functional(), "isTraefik", s.ProxyType() == proxy.Traefik, "pending", s.PendingProxyConfiguration(),
		"requestsP384", s.RequestsP384(), "canUpdate", admin, "canManageProxy", admin, "keepBackups", 10,
		"urls", inertia.P("load", path("load"), "delete", path("delete"), "deleteUnused", path("delete-unused"),
			"restoreBackup", path("backups.restore"), "deleteBackup", path("backups.delete"), "renew", path("renew"), "proxy", serverPath(c, s, "server.proxy")),
	))
}

// certificate is a row of GetTraefikCertificates.
type certificate struct {
	proxy.Certificate
	inUse   any // nil when the server did not tell it.
	keyType any
}

func readCertificates(c *webauth.Context, f proxy.Files) ([]certificate, error) {
	if f.Server.ProxyType() != proxy.Traefik {
		return nil, nil
	}
	contents, found, err := f.AcmeContents(c)
	if err != nil || !found {
		return nil, err
	}
	store, err := proxy.ParseAcme(contents)
	if err != nil {
		return nil, err
	}
	list, err := store.Certificates()
	if err != nil || len(list) == 0 {
		return nil, err
	}
	hosts, known, err := f.Hosts(c)
	if err != nil {
		return nil, err
	}
	out := make([]certificate, len(list))
	for i, item := range list {
		out[i] = certificate{Certificate: item, keyType: item.KeyType()}
		if known {
			out[i].inUse = item.UsedBy(hosts)
		}
	}
	return out, nil
}

// renewable is RenewTraefikCertificateAsP384::canRenew().
func (item certificate) renewable(s *webservers.Server) bool {
	return s.RequestsP384() == true && item.Resolver == "letsencrypt" && item.inUse != false && item.keyType != "ECDSA P-384"
}

// answer is ServerProxyCertificatesController::answer(). Without withList the certificates did not change.
func answer(c *webauth.Context, s *webservers.Server, f proxy.Files, shown []toast, list []certificate, withList, withBackups bool) (*webauth.Response, error) {
	data := inertia.Props{}
	if withList {
		rows := []inertia.Props{}
		for _, item := range list {
			rows = append(rows, inertia.P("id", item.ID, "resolver", item.Resolver, "main_domain", item.Domain, "sans", item.SANs, "store", item.Store,
				"expires_at", item.ExpiresAt(), "key_type", item.keyType, "in_use", item.inUse, "canRenewAsP384", item.renewable(s)))
		}
		data = data.With("certificates", rows)
	}
	if withBackups {
		rows := []inertia.Props{}
		if s.Admin(c) {
			backups, err := f.AcmeBackups(c)
			if err != nil {
				text, ok := messageOf(err)
				if !ok {
					return nil, err
				}
				shown = append(shown, toast{"error", escape(text)})
			}
			for _, backup := range backups {
				rows = append(rows, inertia.P("name", backup.Name, "created_at", backup.CreatedAt, "size", backup.Size, "sizeLabel", formatBytes(backup.Size, 2)))
			}
		}
		data = data.With("backups", rows)
	}
	return toasts(c, shown, data)
}

// formatBytes is formatBytes().
func formatBytes(bytes int64, decimals int) string {
	if bytes <= 0 {
		return "0 B"
	}
	units, value, unit := []string{"B", "KB", "MB", "GB", "TB", "PB"}, float64(bytes), 0
	for value >= 1024 && unit < len(units)-1 {
		value, unit = value/1024, unit+1
	}
	return strconv.FormatFloat(math.Round(value*math.Pow10(decimals))/math.Pow10(decimals), 'f', -1, 64) + " " + units[unit]
}

// readable reads the certificates. An error is one more toast.
func readable(c *webauth.Context, f proxy.Files) (list []certificate, shown []toast, err error) {
	list, err = readCertificates(c, f)
	if err == nil {
		return list, nil, nil
	}
	text, ok := messageOf(err)
	if !ok {
		return nil, nil, err
	}
	return nil, []toast{{"error", escape(text)}}, nil
}

func certificatesLoad(c *webauth.Context) (*webauth.Response, error) {
	s, err := webservers.Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	f, err := files(c, s)
	if err != nil {
		return nil, err
	}
	list, shown, err := readable(c, f)
	if err != nil {
		return nil, err
	}
	return answer(c, s, f, shown, list, true, true)
}

// requiredText validates one required text field.
func requiredText(c *webauth.Context, name string) (string, error) {
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F(name, "required", "string")); errs.Any() {
		return "", invalidForm{errs}
	}
	return in.Text(name), nil
}

const onlyTraefikCertificates = refusal("TLS certificates can only be managed for Traefik proxies.")

// restartRequired tells that Traefik still has the old certificates in memory.
func restartRequired(c *webauth.Context, s *webservers.Server, more func(u *apiwrite.Unit, server *apiwrite.Record) error) error {
	return s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
		if err := setProxy(u, server, "certificates_restart_required", true); err != nil {
			return err
		}
		return more(u, server)
	})
}

// deleteCertificates is DeleteTraefikCertificate with its audit entries.
func deleteCertificates(c *webauth.Context, s *webservers.Server, f proxy.Files, ids []string) (int, error) {
	if s.ProxyType() != proxy.Traefik {
		return 0, onlyTraefikCertificates
	}
	contents, found, err := f.AcmeContents(c)
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, refusal("The Traefik ACME file could not be found.")
	}
	store, err := proxy.ParseAcme(contents)
	if err != nil {
		return 0, err
	}
	list, err := store.Certificates()
	if err != nil {
		return 0, err
	}
	list = slices.DeleteFunc(list, func(item proxy.Certificate) bool { return !slices.Contains(ids, item.ID) })
	if contents, err = store.Without(ids...); err != nil {
		return 0, err
	}
	if err := f.SaveAcme(c, contents); err != nil {
		return 0, err
	}
	return len(list), restartRequired(c, s, func(u *apiwrite.Unit, server *apiwrite.Record) error {
		for _, item := range list {
			if err := u.Audit("ui.proxy.certificate_deleted", webservers.AuditContext(server, "domain", item.Domain, "resolver", item.Resolver)); err != nil {
				return err
			}
		}
		return nil
	})
}

func certificateDelete(c *webauth.Context, s *webservers.Server) (*webauth.Response, error) {
	id, err := requiredText(c, "certificateId")
	if err != nil {
		return nil, err
	}
	f, err := files(c, s)
	if err != nil {
		return nil, err
	}
	if _, err := deleteCertificates(c, s, f, []string{id}); err != nil {
		return nil, err
	}
	list, err := readCertificates(c, f)
	if err != nil {
		return nil, err
	}
	return answer(c, s, f, []toast{{"success", "TLS certificate deleted. Restart Traefik to remove it from the running proxy."}}, list, true, true)
}

func certificatesDeleteUnused(c *webauth.Context, s *webservers.Server) (*webauth.Response, error) {
	f, err := files(c, s)
	if err != nil {
		return nil, err
	}
	list, err := readCertificates(c, f)
	if err != nil {
		return nil, err
	}
	var unused []string
	for _, item := range list {
		if item.inUse == false {
			unused = append(unused, item.ID)
		}
	}
	if len(unused) == 0 {
		if list, err = readCertificates(c, f); err != nil {
			return nil, err
		}
		return answer(c, s, f, []toast{{"info", "No unused TLS certificates found."}}, list, true, false)
	}
	count, err := deleteCertificates(c, s, f, unused)
	if err != nil {
		return nil, err
	}
	if list, err = readCertificates(c, f); err != nil {
		return nil, err
	}
	return answer(c, s, f, []toast{{"success", strconv.Itoa(count) + " unused TLS certificates deleted. Restart Traefik to remove them from the running proxy."}}, list, true, true)
}

// certificateRenew is ServerProxyCertificatesController::renew().
func certificateRenew(c *webauth.Context) (*webauth.Response, error) {
	s, err := webservers.Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	if err := s.Authorize(c); err != nil {
		return nil, err
	}
	id, err := requiredText(c, "certificateId")
	if err != nil {
		return errorToast(c, err, nil)
	}
	f, err := files(c, s)
	if err != nil {
		return nil, err
	}
	list, err := readCertificates(c, f)
	if err != nil {
		return errorToast(c, err, nil)
	}
	index := slices.IndexFunc(list, func(item certificate) bool { return item.ID == id })
	if index < 0 || !list[index].renewable(s) {
		return toasts(c, []toast{{"error", "This certificate cannot be renewed as P-384."}}, nil)
	}
	domain := list[index].Domain
	err = s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
		u.Dispatch(handoff.Job{Class: `App\Jobs\RenewTraefikCertificateJob`, Args: handoff.Args{"server": handoff.Model("Server", server.ID()), "certificateId": id}})
		return u.Audit("ui.proxy.certificate_renewed", webservers.AuditContext(server, "domain", domain))
	})
	if err != nil {
		return errorToast(c, err, nil)
	}
	return success(c, escape("The proxy restarts and requests a P-384 certificate for "+domain+". Refresh this page in a few minutes."), nil)
}

// backupRestore is ServerProxyCertificatesController::restoreBackup().
func backupRestore(c *webauth.Context, s *webservers.Server) (*webauth.Response, error) {
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("backupName", "required", "string"), apiwrite.F("selectedActions", "nullable", "array"),
		apiwrite.F("selectedActions.*", "string")); errs.Any() {
		return nil, invalidForm{errs}
	}
	f, err := files(c, s)
	if err != nil {
		return nil, err
	}
	name := in.Text("backupName")
	if err := f.RestoreAcme(c, name); err != nil {
		return nil, err
	}
	actions, _ := in.Get("selectedActions").([]any)
	restart := slices.Contains(actions, any("restartProxyAfterAcmeRestore"))
	message := "acme.json restored. Restart the proxy to load the restored certificates."
	err = restartRequired(c, s, func(u *apiwrite.Unit, server *apiwrite.Record) error {
		if err := u.Audit("ui.proxy.acme_backup_restored", webservers.AuditContext(server, "backup", name)); err != nil || !restart {
			return err
		}
		// A running Traefik can write its old certificates back to acme.json.
		message = "acme.json restored. The proxy is restarting to load the restored certificates."
		u.Dispatch(handoff.Job{Class: `App\Jobs\RestartProxyJob`, Args: handoff.Args{"server": handoff.Model("Server", server.ID())}})
		return u.Audit("ui.proxy.restarted", webservers.AuditContext(server))
	})
	if err != nil {
		return nil, err
	}
	list, shown, err := readable(c, f)
	if err != nil {
		return nil, err
	}
	return answer(c, s, f, append(shown, toast{"success", message}), list, true, true)
}

// backupDelete is ServerProxyCertificatesController::deleteBackup().
func backupDelete(c *webauth.Context, s *webservers.Server) (*webauth.Response, error) {
	name, err := requiredText(c, "backupName")
	if err != nil {
		return nil, err
	}
	f, err := files(c, s)
	if err != nil {
		return nil, err
	}
	if err := f.DeleteAcmeBackup(c, name); err != nil {
		return nil, err
	}
	err = s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
		return u.Audit("ui.proxy.acme_backup_deleted", webservers.AuditContext(server, "backup", name))
	})
	if err != nil {
		return nil, err
	}
	return answer(c, s, f, []toast{{"success", "acme.json backup deleted."}}, nil, false, true)
}
