package envvars

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/config"
	"app/internal/phpvalue"
	"app/internal/sqltext"
	"app/models"
)

// ErrExists is the UniqueConstraintViolationException of a second variable with the same key.
var ErrExists = errors.New("the environment variable already exists")

// CopyToPreview sets $variable->copyValueToPreview: false leaves the preview copy empty.
func CopyToPreview(variable *apiwrite.Record, copy bool) {
	if variable.Extra == nil {
		variable.Extra = map[string]any{}
	}
	variable.Extra["copy to preview"] = copy
}

// The two functions below change domains of Compose services. The package that stores Compose
// services sets them. Without them, a write that needs one fails.
var (
	// ApplyServiceEndpoint is $service->applications->each->applyServiceEndpointVariable().
	ApplyServiceEndpoint func(u *apiwrite.Unit, service *apiwrite.Record, key string, value *string) error
	// KeepLegacyRoutingPorts is $service->keepSavedLegacyRoutingPorts().
	KeepLegacyRoutingPorts func(u *apiwrite.Unit, service *apiwrite.Record) error
)

func contextWithApplying(ctx context.Context) context.Context {
	return context.WithValue(ctx, applyingKey{}, true)
}

func applying(u *apiwrite.Unit) bool { return u.Ctx.Value(applyingKey{}) != nil }

func init() {
	apiwrite.RegisterMutator(variables, "key", validKey)
	apiwrite.RegisterMutator(variables, "value", func(u *apiwrite.Unit, _ *apiwrite.Record, value any) (any, error) { return encrypt(u, value), nil })
	// PHP reads the attribute from the value, not from the column.
	apiwrite.RegisterAccessor(variables, "is_shared", func(u *apiwrite.Unit, variable *apiwrite.Record, _ any) (any, error) {
		value, err := RecordValue(u, variable)
		return isShared(value), err
	})
	apiwrite.RegisterHook(variables, "saving", saving)
	apiwrite.RegisterHook(variables, "creating", creating)
	apiwrite.RegisterHook(variables, "created", copyToPreview)
	apiwrite.RegisterHook(variables, "updated", updated)
	apiwrite.RegisterHook(variables, "deleting", func(u *apiwrite.Unit, rec *apiwrite.Record) error { return guard(u, rec, true) })
	apiwrite.RegisterHook(variables, "deleted", func(u *apiwrite.Unit, rec *apiwrite.Record) error { return forgetLocked(u, rec) })

	const shared = "shared_environment_variable"
	apiwrite.RegisterMutator(shared, "key", validKey)
	apiwrite.RegisterHook(shared, "saving", func(u *apiwrite.Unit, rec *apiwrite.Record) error {
		if err := keepLock(rec); err != nil {
			return err
		}
		if !isDirty(rec, "value") {
			return nil
		}
		value, err := sharedValue(u, rec)
		if err != nil {
			return err
		}
		return refuseNUL(value)
	})
	apiwrite.RegisterHook(shared, "updated", func(u *apiwrite.Unit, rec *apiwrite.Record) error {
		if lockChanged(rec) {
			return forgetScope(u, rec)
		}
		return nil
	})
	apiwrite.RegisterHook(shared, "deleted", func(u *apiwrite.Unit, rec *apiwrite.Record) error {
		if apiwrite.Bool(rec.Raw("is_shown_once")) {
			return forgetScope(u, rec)
		}
		return nil
	})
}

func validKey(_ *apiwrite.Unit, _ *apiwrite.Record, value any) (any, error) {
	key := phpvalue.StrTrim(apiwrite.String(value))
	if !apiwrite.PatternOf("ENVIRONMENT_VARIABLE_KEY_PATTERN").Match(key) {
		return nil, errors.New("The key must start with a letter or underscore and may only contain letters, numbers, underscores, and dots.")
	}
	return key, nil
}

func isDirty(rec *apiwrite.Record, field string) bool { return slices.Contains(rec.Dirty(), field) }

// keepLock keeps is_shown_once: a lock is permanent.
func keepLock(rec *apiwrite.Record) error {
	if rec.Exists && apiwrite.Bool(rec.Original("is_shown_once")) {
		return rec.Set("is_shown_once", true)
	}
	return nil
}

func refuseNUL(value *string) error {
	if strings.Contains(phpvalue.OrEmpty(value), "\x00") {
		return &apiwrite.ValidationError{Field: "value", Message: "The value cannot contain a NUL character."}
	}
	return nil
}

func lockChanged(rec *apiwrite.Record) bool {
	return apiwrite.Bool(rec.Raw("is_shown_once")) && slices.ContainsFunc([]string{"key", "value", "is_shown_once"}, func(field string) bool {
		return slices.Contains(rec.Changed, field)
	})
}

func saving(u *apiwrite.Unit, rec *apiwrite.Record) error {
	if err := guard(u, rec, false); err != nil {
		return err
	}
	if err := keepLock(rec); err != nil {
		return err
	}
	value, err := RecordValue(u, rec)
	if err != nil {
		return err
	}
	changes := apiwrite.M()
	if isDirty(rec, "value") {
		if value != nil && apiwrite.Bool(rec.Raw("preserve_compose_null")) {
			changes.Set("preserve_compose_null", false)
		}
		if err := refuseNUL(value); err != nil {
			return err
		}
		if strings.Contains(phpvalue.OrEmpty(value), "{{") {
			if err := authorizeValue(u, rec, *value); err != nil {
				return err
			}
		}
		if rec.Exists && apiwrite.Bool(rec.Raw("is_preview")) {
			changes.Set("is_production_value_copy", false)
		}
	}
	changes.Set("compose_services", composeServices(rec.Get("compose_services")))
	changes.Set("is_shared", isShared(value))
	return rec.Fill(changes)
}

func authorizeValue(u *apiwrite.Unit, rec *apiwrite.Record, value string) error {
	owner, err := Of(u, rec)
	if err != nil || owner == nil && u.Principal() == nil {
		return err
	}
	var stored *string
	if rec.Exists {
		if stored, err = decrypt(u, rec.OriginalRaw("value")); err != nil {
			return err
		}
	}
	if owner == nil {
		return errors.New("the environment variable has no resource")
	}
	return owner.AuthorizeReferences(phpvalue.OrEmpty(stored), value, "value", AllowWithoutUser)
}

func composeServices(value any) any {
	items, _ := value.([]any)
	names := []any{}
	for _, item := range items {
		if name := apiwrite.String(item); !apiwrite.Blank(item) && !slices.Contains(names, any(name)) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	return names
}

func creating(u *apiwrite.Unit, rec *apiwrite.Record) error {
	if rec.Raw("resourceable_type") != nil && rec.Raw("resourceable_id") != nil {
		class, id, preview, key := rec.Text("resourceable_type"), rec.Raw("resourceable_id"), apiwrite.Bool(rec.Raw("is_preview")), rec.Text("key")
		flag := 0
		if preview {
			flag = 1
		}
		// The table has no unique index. The next insert of this key waits for this transaction.
		if _, err := u.Tx.ExecContext(u.Ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", fmt.Sprintf("environment_variables:%s:%s:%d:%s", class, apiwrite.String(id), flag, key)); err != nil {
			return err
		}
		taken, err := models.Exists[models.EnvironmentVariable](u.Ctx, "resourceable_type=$1 AND resourceable_id=$2 AND is_preview=$3 AND key=$4", class, id, preview, key)
		if err != nil {
			return err
		}
		if taken {
			return ErrExists
		}
	}
	return rec.Set("version", config.Get().Version)
}

// copyToPreview adds the preview copy of a new production variable of an application.
func copyToPreview(u *apiwrite.Unit, rec *apiwrite.Record) error {
	if rec.Text("resourceable_type") != apiwrite.ModelOf("application").Class || apiwrite.Bool(rec.Raw("is_preview")) {
		return nil
	}
	owner, err := Of(u, rec)
	if err != nil || owner == nil {
		return err
	}
	key := rec.Text("key")
	if found, err := owner.Find(key, true); err != nil || found != nil {
		return err
	}
	// A Compose preview generates its own secrets when it is parsed for the first time.
	if owner.Text("build_pack") == "dockercompose" && compose.IsGeneratedMagic(key) {
		return nil
	}
	value, err := RecordValue(u, rec)
	if err != nil {
		return err
	}
	settings, err := owner.applicationSettings()
	if err != nil {
		return err
	}
	keepValue := (settings == nil || settings.UseProductionValuesInPreviews) && rec.Extra["copy to preview"] != false
	attributes := apiwrite.M("key", key, "value", "", "is_production_value_copy", keepValue && !php.Blank(phpvalue.OrEmpty(value)))
	if keepValue {
		attributes.Set("value", nil)
		if value != nil {
			attributes.Set("value", *value)
		}
	}
	for _, field := range []string{"is_multiline", "is_literal", "is_runtime", "is_buildtime", "is_required", "is_shown_once"} {
		attributes.Set(field, apiwrite.Bool(rec.Raw(field)))
	}
	attributes.Set("comment", rec.Get("comment"))
	attributes.Set("compose_services", rec.Get("compose_services"))
	attributes.Set("is_preview", true)
	preview, err := owner.New(attributes)
	if err != nil {
		return err
	}
	return u.SaveWithoutAudit(preview)
}

func updated(u *apiwrite.Unit, rec *apiwrite.Record) error {
	if rec.Text("resourceable_type") == apiwrite.ModelOf("service").Class && !apiwrite.Bool(rec.Raw("is_preview")) &&
		slices.Contains(rec.Changed, "value") && compose.IsEndpointVariable(rec.Text("key")) {
		if err := moveEndpoint(u, rec); err != nil {
			return err
		}
	}
	if lockChanged(rec) {
		return forgetLocked(u, rec)
	}
	return nil
}

func moveEndpoint(u *apiwrite.Unit, rec *apiwrite.Record) error {
	owner, err := Of(u, rec)
	if err != nil || owner == nil {
		return err
	}
	needed, err := models.Exists[models.ServiceApplication](u.Ctx, "service_id=$1 AND domain_endpoints IS NOT NULL", owner.ID())
	if err != nil || !needed {
		return err
	}
	if ApplyServiceEndpoint == nil {
		return errors.New("the domains of an endpoint variable are not ported")
	}
	value, err := RecordValue(u, rec)
	if err != nil {
		return err
	}
	return ApplyServiceEndpoint(u, owner.Record, rec.Text("key"), value)
}

// forgetLocked is forgetGeneratedComposeOfResource() of a locked variable.
func forgetLocked(u *apiwrite.Unit, rec *apiwrite.Record) error {
	if !apiwrite.Bool(rec.Raw("is_shown_once")) {
		return nil
	}
	switch rec.Text("resourceable_type") {
	case apiwrite.ModelOf("application").Class:
		return forgetApplications(u, "id=$2", rec.Raw("resourceable_id"))
	case apiwrite.ModelOf("service").Class:
		return ForgetGeneratedCompose(u, "id=$1", rec.Raw("resourceable_id"))
	}
	return nil
}

func forgetApplications(u *apiwrite.Unit, where sqltext.SQL, args ...any) error {
	_, err := u.Tx.ExecContext(u.Ctx, "UPDATE applications SET docker_compose=NULL,updated_at=$1 WHERE ("+where+") AND docker_compose IS NOT NULL AND deleted_at IS NULL",
		append([]any{u.Now().Format("2006-01-02 15:04:05")}, args...)...)
	return err
}

// ForgetGeneratedCompose is Service::forgetGeneratedCompose() for the services that match.
func ForgetGeneratedCompose(u *apiwrite.Unit, where sqltext.SQL, args ...any) error {
	services, err := u.List("service", "id", "("+where+") AND docker_compose IS NOT NULL", args...)
	if err != nil {
		return err
	}
	for _, service := range services {
		if php.Blank(service.Raw("service_type")) && !php.Blank(service.Raw("docker_compose")) {
			needed, err := models.Exists[models.ServiceApplication](u.Ctx, "service_id=$1 AND trim(fqdn)<>''", service.ID())
			if err != nil {
				return err
			}
			if needed && KeepLegacyRoutingPorts == nil {
				return errors.New("the routing ports of a generated Compose file are not ported")
			}
			if needed {
				if err := KeepLegacyRoutingPorts(u, service); err != nil {
					return err
				}
			}
		}
		if _, err := u.Tx.ExecContext(u.Ctx, "UPDATE services SET docker_compose=NULL,updated_at=$1 WHERE id=$2", u.Now().Format("2006-01-02 15:04:05"), service.ID()); err != nil {
			return err
		}
	}
	return nil
}

// forgetScope is forgetGeneratedComposeInScope() of a shared variable.
func forgetScope(u *apiwrite.Unit, rec *apiwrite.Record) error {
	const teamEnvironments = "environment_id IN (SELECT e.id FROM environments e JOIN projects p ON p.id=e.project_id WHERE p."
	switch rec.Text("type") {
	case "server":
		server := rec.Raw("server_id")
		err := forgetApplications(u, `destination_type='App\Models\StandaloneDocker' AND destination_id IN (SELECT id FROM standalone_dockers WHERE server_id=$2)
 OR destination_type='App\Models\SwarmDocker' AND destination_id IN (SELECT id FROM swarm_dockers WHERE server_id=$2)`, server)
		if err != nil {
			return err
		}
		return ForgetGeneratedCompose(u, "server_id=$1", server)
	case "team":
		return forgetIn(u, teamEnvironments+"team_id=", rec.Raw("team_id"))
	case "project":
		return forgetIn(u, teamEnvironments+"id=", rec.Raw("project_id"))
	case "environment":
		return forgetIn(u, "environment_id IN (", rec.Raw("environment_id"))
	}
	return nil
}

func forgetIn(u *apiwrite.Unit, where sqltext.SQL, id any) error {
	if err := forgetApplications(u, where+"$2)", id); err != nil {
		return err
	}
	return ForgetGeneratedCompose(u, where+"$1)", id)
}
