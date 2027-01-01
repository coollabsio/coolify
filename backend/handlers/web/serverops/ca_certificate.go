package serverops

import (
	"strings"

	"app/handlers/web/servers"
	"app/internal/activity"
	"app/internal/apiwrite"
	"app/internal/dbstart/certs"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

// CaCertificatePage is ServerCaCertificateController::show(). The private key of the certificate never leaves the server side.
func CaCertificatePage(c *webauth.Context) (*webauth.Response, error) {
	s, missing, err := pageServer(c)
	if s == nil {
		return missing, err
	}
	content, validity := "", any(nil)
	err = c.App.Write.InTx(c, func(u *apiwrite.Unit) error {
		authority, err := authorityOf(u, s.ID)
		if err != nil || authority == nil {
			return err
		}
		content = authority.SSLCertificate.Text(u.Crypt)
		end, now := authority.ValidUntil, c.App.Now().UTC()
		switch {
		case now.After(end):
			validity = inertia.P("status", "Expired", "type", "error")
		case now.AddDate(0, 0, 30).After(end):
			validity = inertia.P("status", "Expiring soon", "type", "error")
		default:
			validity = inertia.P("status", "Valid", "type", "success")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return servers.Render(c, s, "server.ca-certificate", "Server/CaCertificate", inertia.P("title", titled(s, "CA Certificate"),
		"certificate", inertia.P("content", content, "validity", validity), "canView", true, "canUpdate", s.Admin(c),
		"urls", inertia.P("save", serverPath(c, s, "server.ca-certificate.save"), "regenerate", serverPath(c, s, "server.ca-certificate.regenerate"))))
}

func authorityOf(u *apiwrite.Unit, server int64) (*models.SslCertificate, error) {
	return models.First[models.SslCertificate](u.Ctx, "id", "server_id=$1 AND is_ca_certificate", server)
}

// useAuthority writes the certificate to the server and renews the certificates of the databases.
func useAuthority(u *apiwrite.Unit, s *servers.Server, certificate string) error {
	if _, err := activity.Start(u, s.Server.Server, certs.CACommands(certificate), activity.Options{}); err != nil {
		return err
	}
	u.Dispatch(handoff.Job{Class: `App\Jobs\RegenerateSslCertJob`, Args: handoff.Args{"server_id": s.ID, "force_regeneration": true}})
	return nil
}

// CaCertificateSave is ServerCaCertificateController::save().
func CaCertificateSave(c *webauth.Context) (*webauth.Response, error) {
	s, err := ownServer(c)
	if err != nil {
		return nil, err
	}
	password, _ := c.Input["password"].(string)
	if err := c.EnsurePassword(password); err != nil {
		return nil, err
	}
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("certificateContent", "nullable", "string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	content := in.Text("certificateContent")
	if !apiwrite.Bool(content) {
		return webshell.AnswerToast(c, webshell.HtmlToast("error", "Certificate content cannot be empty."))
	}
	certificate, clean, _ := certs.ReadCertificate(content)
	switch {
	case strings.HasPrefix(content, "file://"):
		return webshell.AnswerToast(c, webshell.HtmlToast("error", "Invalid certificate format."))
	case certificate == nil:
		// PHP turns the warning of OpenSSL into an exception, and shows its text.
		return webshell.AnswerToast(c, webshell.HtmlToast("error", "openssl_x509_read(): X.509 Certificate cannot be retrieved"))
	}
	err = s.Change(c, func(u *apiwrite.Unit, server *models.Server, _ *models.ServerSetting) error {
		authority, err := authorityOf(u, s.ID)
		if err != nil || authority == nil {
			return err
		}
		if !certs.Signs(authority.SSLPrivateKey.Text(u.Crypt), certificate) {
			return webauth.Refusal("This certificate does not match the CA private key of this server. Coolify signs database certificates with that key, so clients would fail with a certificate signature error.")
		}
		if err := models.Update(u.Ctx, authority, apiwrite.M("ssl_certificate", clean)); err != nil {
			return err
		}
		if err := u.Audit("ui.server.ca_certificate.updated", servers.AuditContext(server)); err != nil {
			return err
		}
		return useAuthority(u, s, clean)
	})
	if err != nil {
		return dialogError(c, err)
	}
	return webshell.AnswerToast(c, webshell.HtmlToast("success", "CA Certificate saved successfully."))
}

// CaCertificateRegenerate is ServerCaCertificateController::regenerate().
func CaCertificateRegenerate(c *webauth.Context) (*webauth.Response, error) {
	s, err := ownServer(c)
	if err != nil {
		return nil, err
	}
	password, _ := c.Input["password"].(string)
	if err := c.EnsurePassword(password); err != nil {
		return nil, err
	}
	err = s.Change(c, func(u *apiwrite.Unit, server *models.Server, _ *models.ServerSetting) error {
		pair, err := certs.ReplaceAuthority(u, s.ID)
		if err != nil {
			return err
		}
		if err := u.Audit("ui.server.ca_certificate.regenerated", servers.AuditContext(server)); err != nil {
			return err
		}
		return useAuthority(u, s, pair.Certificate)
	})
	if err != nil {
		return dialogError(c, err)
	}
	return webshell.AnswerToast(c, webshell.HtmlToast("success", "CA Certificate regenerated successfully."))
}
