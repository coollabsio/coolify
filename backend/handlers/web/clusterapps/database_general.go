package clusterapps

import (
	"crypto/md5"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodeengine"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

const filesCapability = "workload.files.v1"

func (p *page) isDatabase() bool { return workload.IsDatabase(p.workload) }

func (p *page) kindLabel() string {
	if p.isDatabase() {
		return "database"
	}
	return "application"
}

// databaseGeneral is ClusterDatabaseGeneralSection::props().
func (p *page) databaseGeneral() (inertia.Props, error) {
	engine := workload.Engine(p.workload)
	if engine == nil {
		return nil, webauth.Missing("NodeWorkload")
	}
	update, err := p.may(clusternode.Write)
	if err != nil {
		return nil, err
	}
	sensitive, err := p.may(clusternode.ReadSensitive)
	if err != nil {
		return nil, err
	}
	stored, err := p.readCredentials(sensitive)
	if err != nil {
		return nil, err
	}
	details, err := p.databaseDetails(engine, stored, sensitive)
	if err != nil {
		return nil, err
	}
	wasDeployed, err := workload.WasDeployed(p.unit.Ctx, p.workload.ID)
	if err != nil {
		return nil, err
	}
	credentials := []inertia.Props{}
	for _, credential := range engine.Credentials {
		credentials = append(credentials, inertia.P("key", credential.Key, "label", credential.Label,
			"isSecret", credential.Secret(), "isFile", credential.File))
	}
	locked := []string{}
	if sensitive {
		locked = append(locked, stored.Locked...)
	}
	var databaseURL any
	if sensitive {
		if text := workload.DatabaseURL(p.workload, stored); text != "" {
			databaseURL = text
		}
	}
	dnsName := phpvalue.OrEmpty(p.workload.InternalDNSName)
	var internalHostname any
	if host := p.hostname(); host != "" {
		internalHostname = host
	}
	ssl, err := p.databaseSSL(engine)
	if err != nil {
		return nil, err
	}
	files, err := p.databaseFiles(engine, sensitive)
	if err != nil {
		return nil, err
	}
	at := func(name string) string { return p.link("project.cluster-application.general." + name) }
	return inertia.P(
		"pollInterval", 10000,
		"canUpdate", update,
		"canViewSecrets", sensitive,
		"typeLabel", engine.Label,
		"port", engine.Port,
		"wasDeployed", wasDeployed,
		"details", details,
		"credentials", credentials,
		"lockedCredentials", locked,
		"internalHostname", internalHostname,
		"databaseUrl", databaseURL,
		"dns", inertia.P("kind", p.kindLabel(), "name", dnsName, "suffix", workload.DNSSuffix, "stackAddress", p.stackAddress()),
		"ssl", ssl,
		"files", files,
		"urls", inertia.P(
			"save", at("database"),
			"dns", at("internal-dns-name"),
			"ssl", at("ssl"),
			"sslHostNames", at("ssl.host-names"),
			"regenerateSsl", at("ssl.regenerate"),
			"regenerateCa", at("ssl.regenerate-ca"),
			"config", at("config"),
			"initScriptAdd", at("init-scripts.add"),
			"initScriptSave", at("init-scripts.save"),
			"initScriptDelete", at("init-scripts.delete")),
	), nil
}

func (p *page) readCredentials(sensitive bool) (workload.Credentials, error) {
	out := workload.Credentials{Values: map[string]string{}, Locked: []string{}}
	if !sensitive {
		return out, nil
	}
	return workload.ReadCredentials(p.unit, p.workload)
}

// databaseDetails is the `details` values of the form, with credentials only for a user who may read them.
func (p *page) databaseDetails(engine *nodeengine.Engine, stored workload.Credentials, sensitive bool) (inertia.Props, error) {
	image, err := workload.Image(p.unit.Ctx, p.workload.ID)
	if err != nil {
		return nil, err
	}
	details := inertia.P("name", p.workload.Name, "description", phpvalue.OrEmpty(p.workload.Description), "databaseImage", image)
	if sensitive {
		for _, credential := range engine.Credentials {
			details = details.With("databaseCredentials."+credential.Key, stored.Values[credential.Key])
		}
	}
	return details, nil
}

func (p *page) databaseDetailsValues() (inertia.Props, error) {
	engine := workload.Engine(p.workload)
	if engine == nil {
		return nil, webauth.Missing("NodeWorkload")
	}
	sensitive, err := p.may(clusternode.ReadSensitive)
	if err != nil {
		return nil, err
	}
	stored, err := p.readCredentials(sensitive)
	if err != nil {
		return nil, err
	}
	return p.databaseDetails(engine, stored, sensitive)
}

func (p *page) databaseSSL(engine *nodeengine.Engine) (inertia.Props, error) {
	cluster, _, err := p.cluster()
	if err != nil {
		return nil, err
	}
	var authority *models.SslCertificate
	caPEM := ""
	if cluster != nil {
		if authority, err = workload.Authority(p.unit, cluster.ID); err != nil {
			return nil, err
		}
		if authority != nil {
			if caPEM, err = authority.SSLCertificate.Open(p.unit.Crypt); err != nil {
				return nil, err
			}
		}
	}
	var certificate *models.SslCertificate
	if p.workload.EnableSSL {
		if certificate, err = workload.Certificate(p.unit, p.workload); err != nil {
			return nil, err
		}
	}
	var validUntil, validState any
	if certificate != nil {
		end := certificate.ValidUntil
		validUntil = end.Format("02.01.2006 15:04:05")
		switch now := p.unit.Now(); {
		case now.After(end):
			validState = "expired"
		case now.AddDate(0, 0, 30).After(end):
			validState = "expiring"
		default:
			validState = "valid"
		}
	}
	names := []string{}
	if certificate != nil {
		for _, name := range workload.CertificateNames(certificate) {
			if _, after, found := strings.Cut(name, ":"); found {
				name = after
			}
			names = append(names, name)
		}
	}
	var caValidUntil any
	if authority != nil {
		caValidUntil = authority.ValidUntil.Format("02.01.2006 15:04:05")
	}
	modeOptions := []inertia.Props{}
	for _, mode := range engine.Modes {
		modeOptions = append(modeOptions, inertia.P("value", mode.Value, "label", mode.Label))
	}
	var sslMode any
	if len(engine.Modes) > 0 {
		sslMode = engine.Mode(phpvalue.OrEmpty(p.workload.SSLMode))
	}
	var tlsPort, httpsPort any
	if engine.TLSPort != engine.Port {
		tlsPort = engine.TLSPort
	}
	if engine.Type == "clickhouse" {
		httpsPort = int64(nodeengine.HTTPSPort)
	}
	admin := false
	if cluster != nil {
		if team := p.User.TeamByID(cluster.TeamID); team != nil && team.Admin() {
			admin = true
		}
	}
	return inertia.P(
		"enableSsl", p.workload.EnableSSL,
		"sslMode", sslMode,
		"sslHostNames", strings.Join(workload.SSLHostNames(p.workload), ", "),
		"caCertificatePem", caPEM,
		"modeOptions", modeOptions,
		"validUntil", validUntil,
		"validUntilState", validState,
		"certificateNames", names,
		"hasCa", authority != nil,
		"caValidUntil", caValidUntil,
		"canRegenerateCa", admin,
		"tlsPort", tlsPort,
		"httpsPort", httpsPort,
	), nil
}

func (p *page) databaseFiles(engine *nodeengine.Engine, sensitive bool) (any, error) {
	if engine.ConfigPath == "" && !engine.InitScripts {
		return nil, nil
	}
	supported, err := workload.FilesSupported(p.unit, p.workload.ID)
	if err != nil {
		return nil, err
	}
	intro := "The server reads it with its other configuration files."
	switch engine.Type {
	case "postgresql":
		intro = "PostgreSQL starts with -c config_file, so the file replaces the default configuration. Keep listen_addresses = '*'."
	case "mongodb":
		intro = "MongoDB starts with --config."
	case "redis", "keydb":
		intro = "The server reads the file first. Coolify still sets the password and no longer forces appendonly yes."
	}
	config := ""
	scripts := []inertia.Props{}
	if sensitive {
		if config, err = workload.DatabaseConfig(p.unit, p.workload); err != nil {
			return nil, err
		}
		list, err := workload.InitScripts(p.unit, p.workload)
		if err != nil {
			return nil, err
		}
		for _, script := range list {
			key := fmt.Sprintf("%x", md5.Sum([]byte(script.Filename)))
			scripts = append(scripts, inertia.P("key", key, "filename", script.Filename, "content", script.Content))
		}
	}
	return inertia.P(
		"hasConfig", engine.ConfigPath != "",
		"hasInitScripts", engine.InitScripts,
		"configHelper", "Mounted at "+engine.ConfigPath+". "+intro+" Redeploy the database to apply a change. At most 1 MiB.",
		"supported", supported,
		"capability", filesCapability,
		"initScriptsPath", nodeengine.InitScriptsPath,
		"databaseConfig", config,
		"initScripts", scripts,
	), nil
}

// rawTexts is SavesClusterGeneral::texts(): the texts as the browser sent them, without trimming or empty-to-null.
func rawTexts(c *webauth.Context, fields ...string) (map[string]string, error) {
	values := map[string]string{}
	for _, field := range fields {
		values[field] = ""
	}
	raw, err := io.ReadAll(c.R.Body)
	if err != nil {
		return values, nil
	}
	var body map[string]any
	if json.Unmarshal(raw, &body) != nil {
		return values, nil
	}
	for _, field := range fields {
		value, found := body[field]
		if !found {
			continue
		}
		text, isText := value.(string)
		if !isText {
			return nil, webauth.Fail(field, "This field must be a text.")
		}
		values[field] = text
	}
	return values, nil
}

// databaseSaved is SavesClusterGeneral::saveWorkload(): a save needs Write, and answers the saved values or an error toast.
func databaseSaved(save func(*page) (string, error), values func(*page) (inertia.Props, error)) webauth.Handler {
	run := opened(func(p *page) (*webauth.Response, error) {
		if err := p.need(clusternode.Write); err != nil {
			return nil, err
		}
		text, err := save(p)
		if err != nil {
			return nil, err
		}
		var saved any
		if values != nil {
			shown, err := values(p)
			if err != nil {
				return nil, err
			}
			saved = shown
		}
		return resources.Toasts(p.Context, inertia.P("saved", true, "values", saved),
			resources.Toast{Type: "success", Title: "Success", Text: text})
	})
	return func(c *webauth.Context) (*webauth.Response, error) {
		response, err := run(c)
		if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
			if refusal.Denied {
				return nil, &webauth.Abort{Status: 403, Message: refusal.Message}
			}
			return resources.Error(c, phpvalue.EscapeHTML(refusal.Message))
		}
		return response, err
	}
}

func (p *page) needDatabase() error {
	if !p.isDatabase() {
		return webauth.Missing("NodeWorkload")
	}
	return nil
}

// firstErrorField is ClusterDatabaseFiles::store() with one field for the first message of the files validator.
func firstErrorField(err error, field string) error {
	if invalid, ok := errors.AsType[*workload.Invalid](err); ok {
		return webauth.Fail(field, invalid.Errors.First())
	}
	return err
}

func databaseValidation(err error) error {
	invalid, ok := errors.AsType[*workload.Invalid](err)
	if !ok {
		return err
	}
	out := apiwrite.NewErrors()
	invalid.Errors.All(func(attribute, message string) {
		field := attribute
		if key, found := strings.CutPrefix(attribute, "credentials."); found {
			field = "databaseCredentials." + key
		} else if attribute == "image" {
			field = "databaseImage"
		}
		out.Add(field, message)
	})
	return webauth.Errors(out)
}

// SaveDatabase is ClusterDatabaseGeneralSection::saveDatabase().
var SaveDatabase = databaseSaved(func(p *page) (string, error) {
	if err := p.needDatabase(); err != nil {
		return "", err
	}
	engine := workload.Engine(p.workload)
	if engine == nil {
		return "", webauth.Missing("NodeWorkload")
	}
	sensitive, err := p.may(clusternode.ReadSensitive)
	if err != nil {
		return "", err
	}
	stored, err := p.readCredentials(sensitive)
	if err != nil {
		return "", err
	}
	locked := map[string]bool{}
	if sensitive {
		for _, key := range stored.Locked {
			locked[key] = true
		}
	}
	fields := []string{"name", "description", "databaseImage"}
	if sensitive {
		for _, credential := range engine.Credentials {
			fields = append(fields, "databaseCredentials."+credential.Key)
		}
	}
	input, err := rawTexts(p.Context, fields...)
	if err != nil {
		return "", err
	}
	change := workload.DatabaseChange{
		Name: new(input["name"]), Description: new(input["description"]), Image: new(input["databaseImage"]),
		Credentials: map[string]any{},
	}
	if sensitive {
		for _, credential := range engine.Credentials {
			if !locked[credential.Key] {
				change.Credentials[credential.Key] = input["databaseCredentials."+credential.Key]
			}
		}
	}
	if err := workload.SaveDatabase(p.unit, p.workload.ID, change); err != nil {
		return "", databaseValidation(err)
	}
	if err := p.reload(); err != nil {
		return "", err
	}
	return "Database updated. Redeploy the database to apply the changes.", nil
}, (*page).databaseDetailsValues)

// SaveDatabaseInternalDNSName is ClusterDatabaseGeneralSection::saveInternalDnsName().
var SaveDatabaseInternalDNSName = databaseSaved(func(p *page) (string, error) {
	input, err := rawTexts(p.Context, "internalDnsName")
	if err != nil {
		return "", err
	}
	renamed, err := workload.RenameDNS(p.unit, p.workload.ID, input["internalDnsName"])
	if invalid, ok := errors.AsType[*workload.Invalid](err); ok {
		return "", webauth.Fail("internalDnsName", invalid.Errors.First())
	}
	if err != nil {
		return "", err
	}
	if err := p.reload(); err != nil {
		return "", err
	}
	if renamed {
		return "Internal DNS name updated. Update the applications that use the old name.", nil
	}
	return "The internal DNS name did not change.", nil
}, func(p *page) (inertia.Props, error) {
	return inertia.P("internalDnsName", phpvalue.OrEmpty(p.workload.InternalDNSName)), nil
})

var sslFields = map[string]string{"enable_ssl": "enableSsl", "ssl_mode": "sslMode", "ssl_host_names": "sslHostNames"}

func databaseSSLValidation(err error) error {
	invalid, ok := errors.AsType[*workload.Invalid](err)
	if !ok {
		return err
	}
	out := apiwrite.NewErrors()
	invalid.Errors.All(func(attribute, message string) {
		field := sslFields[attribute]
		if field == "" {
			field = attribute
		}
		out.Add(field, message)
	})
	return webauth.Errors(out)
}

// SaveDatabaseSSL is ClusterDatabaseGeneralSection::saveSsl().
var SaveDatabaseSSL = databaseSaved(func(p *page) (string, error) {
	if err := p.needDatabase(); err != nil {
		return "", err
	}
	engine := workload.Engine(p.workload)
	if engine == nil {
		return "", webauth.Missing("NodeWorkload")
	}
	in := p.Form()
	check := apiwrite.Input{Map: apiwrite.M("enableSsl", in.Get("enableSsl"))}
	rules := []apiwrite.FieldRules{apiwrite.F("enableSsl", "sometimes|boolean")}
	if len(engine.Modes) > 0 {
		check.Set("sslMode", in.Get("sslMode"))
		rules = append(rules, apiwrite.F("sslMode", "sometimes", "nullable", "string"))
	}
	if errs := check.Validate(nil, rules...); errs.Any() {
		return "", webauth.Errors(errs)
	}
	enabled := in.Boolean("enableSsl", false)
	change := workload.SSLChange{Enabled: &enabled}
	if len(engine.Modes) > 0 && in.Get("sslMode") != nil {
		mode := in.Text("sslMode")
		change.Mode = &mode
	}
	if err := workload.SaveSSL(p.unit, p.workload.ID, change); err != nil {
		return "", databaseSSLValidation(err)
	}
	if err := p.reload(); err != nil {
		return "", err
	}
	return "SSL configuration updated. Redeploy the database to apply changes.", nil
}, nil)

// SaveDatabaseSSLHostNames is ClusterDatabaseGeneralSection::saveSslHostNames().
var SaveDatabaseSSLHostNames = databaseSaved(func(p *page) (string, error) {
	if err := p.needDatabase(); err != nil {
		return "", err
	}
	input, err := rawTexts(p.Context, "sslHostNames")
	if err != nil {
		return "", err
	}
	names := input["sslHostNames"]
	if err := workload.SaveSSL(p.unit, p.workload.ID, workload.SSLChange{HostNames: &names}); err != nil {
		return "", databaseSSLValidation(err)
	}
	if err := p.reload(); err != nil {
		return "", err
	}
	return "SSL configuration updated. Redeploy the database to apply changes.", nil
}, func(p *page) (inertia.Props, error) {
	return inertia.P("sslHostNames", strings.Join(workload.SSLHostNames(p.workload), ", ")), nil
})

// RegenerateDatabaseSSL is ClusterDatabaseGeneralSection::regenerateSsl().
var RegenerateDatabaseSSL = databaseSaved(func(p *page) (string, error) {
	if err := p.needDatabase(); err != nil {
		return "", err
	}
	if err := workload.RegenerateCertificate(p.unit, p.workload.ID); err != nil {
		return "", err
	}
	if err := p.reload(); err != nil {
		return "", err
	}
	return "SSL certificates regenerated. Redeploy the database to apply changes.", nil
}, nil)

// RegenerateDatabaseCA is ClusterDatabaseGeneralSection::regenerateCa().
var RegenerateDatabaseCA = databaseSaved(func(p *page) (string, error) {
	if err := p.needDatabase(); err != nil {
		return "", err
	}
	cluster, _, err := p.cluster()
	if err != nil {
		return "", err
	}
	if cluster == nil {
		return "", webauth.NotFound
	}
	if team := p.User.TeamByID(cluster.TeamID); team == nil || !team.Admin() {
		return "", webauth.Forbidden
	}
	count, err := workload.RegenerateAuthority(p.unit, cluster.ID)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("The CA certificate of the cluster is new, and %d database certificates of the cluster are new. Redeploy each database with SSL to apply the change.", count), nil
}, nil)

// SaveDatabaseConfig is ClusterDatabaseGeneralSection::saveConfig().
var SaveDatabaseConfig = databaseSaved(func(p *page) (string, error) {
	if err := p.needDatabase(); err != nil {
		return "", err
	}
	if err := p.need(clusternode.ReadSensitive); err != nil {
		return "", err
	}
	input, err := rawTexts(p.Context, "databaseConfig")
	if err != nil {
		return "", err
	}
	if err := workload.SaveDatabaseConfig(p.unit, p.workload.ID, input["databaseConfig"]); err != nil {
		return "", firstErrorField(err, "databaseConfig")
	}
	if err := p.reload(); err != nil {
		return "", err
	}
	return "Configuration saved. Redeploy the database to apply it.", nil
}, func(p *page) (inertia.Props, error) {
	config, err := workload.DatabaseConfig(p.unit, p.workload)
	return inertia.P("databaseConfig", config), err
})

// AddDatabaseInitScript is ClusterDatabaseGeneralSection::addInitScript().
var AddDatabaseInitScript = databaseSaved(func(p *page) (string, error) {
	if err := p.needDatabase(); err != nil {
		return "", err
	}
	if err := p.need(clusternode.ReadSensitive); err != nil {
		return "", err
	}
	input, err := rawTexts(p.Context, "newScriptFilename", "newScriptContent")
	if err != nil {
		return "", err
	}
	script := workload.InitScript{Filename: strings.TrimSpace(input["newScriptFilename"]), Content: input["newScriptContent"]}
	err = workload.ChangeInitScripts(p.unit, p.workload.ID, func(stored []workload.InitScript) ([]workload.InitScript, error) {
		return append(stored, script), nil
	})
	if err != nil {
		return "", firstErrorField(err, "newScriptFilename")
	}
	if err := p.reload(); err != nil {
		return "", err
	}
	return "Init script added. It runs when PostgreSQL creates a new data directory.", nil
}, nil)

// SaveDatabaseInitScript is ClusterDatabaseGeneralSection::saveInitScript().
var SaveDatabaseInitScript = databaseSaved(func(p *page) (string, error) {
	if err := p.needDatabase(); err != nil {
		return "", err
	}
	if err := p.need(clusternode.ReadSensitive); err != nil {
		return "", err
	}
	input, err := rawTexts(p.Context, "key", "filename", "content")
	if err != nil {
		return "", err
	}
	key := input["key"]
	script := workload.InitScript{Filename: strings.TrimSpace(input["filename"]), Content: input["content"]}
	err = workload.ChangeInitScripts(p.unit, p.workload.ID, func(stored []workload.InitScript) ([]workload.InitScript, error) {
		found := false
		out := make([]workload.InitScript, len(stored))
		for i, saved := range stored {
			if fmt.Sprintf("%x", md5.Sum([]byte(saved.Filename))) == key {
				found = true
				out[i] = script
			} else {
				out[i] = saved
			}
		}
		if !found {
			return nil, &workload.Refusal{Message: "This init script does not exist anymore. Reload the page."}
		}
		return out, nil
	})
	if err != nil {
		return "", firstErrorField(err, "initScripts."+key+".filename")
	}
	if err := p.reload(); err != nil {
		return "", err
	}
	return "Init script saved.", nil
}, nil)

// DeleteDatabaseInitScript is ClusterDatabaseGeneralSection::deleteInitScript().
var DeleteDatabaseInitScript = databaseSaved(func(p *page) (string, error) {
	if err := p.needDatabase(); err != nil {
		return "", err
	}
	input, err := rawTexts(p.Context, "key")
	if err != nil {
		return "", err
	}
	key := input["key"]
	err = workload.ChangeInitScripts(p.unit, p.workload.ID, func(stored []workload.InitScript) ([]workload.InitScript, error) {
		out := []workload.InitScript{}
		for _, saved := range stored {
			if fmt.Sprintf("%x", md5.Sum([]byte(saved.Filename))) != key {
				out = append(out, saved)
			}
		}
		return out, nil
	})
	if invalid, ok := errors.AsType[*workload.Invalid](err); ok {
		return "", &workload.Refusal{Message: invalid.Errors.First()}
	}
	if err != nil {
		return "", err
	}
	if err := p.reload(); err != nil {
		return "", err
	}
	return "Init script removed.", nil
}, nil)
