package servicefiles

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/config"
	"app/internal/envvars"
	"app/models"
)

// SaveHash is isConfigurationChanged(save: true): it stores the hash of the configuration that runs now.
func (f *Files) SaveHash(u *apiwrite.Unit) error {
	configuration, err := f.configuration(u)
	if err != nil {
		return err
	}
	keyed := hmac.New(sha256.New, []byte(config.Get().App.Key))
	keyed.Write([]byte(configuration))
	hash := hex.EncodeToString(keyed.Sum(nil))
	old := f.Service.Raw("config_hash")
	if old == any(hash) {
		return nil
	}
	f.Service.SetRaw("config_hash", hash)
	// An older version stored a plain MD5. The configuration is the same, so this is no change of the service.
	if plain := md5.Sum([]byte(configuration)); old == any(hex.EncodeToString(plain[:])) {
		return u.SaveQuietly(f.Service)
	}
	return u.Save(f.Service)
}

func (f *Files) configuration(u *apiwrite.Unit) (string, error) {
	domains, noindex, images, databaseImages := php.NewArray(), php.NewArray(), php.NewArray(), php.NewArray()
	ports := map[int64]*php.Array{}
	var volumes, databaseVolumes []*models.LocalPersistentVolume
	for _, part := range f.Parts {
		rows, err := models.List[models.LocalPersistentVolume](u.Ctx, "id", "resource_type=$1 AND resource_id=$2", part.Model.Class, part.ID())
		if err != nil {
			return "", err
		}
		var image any
		if text := composestore.Image(part); text != nil {
			image = *text
		}
		if part.Model.Type == "service_database" {
			databaseImages.Append(image)
			databaseVolumes = append(databaseVolumes, rows...)
			continue
		}
		images.Append(image)
		volumes = append(volumes, rows...)
		domains.Append(part.Raw("fqdn"))
		for _, domain := range decoded(part, "noindex_domains").Values() {
			if php.Truthy(domain) {
				noindex.Append(domain)
			}
		}
		ports[part.ID()] = sortedKeys(decoded(part, "domain_port_overrides"))
	}
	overrides := php.NewArray()
	for _, id := range slices.Sorted(maps.Keys(ports)) {
		overrides.Set(int(id), ports[id])
	}
	var b strings.Builder
	b.WriteString(joined(images.SortValues().Values(), databaseImages.SortValues().Values()))
	b.WriteString(joined(domains.SortValues().Values()))
	byID := func(a, b *models.LocalPersistentVolume) int { return int(a.ID - b.ID) }
	slices.SortFunc(volumes, byID)
	slices.SortFunc(databaseVolumes, byID)
	for _, volume := range slices.Concat(volumes, databaseVolumes) {
		if volume.UpdatedAt != nil {
			b.WriteString(volume.UpdatedAt.Format("2006-01-02 15:04:05.999999"))
		}
	}
	b.WriteString(joined(noindex.SortValues().Values()))
	b.WriteString(php.EncodeJSON(overrides))
	b.WriteString(f.Service.Text("docker_compose_raw"))
	rows, err := variables(u, f.Service)
	if err != nil {
		return "", err
	}
	values, err := variablesJSON(u, rows)
	if err != nil {
		return "", err
	}
	b.WriteString(values)
	// A service without a scoped variable keeps the hash of the versions that had no scopes.
	if limited := scopes(rows); len(limited) > 0 {
		out := php.NewArray()
		for _, key := range slices.Sorted(maps.Keys(limited)) {
			out.Set(key, php.Strings(limited[key]...))
		}
		b.WriteString(php.EncodeJSON(out))
	}
	return b.String(), nil
}

// variablesJSON is json_encode($variables->sort()). PHP sorts the models by the encrypted value and keeps their keys.
func variablesJSON(u *apiwrite.Unit, rows []*models.EnvironmentVariable) (string, error) {
	order := make([]int, len(rows))
	for i := range order {
		order[i] = i
	}
	encrypted := func(i int) any {
		if value := rows[i].Value; value != nil {
			return string(*value)
		}
		return nil
	}
	slices.SortStableFunc(order, func(a, b int) int { return php.Compare(encrypted(a), encrypted(b)) })
	list := php.NewArray()
	for _, i := range order {
		value, err := envvars.Value(u, rows[i])
		if err != nil {
			return "", err
		}
		var text any
		if value != nil {
			text = *value
		}
		list.Set(i, php.Map("value", text, "is_shared", envvars.IsReference(value), "is_really_required", false, "is_buildpack_control", false, "is_coolify", false))
	}
	return php.EncodeJSON(list), nil
}

func decoded(rec *apiwrite.Record, field string) *php.Array {
	list, _ := php.DecodeJSON(apiwrite.String(rec.Raw(field))).(*php.Array)
	if list == nil {
		return php.NewArray()
	}
	return list
}

func sortedKeys(list *php.Array) *php.Array {
	keys := slices.Clone(list.Keys())
	slices.SortStableFunc(keys, php.Compare)
	out := php.NewArray()
	for _, key := range keys {
		out.Set(key, list.Get(key))
	}
	return out
}

func joined(lists ...[]any) string {
	var texts []string
	for _, value := range slices.Concat(lists...) {
		texts = append(texts, php.String(value))
	}
	return strings.Join(texts, ",")
}
