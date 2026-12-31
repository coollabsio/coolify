package clusterapplications

import (
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodeengine"
	"app/internal/workload"
	"app/models"
)

// addDatabase adds the fields that only a database has. The CA certificate is public. The keys never leave Coolify.
func addDatabase(c *apiwrite.Call, w *models.NodeWorkload, row *apiwrite.Map, sensitive bool) error {
	row.Set("type", "database")
	engine := workload.Engine(w)
	if engine == nil {
		return nil
	}
	stored, err := workload.ReadCredentials(c.Unit, w)
	if err != nil {
		return err
	}
	credentials, address := apiwrite.M(), any(nil)
	for _, credential := range engine.Credentials {
		credentials.Set(credential.Key, nil)
		if sensitive && !contains(stored.Locked, credential.Key) {
			credentials.Set(credential.Key, stored.Values[credential.Key])
		}
	}
	if url := workload.DatabaseURL(w, stored); sensitive && url != "" {
		address = url
	}
	row.Set("credentials", credentials)
	row.Set("internal_db_url", address)

	mode, until, authority := any(nil), any(nil), any(nil)
	if value := engine.Mode(stringOf(w.SSLMode)); value != "" {
		mode = value
	}
	if w.EnableSSL {
		certificate, err := workload.Certificate(c.Unit, w)
		if err != nil {
			return err
		}
		if certificate != nil {
			until = certificate.ValidUntil.Format("2006-01-02T15:04:05-07:00")
		}
	}
	if cluster, err := workload.ClusterOf(c.Unit, w.ID); err == nil {
		ca, err := workload.Authority(c.Unit, cluster)
		if err != nil {
			return err
		}
		if ca != nil {
			if authority, err = ca.SSLCertificate.Open(c.Crypt); err != nil {
				return err
			}
		}
	} else if actionError(err) == err { // Without a server it has no cluster.
		return err
	}
	row.Set("enable_ssl", w.EnableSSL)
	row.Set("ssl_mode", mode)
	row.Set("ssl_host_names", workload.SSLHostNames(w))
	row.Set("ssl_certificate_valid_until", until)
	row.Set("ca_certificate", authority)
	return nil
}

func stringOf(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// CreateDatabase creates a database with generated credentials and a data volume, and deploys it with instant_deploy.
func CreateDatabase(c *apiwrite.Call) (*apiwrite.Response, error) {
	engine := nodeengine.Find(c.Param("engine"))
	if engine == nil {
		return nil, apiwrite.FailMessage(404, "Unknown database engine.")
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	fields := []apiwrite.FieldRules{apiwrite.F("image", "nullable", "string", "max:255", apiwrite.DockerImageFormat)}
	return create(c, in, fields, func(input workload.Input) (*models.NodeWorkload, error) {
		input.Engine, input.Image = engine, in.Text("image")
		return workload.Create(c.Ctx, c.Acting(), clusternode.Link(), input)
	})
}

// UpdateDatabase changes the settings of a database. All but the name and the description apply at the next deployment.
func UpdateDatabase(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Write)
	if err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	fields := []string{"name", "description", "internal_dns_name", "image", "credentials", "enable_ssl", "ssl_mode", "ssl_host_names"}
	if err := validate(in, fields, apiwrite.F("name", "string"), apiwrite.F("description", "string|nullable"), apiwrite.F("internal_dns_name", "string"),
		apiwrite.F("image", "string"), apiwrite.F("credentials", "array"), apiwrite.F("enable_ssl", "boolean"), apiwrite.F("ssl_mode", "string|nullable"),
		apiwrite.F("ssl_host_names", "string|nullable")); err != nil {
		return nil, err
	}
	optional := func(field string) *string {
		if !in.Has(field) {
			return nil
		}
		value := in.Text(field)
		return &value
	}
	if in.Has("internal_dns_name") {
		if _, err := workload.RenameDNS(c.Unit, found.ID, in.Text("internal_dns_name")); err != nil {
			return nil, actionError(err)
		}
	}
	change := workload.DatabaseChange{Name: optional("name"), Description: optional("description"), Image: optional("image"), Credentials: map[string]any{}}
	if credentials, ok := in.Get("credentials").(*apiwrite.Map); ok && credentials != nil {
		for _, key := range credentials.Keys() {
			change.Credentials[key] = credentials.Get(key)
		}
	}
	if err := workload.SaveDatabase(c.Unit, found.ID, change); err != nil {
		return nil, actionError(err)
	}
	if in.Has("enable_ssl") || in.Has("ssl_mode") || in.Has("ssl_host_names") {
		ssl := workload.SSLChange{Mode: optional("ssl_mode"), HostNames: optional("ssl_host_names")}
		if in.Has("enable_ssl") {
			enabled := in.Boolean("enable_ssl", false)
			ssl.Enabled = &enabled
		}
		if err := workload.SaveSSL(c.Unit, found.ID, ssl); err != nil {
			return nil, actionError(err)
		}
	}
	return Show(c)
}
