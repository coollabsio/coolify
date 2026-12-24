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
type Certificate struct{ ID, Domain string }

var errInvalidAcme = errors.New("The Traefik ACME file contains invalid JSON.")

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
				out = append(out, Certificate{id, name})
			}
		}
	}
	return out, nil
}

// Without gives the store without one certificate.
func (a *Acme) Without(id string) (string, error) {
	found := false
	for _, resolver := range a.data.Keys() {
		stored, ok := a.stored(resolver)
		if !ok {
			continue
		}
		remaining := []any{}
		for _, item := range stored {
			if certificate, isMap := item.(*apiwrite.Map); isMap && !found {
				current, err := certificateID(resolver, certificate)
				if err != nil {
					return "", err
				}
				if current == id {
					found = true
					continue
				}
			}
			remaining = append(remaining, item)
		}
		a.data.Get(resolver).(*apiwrite.Map).Set("Certificates", remaining)
	}
	if !found {
		return "", errors.New("The selected certificate could not be found.")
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
	acmeBackups  = 10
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
		return "", false, errors.New("The Traefik ACME file exceeds the 10 MiB size limit.")
	default:
		contents, err := base64.StdEncoding.DecodeString(text)
		if err != nil || len(contents) > maxAcmeSize {
			return "", false, errors.New("The Traefik ACME file could not be read safely.")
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
// exceed the size limit of a shell argument, so scp writes it.
func (f Files) SaveAcme(ctx context.Context, contents string) error {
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

	backup := randomHex(4)
	copied := directory + "/.acme.json.backup-" + backup + ".tmp"
	kept := path + ".backup-" + f.Env.Now().UTC().Format("20060102T150405Z") + "-" + backup
	script := strings.Join([]string{
		"set -e",
		"trap " + q("rm -f -- "+q(uploaded)+" "+q(temporary)+" "+q(copied)) + " EXIT",
		"umask 077",
		"cat -- " + q(uploaded) + " > " + q(temporary),
		"chmod 600 " + q(temporary),
		"if [ -f " + q(path) + " ]; then cp -- " + q(path) + " " + q(copied) + "; chmod 600 " + q(copied) + "; mv -- " + q(copied) + " " + q(kept) + "; fi",
		"mv -- " + q(temporary) + " " + q(path),
		fmt.Sprintf(`ls -1 -- %s | grep -E %s | sort -r | tail -n +%d | while IFS= read -r name; do rm -f -- %s/"$name"; done`,
			q(directory), q(`^acme\.json\.backup-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}$`), acmeBackups+1, q(directory)),
	}, "; ")
	return f.run(ctx, "sh -c "+q(script))
}

// RestartLock is the lock of RestartProxyJob, for a restart inside another job.
func RestartLock(server *serverstate.Server) string {
	return `laravel-queue-overlap:App\Jobs\RestartProxyJob:restart-proxy-` + server.UUID
}
