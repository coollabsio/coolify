package apiview

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"
	"strings"

	"app/internal/cryptreader"
)

var ServerCronNames = map[string]string{"every_minute": "* * * * *", "hourly": "0 * * * *", "daily": "0 0 * * *", "weekly": "0 0 * * 0", "monthly": "0 0 1 * *", "yearly": "0 0 1 1 *"}

func DecryptServerSettings(t ServerObject) error {
	for _, key := range []string{"sentinel_token", "geoip_maxmind_license_key", "logdrain_config"} {
		raw, ok := t[key].(string)
		if !ok {
			continue
		}
		c, err := cryptreader.New()
		if err != nil {
			return err
		}
		if key == "logdrain_config" {
			t[key], err = c.Decrypt[any](raw)
		} else {
			t[key], err = c.DecryptString(raw)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func serverHostKeyFingerprints(v any) []string {
	raw, _ := v.(string)
	result := []string{}
	for line := range strings.SplitSeq(raw, "\n") {
		kind, encoded, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		data, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			continue
		}
		digest := sha256.Sum256(data)
		result = append(result, "SHA256:"+base64.RawStdEncoding.EncodeToString(digest[:])+" ("+kind+")")
	}
	return result
}

func prepareServerSettings(t ServerObject, sensitive, nested bool) error {
	if err := DecryptServerSettings(t); err != nil {
		return err
	}
	for _, k := range []string{"auto_security_updates_last_run", "patch_check_result"} {
		if raw, ok := t[k].(string); ok {
			var result any
			if err := json.Unmarshal([]byte(raw), &result); err != nil {
				return err
			}
			t[k] = result
		}
	}
	if raw, ok := t["docker_cleanup_frequency"].(string); ok {
		if cron, ok := ServerCronNames[strings.TrimPrefix(raw, "@")]; ok {
			t["docker_cleanup_frequency"] = cron
		}
	}
	if nested {
		delete(t, "is_build_server")
		return nil
	}
	if t["server_role"] != nil {
		t["is_build_server"] = t["server_role"] == "build"
	}
	t["ssh_host_key_fingerprints"] = serverHostKeyFingerprints(t["ssh_host_key"])
	t["ssh_host_key_pending_fingerprints"] = serverHostKeyFingerprints(t["ssh_host_key_pending"])
	maps.Copy(t, ServerLogDrains(t, sensitive))
	if !sensitive {
		delete(t, "logdrain_config")
	}
	return nil
}

// Match LegacyLogDrainFields, including inactive configurations. Only copy
// the public fields when the request lacks server-sensitive access.
func ServerLogDrains(t ServerObject, sensitive bool) ServerObject {
	config, _ := t["logdrain_config"].(ServerObject)
	result := ServerObject{}
	for _, kind := range []string{"newrelic", "axiom", "custom", "cloudwatch"} {
		result["is_logdrain_"+kind+"_enabled"] = t["logdrain_type"] == kind
	}
	fields := []string{"newrelic_base_uri", "axiom_dataset_name", "axiom_domain", "cloudwatch_region", "cloudwatch_group", "cloudwatch_stream_prefix"}
	if sensitive {
		fields = append(fields, "newrelic_license_key", "axiom_api_key", "custom_config", "custom_config_parser")
	}
	for _, field := range fields {
		kind, key, _ := strings.Cut(field, "_")
		if field == "custom_config_parser" {
			key = "parser_config"
		}
		settings, _ := config[kind].(ServerObject)
		result["logdrain_"+field] = settings[key]
	}
	return result
}
