package proxy

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/serverstate"
)

// Acme is the certificate store of Traefik, acme.json.
type Acme struct{ data *apiwrite.Map }

// Certificate is one certificate of the store. The ID changes when Traefik renews it.
type Certificate struct {
	ID, Resolver, Domain string
	SANs                 []string
	Store                any // A text, or nil.
	encoded              any
}

const errInvalidAcme = Refusal("The Traefik ACME file contains invalid JSON.")

// ParseAcme reads the JSON text of a certificate store.
func ParseAcme(contents string) (*Acme, error) {
	value, err := apiwrite.Decode([]byte(contents))
	if err != nil {
		return nil, errInvalidAcme
	}
	switch data := value.(type) {
	case *apiwrite.Map:
		return &Acme{data}, nil
	case []any: // A list has no named resolvers.
		return &Acme{apiwrite.M()}, nil
	}
	return nil, errInvalidAcme
}

func certificateID(resolver string, certificate any) (string, error) {
	raw, err := apiwrite.Encode(certificate)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256([]byte(resolver + "\x00" + strings.ReplaceAll(string(raw), `\/`, "/")))
	return hex.EncodeToString(hash[:]), nil
}

func (a *Acme) stored(resolver string) ([]any, bool) {
	data, _ := a.data.Get(resolver).(*apiwrite.Map)
	list, found := data.Get("Certificates").([]any)
	return list, found
}

// Certificates gives the certificates with a domain.
func (a *Acme) Certificates() ([]Certificate, error) {
	var out []Certificate
	for _, resolver := range a.data.Keys() {
		stored, _ := a.stored(resolver)
		for _, item := range stored {
			certificate, _ := item.(*apiwrite.Map)
			domain, _ := certificate.Get("domain").(*apiwrite.Map)
			if name, _ := domain.Get("main").(string); name != "" {
				id, err := certificateID(resolver, certificate)
				if err != nil {
					return nil, err
				}
				sans := []string{}
				for _, san := range members(domain.Get("sans")) {
					if san, _ := san.(string); san != "" {
						sans = append(sans, san)
					}
				}
				found := Certificate{ID: id, Resolver: resolver, Domain: name, SANs: sans, encoded: certificate.Get("certificate")}
				if text, isText := certificate.Get("Store").(string); isText {
					found.Store = text
				}
				out = append(out, found)
			}
		}
	}
	return out, nil
}

func members(value any) []any {
	switch value := value.(type) {
	case []any:
		return value
	case *apiwrite.Map:
		var list []any
		for _, key := range value.Keys() {
			list = append(list, value.Get(key))
		}
		return list
	}
	return nil
}

// Without gives the store without the certificates. All of them must be in it.
func (a *Acme) Without(ids ...string) (string, error) {
	pending := map[string]bool{}
	for _, id := range ids {
		pending[id] = true
	}
	for _, resolver := range a.data.Keys() {
		stored, ok := a.stored(resolver)
		if !ok {
			continue
		}
		remaining := []any{}
		for _, item := range stored {
			if certificate, isMap := item.(*apiwrite.Map); isMap && len(pending) > 0 {
				current, err := certificateID(resolver, certificate)
				if err != nil {
					return "", err
				}
				if pending[current] {
					delete(pending, current)
					continue
				}
			}
			remaining = append(remaining, item)
		}
		a.data.Get(resolver).(*apiwrite.Map).Set("Certificates", remaining)
	}
	if len(ids) == 0 || len(pending) > 0 {
		return "", Refusal("The selected certificate could not be found.")
	}
	return a.text()
}

// WithFrom gives the store with one certificate of backup added.
func (a *Acme) WithFrom(backup *Acme, id string) (string, error) {
	for _, resolver := range backup.data.Keys() {
		data, isMap := backup.data.Get(resolver).(*apiwrite.Map)
		if !isMap || !data.Has("Certificates") {
			continue
		}
		stored, isList := backup.stored(resolver)
		if !isList {
			// PHP stops here too, for a resolver without certificates, which has null.
			return "", fmt.Errorf("the certificates of the resolver %s are not a list", resolver)
		}
		for _, certificate := range stored {
			current, err := certificateID(resolver, certificate)
			if err != nil {
				return "", err
			}
			if current != id {
				continue
			}
			target, _ := a.data.Get(resolver).(*apiwrite.Map)
			if target == nil {
				target = apiwrite.M()
				a.data.Set(resolver, target)
			}
			existing, _ := target.Get("Certificates").([]any)
			target.Set("Certificates", append(existing, certificate))
		}
	}
	return a.text()
}

func (a *Acme) text() (string, error) {
	raw, err := apiwrite.Encode(a.data)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, raw, "", "    "); err != nil {
		return "", err
	}
	return strings.ReplaceAll(out.String(), `\/`, "/") + "\n", nil
}

const (
	maxAcmeSize  = 10 * 1024 * 1024
	acmeTooLarge = "__COOLIFY_ACME_FILE_TOO_LARGE__"
)

func (f Files) acmeDirectory() string { return strings.TrimRight(Path(f.Server.ProxyType()), "/") }

// AcmeContents is GetTraefikCertificates::contents(). It gives false for a missing or unreadable file.
func (f Files) AcmeContents(ctx context.Context) (string, bool, error) {
	path := remote.Quote(f.acmeDirectory() + "/acme.json")
	script := fmt.Sprintf(`if [ ! -f %[1]s ]; then exit 0; elif [ "$(wc -c < %[1]s)" -gt %[2]d ]; then echo '%[3]s'; else head -c %[4]d %[1]s | base64 | tr -d '\n'; fi`,
		path, maxAcmeSize, acmeTooLarge, maxAcmeSize+1)
	output, err := f.Env.Remote.Run(ctx, f.Server.Server, []string{"sh -c " + remote.Quote(script)}, remote.Opts{IgnoreErrors: true})
	if err != nil {
		return "", false, err
	}
	switch text := phpvalue.Trim(output.Text); text {
	case "":
		return "", false, nil
	case acmeTooLarge:
		return "", false, Refusal("The Traefik ACME file exceeds the 10 MiB size limit.")
	default:
		contents, err := base64.StdEncoding.DecodeString(text)
		if err != nil || len(contents) > maxAcmeSize {
			return "", false, Refusal("The Traefik ACME file could not be read safely.")
		}
		return string(contents), true, nil
	}
}

func randomHex(size int) string {
	raw := make([]byte, size)
	rand.Read(raw)
	return hex.EncodeToString(raw)
}

// SaveAcme is SaveTraefikAcmeFile: it replaces the file and keeps a copy of the old one. A certificate store can
// exceed the size limit of a shell argument, so scp writes it. basedOn is the file that contents was made from, or ""
// without one. Traefik can store a certificate at any time, so a file that changed after it was read stays.
func (f Files) SaveAcme(ctx context.Context, contents, basedOn string) error {
	q := remote.Quote
	directory, suffix := f.acmeDirectory(), randomHex(8)
	path := directory + "/acme.json"
	temporary, uploaded := path+".coolify-"+suffix, "/tmp/coolify-acme-"+suffix+".json"

	local, err := os.CreateTemp("", "coolify-acme-*") // Mode 0600, which scp keeps.
	if err != nil {
		return err
	}
	defer os.Remove(local.Name())
	_, err = local.WriteString(contents)
	if err := errors.Join(err, local.Close()); err != nil {
		return err
	}
	if _, err := f.Env.Remote.Upload(ctx, f.Server.Server, local.Name(), uploaded, remote.Opts{}); err != nil {
		return err
	}

	backup, copied := f.backupScript()
	steps := []string{
		"set -e",
		"trap " + q("rm -f -- "+q(uploaded)+" "+q(temporary)+" "+q(copied)) + " EXIT",
		"umask 077",
		"cat -- " + q(uploaded) + " > " + q(temporary),
		"chmod 600 " + q(temporary),
	}
	if basedOn != "" {
		steps = append(steps, fmt.Sprintf(`if [ "$(sha256sum < %s | cut -c1-64)" != %x ]; then echo %s >&2; exit 1; fi`,
			q(path), sha256.Sum256([]byte(basedOn)), q("Traefik changed acme.json in the meantime. Try again.")))
	}
	steps = append(steps, backup, "mv -- "+q(temporary)+" "+q(path), f.pruneScript())
	return f.run(ctx, "sh -c "+q(strings.Join(steps, "; ")))
}

// RestartLock is the lock of RestartProxyJob, for a restart inside another job.
func RestartLock(server *serverstate.Server) string {
	return `laravel-queue-overlap:App\Jobs\RestartProxyJob:restart-proxy-` + server.UUID
}
