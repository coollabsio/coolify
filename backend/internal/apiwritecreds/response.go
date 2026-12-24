// Package apiwritecreds ports the write actions of the credentials of a team:
// Git sources, SSH keys, S3 storages, integration tokens and OIDC logins.
package apiwritecreds

import (
	"slices"

	"app/internal/apiwrite"
)

// serialize is serializeApiResponse() for a record without the hidden fields.
func serialize(rec *apiwrite.Record, hidden ...string) *apiwrite.Map {
	fields := rec.Fields()
	slices.Sort(fields)
	first := []string{}
	for _, field := range []string{"id", "uuid", "description", "name"} {
		if field == "id" && rec.Raw(field) != nil || apiwrite.Bool(rec.Raw(field)) {
			first = append(first, field)
		}
	}
	last := []string{"created_at", "updated_at"}
	out := apiwrite.M()
	for _, field := range slices.Concat(first, fields, last) {
		if rec.Has(field) && !out.Has(field) && !slices.Contains(hidden, field) && (!slices.Contains(last, field) || rec.Raw(field) == nil) {
			out.Set(field, rec.Get(field))
		}
	}
	for _, field := range last {
		if rec.Has(field) {
			out.Set(field, rec.Get(field))
		}
	}
	return out
}

// toArray is $model->toArray(): the columns in their order without the hidden ones.
func toArray(rec *apiwrite.Record) *apiwrite.Map {
	out := apiwrite.M()
	for _, field := range rec.Fields() {
		if !slices.Contains(rec.Model.Hidden, field) {
			out.Set(field, rec.Get(field))
		}
	}
	return out
}

// only is $request->only($fields), in the order of the list.
func only(in apiwrite.Input, fields []string) apiwrite.Input {
	out := apiwrite.M()
	for _, field := range fields {
		if in.Has(field) {
			out.Set(field, in.Get(field))
		}
	}
	return apiwrite.Input{Map: out}
}

// inputOr is $request->input($key, $fallback): the fallback is only for a missing key.
func inputOr(in apiwrite.Input, key string, fallback any) any {
	if in.Has(key) {
		return in.Get(key)
	}
	return fallback
}

// authorizeSystem is canAccessSystemResources().
func authorizeSystem(c *apiwrite.Call) error {
	allowed, err := c.IsInstanceAdmin()
	if err == nil && !allowed {
		err = apiwrite.Denied("")
	}
	return err
}

// findSource loads a GitHub or GitLab source of the token team by the id in the route.
func findSource(c *apiwrite.Call, kind, param, label string) (*apiwrite.Record, error) {
	source, err := c.Load(kind, "id=$1 AND team_id=$2", c.Param(param), c.P.TeamID)
	if err == nil && source == nil {
		err = apiwrite.NotFound(label)
	}
	return source, err
}

// authorizeSource is the update and delete policy of a Git source.
func authorizeSource(c *apiwrite.Call, source *apiwrite.Record) error {
	if apiwrite.Bool(source.Raw("is_system_wide")) {
		return authorizeSystem(c)
	}
	return c.AuthorizeAdmin("")
}

func validationError(errs *apiwrite.Errors) error {
	return apiwrite.Fail(422, apiwrite.M("message", "Validation error", "errors", errs))
}

func without(fields []string, secrets ...string) []string {
	return slices.DeleteFunc(slices.Clone(fields), func(field string) bool { return slices.Contains(secrets, field) })
}
