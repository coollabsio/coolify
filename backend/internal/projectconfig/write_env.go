package projectconfig

import (
	"fmt"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/envvars"
	"app/models"
)

var flags = []string{"buildtime", "runtime", "literal", "multiline"}

// variables writes the environment variables of one resource.
type variables struct {
	*writer
	owner *envvars.Owner
}

func (w *writer) env(resource *apiwrite.Record, desired any) error {
	owner, err := envvars.OwnerOf(w.Unit, resource)
	if err != nil {
		return err
	}
	v := &variables{w, owner}
	rows, err := owner.List(false)
	if err != nil {
		return err
	}
	previews := resource.Model.Type == "application"
	if previews {
		more, err := owner.List(true)
		if err != nil {
			return err
		}
		rows = append(rows, more...)
	}
	production := map[string]*models.EnvironmentVariable{}
	for _, row := range rows {
		if !row.IsPreview && production[row.Key] == nil {
			production[row.Key] = row
		}
	}
	for i, e := range entries(desired) {
		order := int64(i + 1)
		wasEmpty := false
		if stored := production[e.key]; previews && stored != nil {
			value, err := envvars.Value(v.Unit, stored)
			if err != nil {
				return err
			}
			wasEmpty = value == nil || !apiwrite.Filled(*value)
		}
		row, err := v.write(e.key, e.value, production[e.key], false, order)
		if err != nil {
			return err
		}
		if !previews {
			continue
		}
		preview, err := owner.Find(e.key, true)
		if err != nil {
			return err
		}
		if own := get(e.value, "preview"); own != nil {
			_, err = v.write(e.key, own, preview, true, order)
		} else {
			err = v.follow(row, preview, wasEmpty)
		}
		if err != nil {
			return err
		}
	}
	for _, variable := range rows {
		// The file cannot express a variable that only previews have, so it stays.
		if has(desired, variable.Key) || variable.IsPreview && production[variable.Key] == nil {
			continue
		}
		generated, err := owner.IsGenerated(variable.Key)
		if err != nil {
			return err
		}
		row, err := owner.Edit(variable)
		if err != nil {
			return err
		}
		if !generated {
			err = w.DeleteWithoutAudit(row)
		} else if meta := row.Get("config_meta"); isArray(meta) && !isEmpty(meta) {
			if err = row.Set("config_meta", nil); err == nil {
				err = w.SaveWithoutAudit(row)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// record is the stored variable, or a new one.
func (v *variables) record(stored *models.EnvironmentVariable, name string, preview bool) (*apiwrite.Record, error) {
	if stored == nil {
		return v.owner.New(apiwrite.M("key", name, "is_preview", preview))
	}
	return v.owner.Edit(stored)
}

func (v *variables) write(name string, entry any, stored *models.EnvironmentVariable, preview bool, order int64) (*apiwrite.Record, error) {
	row, err := v.record(stored, name, preview)
	if err != nil {
		return nil, err
	}
	created := !row.Exists
	if err := v.value(entry, row); err != nil {
		return nil, err
	}
	for _, flag := range flags {
		if err := row.Set("is_"+flag, or(get(entry, flag), flagDefaults[flag])); err != nil {
			return nil, err
		}
	}
	if err := row.Fill(apiwrite.M("compose_services", get(entry, "containers"), "order", order)); err != nil {
		return nil, err
	}
	replacesCopy := false
	if created && !preview && v.owner.Model.Type == "application" {
		copy, err := v.owner.Find(name, true)
		if err != nil {
			return nil, err
		}
		replacesCopy = copy == nil
	}
	if err := v.SaveWithoutAudit(row); err != nil {
		return nil, err
	}
	if !replacesCopy {
		return row, nil
	}
	// The hook of a new variable made a preview copy, which the file describes itself.
	copies, err := models.List[models.EnvironmentVariable](v.Ctx, "id", "resourceable_type=$1 AND resourceable_id=$2 AND key=$3 AND is_preview AND id<>$4", v.owner.Model.Class, v.owner.ID(), name, row.ID())
	if err != nil {
		return nil, err
	}
	for _, copy := range copies {
		rec, err := v.owner.Edit(copy)
		if err != nil {
			return nil, err
		}
		if err := v.DeleteWithoutAudit(rec); err != nil {
			return nil, err
		}
	}
	return row, nil
}

// value sets the value of the row and how the file wrote it.
func (v *variables) value(entry any, row *apiwrite.Record) error {
	stored := row.Get("config_meta")
	var value any
	var meta *apiwrite.Map
	changed := true
	switch kind := get(entry, "generate"); {
	case has(entry, "value"):
		value, meta = get(entry, "value"), apiwrite.M("form", "value")
	case get(entry, "required") != nil:
		value, meta, changed = "", apiwrite.M("form", "required"), !row.Exists
	case kind != nil:
		length := get(entry, "length")
		if standard, ok := generatedLength[apiwrite.String(kind)]; ok && length == nil {
			length = standard
		}
		rotation := apiwrite.Int(or(get(entry, "rotation"), int64(0)))
		meta = apiwrite.M("form", "generate", "generate", kind)
		if length != nil {
			meta.Set("length", length)
		}
		meta.Set("rotation", rotation)
		if row.Exists && get(stored, "form") == "generate" && get(stored, "generate") == kind && get(stored, "length") == length &&
			rotation <= apiwrite.Int(or(get(stored, "rotation"), int64(0))) {
			current, err := envvars.RecordValue(v.Unit, row)
			if err != nil {
				return err
			}
			changed = current == nil || !apiwrite.Filled(*current)
		}
		if changed {
			value = generate(apiwrite.String(kind), length)
		}
	default:
		ref := apiwrite.String(get(entry, "ref"))
		meta = apiwrite.M("form", "ref", "ref", ref)
		value = "{{" + ref + "}}"
		if strings.HasPrefix(ref, "resource.") {
			resolved, ok := v.refs[ref]
			if !ok {
				return fmt.Errorf("The reference %s has no value.", ref)
			}
			value = resolved
		}
	}
	if changed {
		if err := row.Set("value", value); err != nil {
			return err
		}
	}
	return row.Set("config_meta", meta)
}

// follow is copyToPreview(): the preview of a variable without its own entry follows production. A value that is not a copy
// of production stays. An empty value is such a value too, unless production was also empty before this write.
func (v *variables) follow(production *apiwrite.Record, stored *models.EnvironmentVariable, productionWasEmpty bool) error {
	isCopy, required := stored != nil && stored.IsProductionValueCopy, get(production.Get("config_meta"), "form") == "required"
	copies := isCopy
	if !copies {
		settings, err := models.List[models.ApplicationSetting](v.Ctx, "id", "application_id=$1", v.owner.ID())
		if err != nil {
			return err
		}
		copies = len(settings) == 0 || settings[0].UseProductionValuesInPreviews
	}
	keeps := false
	if stored != nil {
		value, err := envvars.Value(v.Unit, stored)
		if err != nil {
			return err
		}
		// Meta without "follows" is a preview entry that the file had and now removes.
		meta := stored.ConfigMeta.Decode()
		own := !isCopy && (meta == nil || isEmpty(meta) || get(meta, "follows") == true)
		keeps = (required || own) && (value != nil && apiwrite.Filled(*value) || copies && !productionWasEmpty)
	}
	value, err := envvars.RecordValue(v.Unit, production)
	if err != nil {
		return err
	}
	preview, err := v.record(stored, production.Text("key"), true)
	if err != nil {
		return err
	}
	if !keeps {
		next := any("")
		if copies {
			if next = nil; value != nil {
				next = *value
			}
		}
		if err := preview.Set("value", next); err != nil {
			return err
		}
	}
	meta := asMap(production.Get("config_meta"))
	if !meta.Has("follows") {
		meta.Set("follows", true)
	}
	if keeps && !required {
		// The plan then shows a value that the file does not describe.
		meta = apiwrite.M("form", "required")
	}
	attributes := apiwrite.M("config_meta", meta, "compose_services", production.Get("compose_services"), "order", production.Raw("order"))
	for _, flag := range flags {
		attributes.Set("is_"+flag, production.Get("is_"+flag))
	}
	if err := preview.Fill(attributes); err != nil {
		return err
	}
	if err := v.SaveWithoutAudit(preview); err != nil || keeps {
		return err
	}
	// The hook of the save clears the flag when the value of a preview changes.
	_, err = v.Tx.ExecContext(v.Ctx, "UPDATE environment_variables SET is_production_value_copy=$1, updated_at=$2 WHERE id=$3",
		copies && value != nil && apiwrite.Filled(*value), v.Now().UTC().Format(time.DateTime), preview.ID())
	return err
}

// forgetFile removes how the file wrote the variables of a resource, because the resource does not follow the file.
func (w *writer) forgetFile(resource *apiwrite.Record) error {
	rows, err := models.List[models.EnvironmentVariable](w.Ctx, "id", "resourceable_type=$1 AND resourceable_id=$2 AND config_meta IS NOT NULL", resource.Model.Class, resource.ID())
	if err != nil {
		return err
	}
	for _, row := range rows {
		required := row.IsRequired || get(row.ConfigMeta.Decode(), "form") == "required"
		if err := models.UpdateQuietly(w.Ctx, row, apiwrite.M("is_required", required, "config_meta", nil)); err != nil {
			return err
		}
	}
	return nil
}
