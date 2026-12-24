package projectconfig

import (
	"fmt"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/envvars"
)

const variableKind = "environment_variable"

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
	isPreview := func(row *apiwrite.Record) bool { return apiwrite.Bool(row.Raw("is_preview")) }
	production := map[string]*apiwrite.Record{}
	for _, row := range rows {
		if key := row.Text("key"); !isPreview(row) && production[key] == nil {
			production[key] = row
		}
	}
	for i, e := range entries(desired) {
		order := int64(i + 1)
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
			err = v.follow(row, preview)
		}
		if err != nil {
			return err
		}
	}
	for _, row := range rows {
		key := row.Text("key")
		// The file cannot express a variable that only previews have, so it stays.
		if has(desired, key) || isPreview(row) && production[key] == nil {
			continue
		}
		generated, err := owner.IsGenerated(key)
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

func (v *variables) write(name string, entry any, row *apiwrite.Record, preview bool, order int64) (*apiwrite.Record, error) {
	if row == nil {
		var err error
		if row, err = v.owner.New(apiwrite.M("key", name, "is_preview", preview)); err != nil {
			return nil, err
		}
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
	copies, err := v.List(variableKind, "id", "resourceable_type=$1 AND resourceable_id=$2 AND key=$3 AND is_preview AND id<>$4", v.owner.Model.Class, v.owner.ID(), name, row.ID())
	if err != nil {
		return nil, err
	}
	for _, copy := range copies {
		if err := v.DeleteWithoutAudit(copy); err != nil {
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
		if standard, ok := generatedLength[text(kind)]; ok && length == nil {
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
			current, err := envvars.Value(v.Unit, row)
			if err != nil {
				return err
			}
			changed = current == nil || !filled(*current)
		}
		if changed {
			value = generate(text(kind), length)
		}
	default:
		ref := text(get(entry, "ref"))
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

// follow is copyToPreview(): the preview of a variable without its own entry follows production.
func (v *variables) follow(production, preview *apiwrite.Record) error {
	isCopy, required := preview != nil && apiwrite.Bool(preview.Raw("is_production_value_copy")), get(production.Get("config_meta"), "form") == "required"
	keeps := false
	if preview != nil {
		value, err := envvars.Value(v.Unit, preview)
		if err != nil {
			return err
		}
		meta := preview.Get("config_meta")
		keeps = value != nil && filled(*value) && (required || !isCopy && (meta == nil || isEmpty(meta)))
	}
	copies := isCopy
	if !copies {
		settings, err := v.List("application_setting", "id", "application_id=$1", v.owner.ID())
		if err != nil {
			return err
		}
		copies = len(settings) == 0 || settings[0].Get("use_production_values_in_previews") != false
	}
	value, err := envvars.Value(v.Unit, production)
	if err != nil {
		return err
	}
	if preview == nil {
		if preview, err = v.owner.New(apiwrite.M("key", production.Raw("key"), "is_preview", true)); err != nil {
			return err
		}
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
		copies && value != nil && filled(*value), v.Now().UTC().Format(time.DateTime), preview.ID())
	return err
}

// forgetFile removes how the file wrote the variables of a resource, because the resource does not follow the file.
func (w *writer) forgetFile(resource *apiwrite.Record) error {
	rows, err := w.owned(variableKind, "resourceable", resource, " AND config_meta IS NOT NULL")
	if err != nil {
		return err
	}
	for _, row := range rows {
		required := apiwrite.Bool(row.Raw("is_required")) || get(row.Get("config_meta"), "form") == "required"
		if err := row.Fill(apiwrite.M("is_required", required, "config_meta", nil)); err != nil {
			return err
		}
		if err := w.SaveQuietly(row); err != nil {
			return err
		}
	}
	return nil
}
