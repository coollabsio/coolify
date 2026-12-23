package apidatabases

import (
	"encoding/json"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"app/internal/cryptreader"
)

func timestamp(value string) string {
	t, err := time.Parse("2006-01-02T15:04:05", value)
	if err != nil {
		return value
	}
	return t.Format("2006-01-02T15:04:05.000000Z")
}
func status(raw string) string {
	if state, rest, found := strings.Cut(raw, "("); found {
		health, _, _ := strings.Cut(rest, ")")
		return strings.TrimSpace(state) + ":" + strings.TrimSpace(health)
	}
	if state, health, found := strings.Cut(raw, ":"); found {
		return strings.TrimSpace(state) + ":" + strings.TrimSpace(health)
	}
	return raw + ":unhealthy"
}

func text(d map[string]any, key string) string {
	s, _ := d[key].(string)
	return s
}

func (rec record) reveal() error {
	d := rec.data
	for _, key := range strings.Split(rec.engine.secrets, ",") {
		raw, ok := d[key].(string)
		if !ok {
			continue
		}
		if strings.HasSuffix(key, "_password") || strings.HasSuffix(key, "_token") {
			enc, err := cryptreader.New()
			if err != nil {
				return err
			}
			value, err := cryptreader.String(enc, raw)
			if err != nil {
				return err
			}
			d[key] = value
		}
		if key == "init_scripts" {
			var scripts any
			if err := json.Unmarshal([]byte(raw), &scripts); err != nil {
				return err
			}
			d[key] = scripts
		}
	}
	if rec.engine.name == "sqlite" {
		return nil
	}
	d["internal_db_url"] = nil
	d["external_db_url"] = nil
	scheme, port, user, password, path := "", "", "", "", ""
	auth := ""
	ssl := d["enable_ssl"] == true
	mode := text(d, "ssl_mode")
	switch rec.engine.name {
	case "postgresql":
		scheme, port, user, password, path = "postgres", "5432", "postgres_user", "postgres_password", "/"+text(d, "postgres_db")
		if ssl {
			path += "?sslmode=" + mode
			if mode == "verify-ca" || mode == "verify-full" {
				path += "&sslrootcert=/etc/ssl/certs/coolify-ca.crt"
			}
		}
	case "mysql", "mariadb":
		prefix := rec.engine.name
		scheme, port, user, password, path = "mysql", "3306", prefix+"_user", prefix+"_password", "/"+text(d, prefix+"_database")
		if ssl && prefix == "mysql" {
			path += "?ssl-mode=" + mode
			if mode == "VERIFY_CA" || mode == "VERIFY_IDENTITY" {
				path += "&ssl-ca=/etc/ssl/certs/coolify-ca.crt"
			}
		}
	case "mongodb":
		scheme, port, user, password, path = "mongodb", "27017", "mongo_initdb_root_username", "mongo_initdb_root_password", "/?directConnection=true"
		if ssl {
			path += "&tls=true&tlsCAFile=/etc/mongo/certs/ca.pem"
			if mode == "verify-full" {
				path += "&tlsCertificateKeyFile=/etc/mongo/certs/server.pem"
			}
		}
	case "clickhouse":
		name := text(d, "clickhouse_db")
		if d["clickhouse_db"] == nil {
			name = "default"
		}
		scheme, port, user, password, path = "clickhouse", "9000", "clickhouse_admin_user", "clickhouse_admin_password", "/"+name
	case "influxdb":
		scheme, port = "http", "8086"
	case "redis", "keydb", "dragonfly":
		vars, _ := d["kv_credentials"].(map[string]any)
		delete(d, "kv_credentials")
		legacy := d["legacy_password_quoting"] == true
		pass := text(d, rec.engine.name+"_password")
		username := "default"
		for key, raw := range vars {
			if key == "REDIS_USERNAME" && rec.engine.name != "redis" {
				continue
			}
			cipher, ok := raw.(string)
			if !ok {
				return nil
			}
			enc, err := cryptreader.New()
			if err != nil {
				return err
			}
			value, err := cryptreader.SerializedString(enc, cipher)
			if err != nil {
				return err
			}
			if strings.Contains(value, "{{") {
				return nil
			}
			if key == "REDIS_USERNAME" && strings.TrimSpace(value) != "" {
				username = value
			}
			if key == "REDIS_PASSWORD" && value != "" && (rec.engine.name == "redis" || !legacy) {
				pass = value
			}
		}
		scheme, port, path = "redis", "6379", "/0"
		if ssl {
			scheme, port = "rediss", "6380"
		}
		auth = ":" + rawURL(pass) + "@"
		if rec.engine.name == "redis" {
			_, tag, _ := strings.Cut(text(d, "image"), ":")
			suffix := strings.TrimLeft(tag, "0123456789")
			n, _ := strconv.Atoi(strings.TrimSuffix(tag, suffix))
			if n > 6 || (n == 6 && strings.HasPrefix(suffix, ".")) {
				auth = rawURL(username) + auth
			} else {
				auth = strings.TrimPrefix(auth, ":")
			}
		}
	default:
		return nil
	}
	prefix := scheme + "://" + auth
	if user != "" {
		encode := func(key string) string { return rawURL(text(d, key)) }
		prefix += encode(user) + ":" + encode(password) + "@"
	}
	d["internal_db_url"] = prefix + rec.uuid + ":" + port + path
	if public, ok := d["public_port"].(json.Number); d["is_public"] == true && ok && public.String() != "0" {
		server, _ := rec.dest["server"].(map[string]any)
		if ip := text(server, "ip"); ip != "" && rec.server != 0 {
			d["external_db_url"] = prefix + net.JoinHostPort(ip, public.String()) + path
		}
	}
	return nil
}

func rawURL(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }
