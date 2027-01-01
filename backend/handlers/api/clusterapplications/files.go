package clusterapplications

import (
	"errors"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/workload"
	"app/models"
)

func filesResponse(c *apiwrite.Call, row *models.NodeWorkload) (*apiwrite.Map, error) {
	sensitive, err := canReadSecrets(c, row.ID)
	if err != nil {
		return nil, err
	}
	mounts, err := workload.FileMountList(c.Unit, row, sensitive)
	if err != nil {
		return nil, err
	}
	list := []any{}
	for _, mount := range mounts {
		var mode any
		if phpvalueFilled(mount.Mode) {
			mode = mount.Mode
		}
		var content any
		if sensitive {
			content = mount.Content
		}
		list = append(list, apiwrite.M("path", mount.Path, "mode", mode, "content", content))
	}
	out := apiwrite.M("file_mounts", list)
	if !workload.IsDatabase(row) {
		return out, nil
	}
	config, err := workload.DatabaseConfig(c.Unit, row)
	if err != nil {
		return nil, err
	}
	scripts, err := workload.InitScripts(c.Unit, row)
	if err != nil {
		return nil, err
	}
	hidden := func(value string) any {
		if sensitive && value != "" {
			return value
		}
		return nil
	}
	shown := []any{}
	for _, script := range scripts {
		shown = append(shown, apiwrite.M("filename", script.Filename, "content", hidden(script.Content)))
	}
	out.Set("database_config", hidden(config))
	out.Set("database_init_scripts", shown)
	return out, nil
}

// updateDatabaseFiles saves the configuration file and the init scripts of a database.
func updateDatabaseFiles(c *apiwrite.Call, in apiwrite.Input, id int64) error {
	if in.Has("database_config") {
		if err := workload.SaveDatabaseConfig(c.Unit, id, in.Text("database_config")); err != nil {
			return actionError(err)
		}
	}
	if !in.Has("database_init_scripts") {
		return nil
	}
	list, _ := in.Get("database_init_scripts").([]any)
	scripts, errs := make([]workload.InitScript, len(list)), apiwrite.NewErrors()
	for i, item := range list {
		field := "database_init_scripts." + strconv.Itoa(i)
		entry, ok := item.(*apiwrite.Map)
		if !ok || entry == nil {
			errs.Add(field, "The init script must be an object.")
			continue
		}
		(apiwrite.Input{Map: entry}).Validate(apiwrite.APIMessages(nil), apiwrite.F("filename", "required|string"), apiwrite.F("content", "required|string")).
			Extra(apiwrite.Input{Map: entry}, "filename", "content").All(func(name, message string) { errs.Add(field+"."+name, message) })
		scripts[i] = workload.InitScript{Filename: apiwrite.String(entry.Get("filename")), Content: apiwrite.String(entry.Get("content"))}
	}
	if errs.Any() {
		return apiwrite.Invalid(errs)
	}
	return actionError(workload.ChangeInitScripts(c.Unit, id, func([]workload.InitScript) ([]workload.InitScript, error) { return scripts, nil }))
}

func phpvalueFilled(value string) bool { return strings.TrimSpace(value) != "" }

// Files gives the file mounts of a cluster application.
func Files(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Read)
	if err != nil {
		return nil, err
	}
	body, err := filesResponse(c, found)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, body)
}

// UpdateFiles replaces the file mounts of a cluster application.
func UpdateFiles(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Write)
	if err != nil {
		return nil, err
	}
	sensitive, err := canReadSecrets(c, found.ID)
	if err != nil {
		return nil, err
	}
	if !sensitive {
		return nil, apiwrite.FailMessage(403, "Changing files needs a token with the root or read:sensitive permission.")
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	allowed := []string{"file_mounts"}
	if workload.IsDatabase(found) {
		allowed = append(allowed, "database_config", "database_init_scripts")
	}
	if err := validate(in, allowed, apiwrite.F("file_mounts", "sometimes"), apiwrite.F("database_config", "sometimes|nullable|string|max:1048576"),
		apiwrite.F("database_init_scripts", "sometimes|nullable|array")); err != nil {
		return nil, err
	}
	if err := updateDatabaseFiles(c, in, found.ID); err != nil {
		return nil, err
	}
	if in.Has("file_mounts") {
		raw, ok := in.Get("file_mounts").([]any)
		if !ok {
			if in.Get("file_mounts") == nil {
				raw = []any{}
			} else {
				errs := apiwrite.NewErrors()
				errs.Add("file_mounts", "The file mounts field must be an array.")
				return nil, apiwrite.Invalid(errs)
			}
		}
		mounts := []*apiwrite.Map{}
		errs := apiwrite.NewErrors()
		for i, entry := range raw {
			item, ok := entry.(*apiwrite.Map)
			if !ok {
				errs.Add("file_mounts."+strconv.Itoa(i), "The file mount must be an object.")
				continue
			}
			input := apiwrite.Input{Map: item}
			if itemErrs := input.Validate(apiwrite.APIMessages(nil),
				apiwrite.F("path", "required|string|max:4096"),
				apiwrite.F("content", "present|nullable|string|max:1048576"),
				apiwrite.F("mode", "sometimes|nullable|string", `regex:/\A0?[0-7]{3}\z/`),
			); itemErrs.Any() {
				itemErrs.All(func(field, message string) {
					errs.Add("file_mounts."+strconv.Itoa(i)+"."+field, message)
				})
				continue
			}
			for _, key := range item.Keys() {
				if !contains([]string{"path", "content", "mode"}, key) {
					errs.Add("file_mounts."+strconv.Itoa(i)+"."+key, "This field is not allowed.")
				}
			}
			mounts = append(mounts, apiwrite.M("path", item.Get("path"), "content", item.Get("content"), "mode", item.Get("mode")))
		}
		if errs.Any() {
			return nil, apiwrite.Invalid(errs)
		}
		if err := workload.SaveFileMounts(c.Unit, found.ID, mounts); err != nil {
			var invalid *workload.Invalid
			if errors.As(err, &invalid) {
				errs := apiwrite.NewErrors()
				invalid.Errors.All(func(field, message string) {
					if field == "path" {
						field = "file_mounts"
					}
					errs.Add(field, message)
				})
				return nil, apiwrite.Invalid(errs)
			}
			return nil, actionError(err)
		}
	}
	if found, err = models.First[models.NodeWorkload](c.Ctx, "", "id=$1", found.ID); err != nil || found == nil {
		return nil, err
	}
	body, err := filesResponse(c, found)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, body)
}
