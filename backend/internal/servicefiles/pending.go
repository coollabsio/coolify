package servicefiles

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"

	"app/internal/apiwrite"
	"app/internal/config"
)

// VariablesJSON is json_encode($resource->environment_variables()->get('value')->makeVisible('value')->sort()).
func VariablesJSON(u *apiwrite.Unit, resource *apiwrite.Record) (string, error) {
	rows, err := variables(u, resource)
	if err != nil {
		return "", err
	}
	return variablesJSON(u, rows)
}

// Changed is Service::isConfigurationChanged($save).
func Changed(u *apiwrite.Unit, service *apiwrite.Record, save bool) (bool, error) {
	f := &Files{Service: service}
	for _, kind := range []string{"service_application", "service_database"} {
		parts, err := u.List(kind, "ctid", "service_id=$1", service.ID())
		if err != nil {
			return false, err
		}
		f.Parts = append(f.Parts, parts...)
	}
	configuration, err := f.configuration(u)
	if err != nil {
		return false, err
	}
	return UpdateHash(u, service, configuration, save)
}

// UpdateHash is updateResourceConfigurationHash(). It reports whether the configuration differs from the stored hash.
func UpdateHash(u *apiwrite.Unit, resource *apiwrite.Record, configuration string, save bool) (bool, error) {
	keyed := hmac.New(sha256.New, []byte(config.Get().App.Key))
	keyed.Write([]byte(configuration))
	hash, old := hex.EncodeToString(keyed.Sum(nil)), resource.Raw("config_hash")
	// An older version stored a plain MD5. The configuration is the same, so this is no change of the resource.
	if plain := md5.Sum([]byte(configuration)); old == any(hex.EncodeToString(plain[:])) {
		resource.SetRaw("config_hash", hash)
		return false, u.SaveQuietly(resource)
	}
	if old == any(hash) {
		return false, nil
	}
	if !save {
		return true, nil
	}
	resource.SetRaw("config_hash", hash)
	return true, u.Save(resource)
}
