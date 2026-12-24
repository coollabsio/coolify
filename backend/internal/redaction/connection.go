package redaction

import "strings"

// ServerConnection gives the credentials that the server of a Redis, KeyDB or Dragonfly database uses: redis_username and
// connectionPassword(). A reference to a secret manager stays a reference.
func (r *Resource) ServerConnection() (user, password string, err error) {
	user = "default"
	if name := r.variable("REDIS_USERNAME"); name != nil && r.Model == "StandaloneRedis" && strings.TrimSpace(name.value) != "" {
		user = name.value
	}
	stored := r.variable("REDIS_PASSWORD")
	if stored != nil {
		resolved, err := r.resolve(stored.value, nil)
		if err != nil {
			return "", "", err
		}
		usesManager := remoteReference.MatchString(resolved) && (!stored.literal || r.remoteLinks)
		if usesManager {
			resolved = stored.value
		}
		if (usesManager || r.attributes["legacy_password_quoting"] != true) && resolved != "" {
			return user, resolved, nil
		}
	}
	if r.Model == "StandaloneRedis" {
		if stored != nil {
			password = stored.value
		}
		return user, password, nil
	}
	values, err := r.credentials()
	if len(values) > 0 {
		password = values[0]
	}
	return user, password, err
}
