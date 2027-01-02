package variables

import (
	"slices"
	"strings"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/envvars"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/models"
)

// SaveDevView is SyncDevViewEnvironmentVariables. An invalid line changes nothing.
func SaveDevView(p *resources.Page) (*webauth.Response, error) {
	in := p.Form()
	if errs := in.Validate(nil, apiwrite.F("variables", "nullable|string"), apiwrite.F("variablesPreview", "nullable|string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	t, err := openEnvTable(p)
	if err != nil {
		return nil, err
	}
	lines, err := t.parse(in.Text("variables"), false)
	if err != nil {
		return resourcepage.Caught(p, err, "saved", false)
	}
	var preview []envvars.Line
	if t.showPreview() {
		if preview, err = t.parse(in.Text("variablesPreview"), true); err != nil {
			if text, ok := err.(envvars.InvalidText); ok {
				err = "Preview deployments: " + text
			}
			return resourcepage.Caught(p, err, "saved", false)
		}
	}
	toasts, changed, failed := []resources.Toast{}, false, false
	for _, scope := range []struct {
		preview bool
		lines   []envvars.Line
	}{{false, lines}, {true, preview}} {
		if scope.preview && !t.showPreview() {
			continue
		}
		used, deleted, err := t.deleteRemoved(scope.lines, scope.preview)
		if err != nil {
			return resourcepage.Caught(p, err, "saved", false)
		}
		if used != "" {
			toasts, failed = append(toasts, inUse(used)), true
		}
		saved, err := t.saveLines(scope.lines, scope.preview)
		if err != nil {
			return resourcepage.Caught(p, err, "saved", false)
		}
		changed = changed || deleted > 0 || saved > 0
	}
	if changed && !failed {
		toasts = append(toasts, resourcepage.Toast("success", "Environment variables updated."))
	}
	for _, scope := range []bool{false, true} {
		if scope && !t.showPreview() {
			continue
		}
		text := in.Text("variables")
		if scope {
			text = in.Text("variablesPreview")
		}
		if err := t.saveOrder(envvars.ParseLines(text), scope); err != nil {
			return resourcepage.Caught(p, err, "saved", false)
		}
	}
	return resources.Toasts(p.Context, inertia.P("saved", true), toasts...)
}

// parse also checks the names of a "containers=" flag. It can name a service that the variable already has, so that a
// service removed from the Compose file does not block the save.
func (t *envTable) parse(text string, preview bool) ([]envvars.Line, error) {
	containers := containerNames(t.Page)
	lines, err := envvars.ParseDevView(text, len(containers) > 0)
	if err != nil || len(lines) == 0 {
		return lines, err
	}
	stored, err := t.owner.List(preview)
	if err != nil {
		return nil, err
	}
	return lines, validateDevLines(lines, stored, containers)
}

func validateDevLines(lines []envvars.Line, stored []*models.EnvironmentVariable, containers []string) error {
	for _, line := range lines {
		known := slices.Clone(containers)
		for _, variable := range stored {
			if variable.Key != line.Key {
				continue
			}
			if !variable.IsShownOnce && !variable.IsMultiline && !hasPrefix(line.Key, magicKeys) && envvars.LacksValue(variable.IsRequired, line.Value) {
				return envvars.InvalidText(line.Key + ": " + envvars.RequiredMessage)
			}
			if variable.ComposeServices != nil {
				known = append(slices.Clone(containers), names(variable.ComposeServices.Decode())...)
			}
		}
		unknown := slices.DeleteFunc(names(line.Settings.Get("compose_services")), func(name string) bool { return slices.Contains(known, name) })
		if len(unknown) > 0 {
			return envvars.InvalidText(line.Key + `: unknown container "` + strings.Join(unknown, `", "`) + `". Containers in the Compose file: ` + strings.Join(containers, ", ") + ".")
		}
	}
	return nil
}

// deleteRemoved deletes the variables that the text does not have. used is a variable that Docker Compose needs: then
// nothing is deleted.
func (t *envTable) deleteRemoved(lines []envvars.Line, preview bool) (used string, deleted int, err error) {
	list, err := t.owner.List(preview)
	if err != nil {
		return "", 0, err
	}
	list = slices.DeleteFunc(list, func(variable *models.EnvironmentVariable) bool {
		key := variable.Key
		return slices.ContainsFunc(lines, func(line envvars.Line) bool { return line.Key == key }) || hasPrefix(key, endpointKeys) || slices.Contains(t.endpoints, key)
	})
	if t.showsHardcoded() {
		for _, variable := range list {
			if compose.UsesVariable(t.Record.Text("docker_compose"), variable.Key) {
				return variable.Key, 0, nil
			}
		}
	}
	for _, variable := range list {
		if err := t.owner.Delete(variable); err != nil {
			return "", 0, err
		}
	}
	return "", len(list), nil
}

// saveLines changes each copy of a key, because a key can have copies from earlier duplicate saves.
func (t *envTable) saveLines(lines []envvars.Line, preview bool) (saved int, err error) {
	for _, line := range lines {
		if hasPrefix(line.Key, magicKeys) {
			continue
		}
		list, err := t.owner.List(preview)
		if err != nil {
			return 0, err
		}
		list = slices.DeleteFunc(list, func(variable *models.EnvironmentVariable) bool { return variable.Key != line.Key })
		for _, variable := range list {
			value, err := envvars.Value(t.Unit, variable)
			if err != nil {
				return 0, err
			}
			current := ""
			if value != nil {
				current = *value
			}
			if _, shown := envvars.DevViewValue(current); !shown || variable.IsShownOnce || variable.IsMultiline {
				continue
			}
			attributes := apiwrite.M()
			if current != line.Value { // Null shows as an empty text, and stays null when the text stays empty.
				attributes.Set("value", line.Value)
			}
			if line.Comment != nil {
				attributes.Set("comment", *line.Comment)
			}
			for _, field := range line.Settings.Keys() {
				attributes.Set(field, line.Settings.Get(field))
			}
			rec, err := t.owner.Edit(variable)
			if err != nil {
				return 0, err
			}
			if err := rec.Fill(attributes); err != nil {
				return 0, err
			}
			if len(rec.Dirty()) == 0 {
				continue
			}
			if err := t.owner.Save(rec); err != nil {
				return 0, err
			}
			saved++
		}
		if len(list) > 0 {
			continue
		}
		attributes := apiwrite.M("key", line.Key, "value", line.Value, "comment", nil, "is_multiline", false)
		if line.Comment != nil {
			attributes.Set("comment", *line.Comment)
		}
		for _, field := range line.Settings.Keys() {
			attributes.Set(field, line.Settings.Get(field))
		}
		attributes.Set("is_preview", preview)
		if _, err := t.owner.Create(attributes); err != nil {
			return 0, err
		}
		saved++
	}
	return saved, nil
}

// saveOrder stores the order of the lines.
func (t *envTable) saveOrder(lines []envvars.Line, preview bool) error {
	for i, line := range lines {
		key, err := envvars.NormalizedKey(line.Key)
		if err != nil {
			return err
		}
		variable, err := t.owner.Find(key, preview)
		if err != nil {
			return err
		}
		if variable == nil {
			continue
		}
		if err := t.owner.Update(variable, apiwrite.M("order", i+1)); err != nil {
			return err
		}
	}
	return nil
}
