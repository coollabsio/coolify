package secretmanager

import (
	"errors"
	"maps"
	"strings"

	"app/internal/apiwrite"
	"app/internal/envvars"
	"app/models"
)

// Error is RemoteSecretException. It has no secret values, so the user can see it.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

// Resolver replaces the references of the variables of one resource. It asks
// each source once, also after an error.
type Resolver struct {
	unit        *apiwrite.Unit
	owner       *envvars.Owner
	settingsURL string
	secrets     map[string]string // By label. Nil before the first fetch.
	fetched     map[string]int64  // Original token ID by source.
	failed      map[string]error
	linked      *bool
}

// For makes the resolver of a resource. Keep it for the whole deployment.
func For(u *apiwrite.Unit, owner *envvars.Owner, settingsURL string) *Resolver {
	return &Resolver{unit: u, owner: owner, settingsURL: settingsURL, fetched: map[string]int64{}, failed: map[string]error{}}
}

// uses tells if a variable with this resolved value reads a secret. Without a
// source, a literal variable keeps the reference as text.
func (r *Resolver) uses(literal bool, value string) (bool, error) {
	if !HasReference(value) {
		return false, nil
	}
	if !literal || r.secrets != nil {
		return true, nil
	}
	if r.linked == nil {
		linked, err := models.Exists[models.SecretManagerLink](r.unit.Ctx, "resourceable_type=$1 AND resourceable_id=$2", r.owner.Model.Class, r.owner.ID())
		if err != nil {
			return false, err
		}
		r.linked = &linked
	}
	return *r.linked, nil
}

// Resolve puts the secrets into a value that has its shared variables already.
// secret tells that the value came from a source, so it needs Dotenv or
// ComposeFile. It commits before it asks a source. A missing secret is an *Error.
func (r *Resolver) Resolve(variable *models.EnvironmentVariable, value string) (resolved string, secret bool, err error) {
	return r.ResolveText(variable.Key, variable.IsLiteral, value)
}

// ResolveText is Resolve for a variable without a record.
func (r *Resolver) ResolveText(key string, literal bool, value string) (resolved string, secret bool, err error) {
	if secret, err = r.uses(literal, value); err != nil || !secret {
		return value, false, err
	}
	var missing []string
	for _, reference := range references(value) {
		if err := r.fetch(reference.source); err != nil {
			return "", true, err
		}
	}
	for _, reference := range references(value) {
		if _, ok := r.secrets[reference.label()]; !ok {
			missing = append(missing, reference.label())
		}
	}
	if missing != nil {
		return "", true, &Error{"Missing secret keys: " + strings.Join(missing, ", ") + " (referenced by " + key + ")."}
	}
	return substitute(value, r.secrets), true, nil
}

func (r *Resolver) fetch(name string) error {
	if id, done := r.fetched[name]; done {
		allowed, err := AllowsToken(r.unit, r.owner.Record, r.owner.Team, id)
		if err != nil {
			return err
		}
		if !allowed {
			return &Error{Revoked}
		}
		return nil
	}
	if err := r.failed[name]; err != nil {
		return err
	}
	source, err := Find(r.unit, r.owner.Record, r.owner.Team, name)
	if err != nil {
		return err
	}
	if source == nil {
		if name == Default {
			return &Error{"Environment variables reference remote secrets, but no secret manager source is configured."}
		}
		return &Error{`Environment variables reference the secret manager source "` + name + `", but this resource has no source with that name.`}
	}
	secrets, err := source.Fetch(r.settingsURL)
	if r.unit.Ctx.Err() != nil {
		return errors.Join(r.unit.Ctx.Err(), err)
	}
	if err != nil {
		if _, ok := errors.AsType[*Error](err); ok {
			r.failed[name] = err
			return err
		}
		from := ""
		if name != Default {
			from = ` of source "` + name + `"`
		}
		r.failed[name] = &Error{"Could not fetch remote secrets" + from + ": " + err.Error()}
		return r.failed[name]
	}
	if r.secrets == nil {
		r.secrets = map[string]string{}
	}
	for key, value := range secrets {
		r.secrets[Label(name, key)] = value
	}
	r.fetched[name] = source.Token.ID
	return nil
}

// Secrets gives the fetched values, which the logs must not show.
func (r *Resolver) Secrets() map[string]string { return maps.Clone(r.secrets) }
