package compose

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/phpvalue"
)

const (
	fixtures      = "../../../tests/Fixtures/parser"
	referenceCode = "abcdef0123456789abcdef0123456789abcdef01"
	testVersion   = "0.0.0-test"
)

var generatedSecret = regexp.MustCompile(`^SERVICE_(PASSWORD|BASE64|REALBASE64|HEX|USER|LOWERCASEUSER|SUPABASEANON|SUPABASESERVICE)`)

// serviceCase has the settings of serviceParserReferenceCases() in
// tests/Feature/ServiceParserReferenceTest.php.
type serviceCase struct {
	compose  string
	kind     string
	port     *int
	server   func(*Server)
	migrated []*Part
	deployed func(*testing.T, *Service)
	expected string
}

// TestServiceReference runs the three steps of the PHP test and compares the
// snapshots with the files that PHP wrote.
func TestServiceReference(t *testing.T) {
	reference := fixtures + "/service-reference.yaml"
	expected := func(name string) string { return fixtures + "/expected/" + name + ".yaml" }
	for _, c := range []serviceCase{
		{compose: reference, expected: expected("reference")},
		{compose: reference, expected: expected("reference-with-exact-traefik-labels"), server: func(s *Server) { s.ProxyType, s.ExactLabels = "TRAEFIK", true }},
		{compose: reference, expected: expected("reference-with-exact-caddy-labels"), server: func(s *Server) { s.ProxyType, s.ExactLabels, s.TrafficAnalytics = "CADDY", true, true }},
		{compose: reference, expected: expected("reference-with-application-settings"), server: withLogDrain, deployed: applyPartSettings},
		{compose: reference, expected: expected("reference-with-migrated-services"), migrated: []*Part{
			{Name: "db", UUID: "migrated-db", IsMigrated: true, ForceHTTPS: true, Gzip: true, StripPrefix: true, Redirect: ptr("both")},
			{Name: "sidecar", UUID: "migrated-sidecar", IsMigrated: true, IsDatabase: true, ForceHTTPS: true, Gzip: true, StripPrefix: true},
		}},
		{compose: fixtures + "/service-unsafe.yaml", expected: expected("unsafe-volume-path")},
		{compose: fixtures + "/service-unsafe-name.yaml", expected: expected("unsafe-service-name")},
		{compose: fixtures + "/service-volume-target-without-value.yaml", expected: expected("volume-target-without-value")},
		{compose: fixtures + "/service-invalid-yaml.yaml", expected: expected("invalid-yaml")},
	} {
		t.Run(strings.TrimSuffix(filepath.Base(c.expected), ".yaml"), func(t *testing.T) { testServiceCase(t, c) })
	}
}

// TestTemplateReference does the same for each template. PHP wrote the
// snapshots into the temporary copy that COOLIFY_COMPOSE_REFERENCE names.
func TestTemplateReference(t *testing.T) {
	root := os.Getenv("COOLIFY_COMPOSE_REFERENCE")
	if root == "" {
		t.Skip("COOLIFY_COMPOSE_REFERENCE is not set; run scripts/compare-laravel-go-compose")
	}
	snapshots, err := filepath.Glob(root + "/tests/Fixtures/parser/expected/templates/*.yaml")
	if err != nil || len(snapshots) == 0 {
		t.Fatalf("no snapshots in %s: %v", root, err)
	}
	var templates map[string]struct{ Port string }
	if err := json.Unmarshal([]byte(read(t, root+"/templates/service-templates-latest.json")), &templates); err != nil {
		t.Fatal(err)
	}
	equal := 0
	for _, snapshot := range snapshots {
		name := strings.TrimSuffix(filepath.Base(snapshot), ".yaml")
		source := root + "/templates/compose/" + name + ".yaml"
		if _, err := os.Stat(source); errors.Is(err, fs.ErrNotExist) {
			source = strings.TrimSuffix(source, ".yaml") + ".yml"
		}
		var port *int
		if value, err := strconv.Atoi(templates[name].Port); err == nil {
			port = &value
		}
		if t.Run(name, func(t *testing.T) {
			testServiceCase(t, serviceCase{compose: source, kind: name, port: port, expected: snapshot})
		}) {
			equal++
		}
	}
	fmt.Printf("Template snapshots: %d of %d equal.\n", equal, len(snapshots))
}

func testServiceCase(t *testing.T, c serviceCase) {
	service := &Service{Resource: newResource(t, "referenceservice00000001", c.compose), Type: c.kind, TemplatePort: c.port, Parts: c.migrated}
	if c.server != nil {
		c.server(service.Server)
	}
	snapshot := php.NewArray()
	step := func(label string, before func() error) bool {
		err := before()
		var document *php.Array
		if err == nil {
			document, err = ParseService(service)
		}
		if err != nil {
			snapshot.Set(label, php.Map("error", errorText(err)))
			return false
		}
		snapshot.Set(label, serviceSnapshot(service, document))
		return true
	}
	saveDomain := func(part *Part, domains string) error {
		if err := SetDomain(service, part, &domains); err != nil {
			return err
		}
		return UpdateCompose(service, part)
	}
	applications := func(withDomain bool) []*Part {
		parts := slices.DeleteFunc(sortedParts(service, false), func(part *Part) bool { return blank(part.FQDN) == withDomain })
		return parts
	}

	if step("1_deploy", func() error {
		if _, err := ParseService(service); err != nil {
			return err
		}
		if c.deployed != nil {
			c.deployed(t, service)
		}
		return nil
	}) {
		step("2_custom_domains", func() error {
			for _, part := range applications(true) {
				if err := saveDomain(part, customDomains(*part.FQDN)); err != nil {
					return err
				}
			}
			return nil
		})
		step("3_domain_on_applications_without_one", func() error {
			for _, part := range applications(false) {
				if err := saveDomain(part, "https://"+part.Name+"-extra.example.com"); err != nil {
					return err
				}
			}
			return nil
		})
	}

	replacements := map[string]string{}
	for _, part := range service.allParts() {
		replacements[part.UUID] = "<uuid:" + part.Name + ">"
	}
	checkSnapshot(t, c.expected, snapshot, service.Variables, replacements)
}

func applyPartSettings(t *testing.T, service *Service) {
	web, api, www, db := service.part("web", false), service.part("api", false), service.part("www", false), service.part("db", true)
	if web == nil || api == nil || www == nil || db == nil {
		t.Fatal("a part is missing")
	}
	web.Gzip, web.ForceHTTPS, web.LogDrain, web.Redirect = false, false, true, ptr("www")
	web.NoindexDomains = strings.Split(*web.FQDN, ",")
	api.StripPrefix = false
	www.Redirect = ptr("non-www")
	db.LogDrain = true
}

func TestApplicationReference(t *testing.T) {
	for name, change := range map[string]func(*Application){
		"application":                           func(*Application) {},
		"application-with-exact-traefik-labels": func(a *Application) { a.Server.ProxyType, a.Server.ExactLabels = "TRAEFIK", true },
		"application-with-exact-caddy-labels":   func(a *Application) { a.Server.ProxyType, a.Server.ExactLabels = "CADDY", true },
		"application-with-settings": func(a *Application) {
			withLogDrain(a.Server)
			a.EscapeLabels, a.Settings.Gzip, a.Settings.StripPrefix = false, false, false
			a.Settings.LogDrain, a.Settings.ConnectToDockerNetwork = true, true
		},
	} {
		t.Run(name, func(t *testing.T) { testApplicationCase(t, name, change) })
	}
}

func testApplicationCase(t *testing.T, name string, change func(*Application)) {
	application := &Application{
		Resource:           newResource(t, "referenceapplication0001", fixtures+"/application-reference.yaml"),
		BuildPack:          "dockercompose",
		GitBranch:          "main",
		PreviewURLTemplate: "{{pr_id}}.{{domain}}",
		Settings:           ApplicationSettings{ForceHTTPS: true, Gzip: true, StripPrefix: true, ProductionValuesInPreviews: true},
	}
	application.Variables = []*Variable{
		{ID: 1, Key: "MAP_EMPTY_FROM_DATABASE", Value: ptr("production-value"), IsRuntime: true, IsBuildtime: true},
		{ID: 2, Key: "MAP_EMPTY_FROM_DATABASE", Value: ptr("preview-value"), IsRuntime: true, IsBuildtime: true, IsPreview: true},
	}
	change(application)
	snapshot := php.NewArray()
	step := func(label string, options ApplicationParse) {
		options.Commit = referenceCode
		document, err := ParseApplication(application, options)
		if err != nil {
			snapshot.Set(label, php.Map("error", errorText(err)))
			return
		}
		snapshot.Set(label, applicationSnapshot(application, document))
	}

	step("1_deploy", ApplicationParse{})

	domains := php.NewArray()
	generated := decodeDomains(application.ComposeDomains)
	for _, service := range generated.Keys() {
		var domain any
		if value := getText(generated, text(service), "domain"); value != "" {
			domain = customDomains(value)
		}
		domains.Set(service, php.Map("domain", domain))
	}
	domains.Set("api.v2", php.Map("domain", "https://api-v2.example.com"))
	domains.Set("api", php.Map("domain", "https://www.api.example.com", "redirect", "non-www"))
	application.ComposeDomains = ptr(php.EncodeJSON(domains))
	step("2_custom_domains", ApplicationParse{})

	preview := &Preview{ID: 1, PullRequestID: 7}
	application.Previews = append(application.Previews, preview)
	if err := GeneratePreviewDomains(application, preview, PreviewDomains{}); err != nil {
		t.Fatal(err)
	}
	step("3_preview", ApplicationParse{PullRequest: 7, PreviewID: 1})

	application.Previews = append(application.Previews, &Preview{ID: 2, PullRequestID: 8})
	step("4_preview_without_generated_domains", ApplicationParse{PullRequest: 8, PreviewID: 2})

	checkSnapshot(t, fixtures+"/expected/"+name+".yaml", snapshot, application.Variables, map[string]string{})
}

func newResource(t *testing.T, uuid, compose string) Resource {
	return Resource{
		UUID: uuid, Name: "reference", ComposeRaw: read(t, compose), EscapeLabels: true, IncludeDefaults: true,
		Shared:  []SharedVariable{{Type: "environment", Key: "SHARED_KEY", Value: "shared-value"}},
		Project: "Reference Project", Environment: "production", Network: "coolify", Version: testVersion,
		Now:       time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		Generator: RandomGenerator{},
		Server:    &Server{IP: "10.0.0.1", FallbackDomain: "http://10.0.0.1.sslip.io", CertificateResolver: "letsencrypt"},
	}
}

func withLogDrain(server *Server) {
	server.LogDrain = php.Map("driver", "fluentd", "options", php.Map(
		"fluentd-address", "tcp://127.0.0.1:24224",
		"fluentd-async", "true",
		"fluentd-sub-second-precision", "true",
		"env", "COOLIFY_APP_NAME,COOLIFY_PROJECT_NAME,COOLIFY_SERVER_IP,COOLIFY_ENVIRONMENT_NAME",
		"labels", "coolify.projectName,coolify.environmentName,coolify.resourceName,coolify.serviceName",
	))
}

func read(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func sortedParts(service *Service, databases bool) []*Part {
	parts := service.parts(databases)
	slices.SortStableFunc(parts, func(a, b *Part) int { return strings.Compare(a.Name, b.Name) })
	return parts
}

// customDomains keeps the port and the path of each domain, so that services
// that share a host still do.
func customDomains(domains string) string {
	var result []string
	for domain := range strings.SplitSeq(domains, ",") {
		url, ok := php.ParseURL(strings.TrimSpace(domain))
		if !ok {
			result = append(result, "https://.example.com")
			continue
		}
		name := before(before(before(phpvalue.OrEmpty(url.Host), "-referenceservice00000001"), "-referenceapplication0001"), ".")
		port := ""
		if url.Port != nil {
			port = fmt.Sprintf(":%d", *url.Port)
		}
		result = append(result, "https://"+name+".example.com"+port+phpvalue.OrEmpty(url.Path))
	}
	return strings.Join(result, ",")
}

func serviceSnapshot(service *Service, document *php.Array) *php.Array {
	applications, databases := php.NewArray(), php.NewArray()
	for _, part := range sortedParts(service, false) {
		row := php.NewArray()
		setFilled(row, "fqdn", phpvalue.Nullable(part.FQDN))
		if port := RequiredPort(service, part); port != nil {
			row.Set("required_port", *port)
		}
		row.Set("exclude_from_status", part.ExcludeFromStatus)
		setFilled(row, "ports", phpvalue.Nullable(part.Ports))
		addStorages(row, &part.Storages)
		applications.Set(part.Name, row)
	}
	for _, part := range sortedParts(service, true) {
		row := php.Map("exclude_from_status", part.ExcludeFromStatus)
		addStorages(row, &part.Storages)
		databases.Set(part.Name, row)
	}
	return php.Map("applications", applications, "databases", databases,
		"environment_variables", variableSnapshot(service.variables(false)), "compose", document)
}

func applicationSnapshot(application *Application, document *php.Array) *php.Array {
	previews := php.NewArray()
	for _, preview := range slices.Backward(application.Previews) { // the relation sorts the newest first
		row := php.NewArray()
		setFilled(row, "fqdn", phpvalue.Nullable(preview.FQDN))
		if domains := decodeDomains(preview.ComposeDomains); domains.Len() > 0 {
			row.Set("docker_compose_domains", domains)
		}
		previews.Set(preview.PullRequestID, row)
	}
	return php.Map(
		"docker_compose_domains", decodeDomains(application.ComposeDomains),
		"previews", previews,
		"volumes", volumeSnapshot(application.Volumes),
		"files", fileSnapshot(application.Files),
		"environment_variables", variableSnapshot(application.variables(false)),
		"compose", document,
	)
}

func setFilled(row *php.Array, key string, value any) {
	if value != nil {
		row.Set(key, value)
	}
}

func addStorages(row *php.Array, storages *Storages) {
	if volumes := volumeSnapshot(storages.Volumes); volumes.Len() > 0 {
		row.Set("volumes", volumes)
	}
	if files := fileSnapshot(storages.Files); files.Len() > 0 {
		row.Set("files", files)
	}
}

func volumeSnapshot(volumes []*Volume) *php.Array {
	volumes = slices.Clone(volumes)
	slices.SortStableFunc(volumes, func(a, b *Volume) int { return strings.Compare(a.Name, b.Name) })
	list := php.NewArray()
	for _, volume := range volumes {
		list.Append(volume.Name + ":" + volume.MountPath)
	}
	return list
}

func fileSnapshot(files []*File) *php.Array {
	files = slices.Clone(files)
	slices.SortStableFunc(files, func(a, b *File) int { return strings.Compare(a.MountPath, b.MountPath) })
	list := php.NewArray()
	for _, file := range files {
		row := php.Map("fs_path", file.FsPath, "mount_path", file.MountPath, "is_directory", file.IsDirectory)
		setFilled(row, "content", phpvalue.Nullable(file.Content))
		list.Append(row)
	}
	return list
}

func variableSnapshot(variables []*Variable) *php.Array {
	slices.SortStableFunc(variables, func(a, b *Variable) int { return strings.Compare(a.Key, b.Key) })
	rows := php.NewArray()
	for _, variable := range variables {
		value := phpvalue.Nullable(variable.Value)
		if variable.IsRequired {
			value = php.Map("value", value, "required", true)
		}
		rows.Set(variable.Key, value)
	}
	return rows
}

// checkSnapshot replaces the values that differ on every run, as the PHP test does.
func checkSnapshot(t *testing.T, expected string, snapshot *php.Array, variables []*Variable, replacements map[string]string) {
	t.Helper()
	replacements[testVersion] = "<coolify-version>"
	for _, variable := range variables {
		if value := phpvalue.OrEmpty(variable.Value); !php.Blank(value) && generatedSecret.MatchString(variable.Key) {
			replacements[value] = fmt.Sprintf("<generated:%s:%d>", variable.Key, len(value))
		}
	}
	values := make([]string, 0, len(replacements))
	for value := range replacements {
		values = append(values, value)
	}
	slices.SortFunc(values, func(a, b string) int { return len(b) - len(a) })
	var pairs []string
	for _, value := range values {
		pairs = append(pairs, value, replacements[value])
	}
	replaceText(snapshot, strings.NewReplacer(pairs...))
	got := yaml.Dump(snapshot, yaml.Options{Inline: 12, Indent: 2, LiteralBlock: true})
	if want := read(t, expected); got != want {
		t.Error(firstLineDifference(got, want))
	}
}

func replaceText(values *php.Array, replacer *strings.Replacer) {
	for _, key := range values.Keys() {
		switch value := values.Get(key).(type) {
		case string:
			values.Set(key, replacer.Replace(value))
		case *php.Array:
			value = value.Clone()
			replaceText(value, replacer)
			values.Set(key, value)
		}
	}
}
