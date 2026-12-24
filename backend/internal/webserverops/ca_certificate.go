package webserverops

import (
	"strings"

	"app/internal/activity"
	"app/internal/apiwrite"
	"app/internal/dbstart/certs"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webservers"
)

// caCertificatePage is ServerCaCertificateController::show(). The private key of the certificate never leaves the server side.
func caCertificatePage(c *webauth.Context) (*webauth.Response, error) {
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
		content = authority.Text("ssl_certificate")
		if until := authority.Raw("valid_until"); until != nil {
			end, now := moment(until), c.App.Now().UTC()
			switch {
			case now.After(end):
				validity = inertia.P("status", "Expired", "type", "error")
			case now.AddDate(0, 0, 30).After(end):
				validity = inertia.P("status", "Expiring soon", "type", "error")
			default:
				validity = inertia.P("status", "Valid", "type", "success")
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return webservers.Render(c, s, "server.ca-certificate", "Server/CaCertificate", inertia.P("title", titled(s, "CA Certificate"),
		"certificate", inertia.P("content", content, "validity", validity), "canView", true, "canUpdate", s.Admin(c),
		"urls", inertia.P("save", serverPath(c, s, "server.ca-certificate.save"), "regenerate", serverPath(c, s, "server.ca-certificate.regenerate"))))
}

func authorityOf(u *apiwrite.Unit, server int64) (*apiwrite.Record, error) {
	rows, err := u.List("ssl_certificate", "id", "server_id=$1 AND is_ca_certificate", server)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

// useAuthority writes the certificate to the server and renews the certificates of the databases.
func useAuthority(u *apiwrite.Unit, s *webservers.Server, certificate string) error {
	if _, err := activity.Start(u, s.Server.Server, certs.CACommands(certificate), activity.Options{}); err != nil {
		return err
	}
	u.Dispatch(handoff.Job{Class: `App\Jobs\RegenerateSslCertJob`, Args: handoff.Args{"server_id": s.ID, "force_regeneration": true}})
	return nil
}

// caCertificateSave is ServerCaCertificateController::save().
func caCertificateSave(c *webauth.Context) (*webauth.Response, error) {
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
		return dialog(c, "error", "Certificate content cannot be empty.")
	}
	certificate, clean, readable := certs.ReadCertificate(content)
	switch {
	case strings.HasPrefix(content, "file://"):
		return dialog(c, "error", "Invalid certificate format.")
	case readable && certificate == nil:
		// PHP turns the warning of OpenSSL into an exception, and shows its text.
		return dialog(c, "error", "openssl_x509_read(): X.509 Certificate cannot be retrieved")
	case !readable:
		return webauth.Unported("a certificate that Go cannot read"), nil
	}
	err = s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
		authority, err := authorityOf(u, s.ID)
		if err != nil || authority == nil {
			return err
		}
		if !certs.Signs(authority.Text("ssl_private_key"), certificate) {
			return refusal("This certificate does not match the CA private key of this server. Coolify signs database certificates with that key, so clients would fail with a certificate signature error.")
		}
		if err := authority.Set("ssl_certificate", clean); err != nil {
			return err
		}
		if err := u.Save(authority); err != nil {
			return err
		}
		if err := u.Audit("ui.server.ca_certificate.updated", webservers.AuditContext(server)); err != nil {
			return err
		}
		return useAuthority(u, s, clean)
	})
	if err != nil {
		return dialogError(c, err)
	}
	return dialog(c, "success", "CA Certificate saved successfully.")
}

// caCertificateRegenerate is ServerCaCertificateController::regenerate().
func caCertificateRegenerate(c *webauth.Context) (*webauth.Response, error) {
	s, err := ownServer(c)
	if err != nil {
		return nil, err
	}
	password, _ := c.Input["password"].(string)
	if err := c.EnsurePassword(password); err != nil {
		return nil, err
	}
	err = s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
		pair, err := certs.ReplaceAuthority(u, s.ID)
		if err != nil {
			return err
		}
		if err := u.Audit("ui.server.ca_certificate.regenerated", webservers.AuditContext(server)); err != nil {
			return err
		}
		return useAuthority(u, s, pair.Certificate)
	})
	if err != nil {
		return dialogError(c, err)
	}
	return dialog(c, "success", "CA Certificate regenerated successfully.")
}
