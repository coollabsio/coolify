package apiview

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/cryptreader"
	"app/internal/redaction"
)

func databaseTimestamp(value string) string {
	t, err := time.Parse("2006-01-02T15:04:05", value)
	if err != nil {
		return value
	}
	return t.Format("2006-01-02T15:04:05.000000Z")
}
func databaseStatus(raw string) string {
	if state, rest, found := strings.Cut(raw, "("); found {
		health, _, _ := strings.Cut(rest, ")")
		return strings.TrimSpace(state) + ":" + strings.TrimSpace(health)
	}
	if state, health, found := strings.Cut(raw, ":"); found {
		return strings.TrimSpace(state) + ":" + strings.TrimSpace(health)
	}
	return raw + ":unhealthy"
}

func databaseText(d map[string]any, key string) string {
	s, _ := d[key].(string)
	return s
}

// decrypt decrypts the secret columns.
func (rec DatabaseRecord) decrypt() error {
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
	return nil
}

func (rec DatabaseRecord) reveal(ctx context.Context, db *sql.DB, p access.Principal) error {
	if err := rec.decrypt(); err != nil {
		return err
	}
	d := rec.data
	if rec.engine.name == "sqlite" {
		return nil
	}
	d["internal_db_url"] = nil
	d["external_db_url"] = nil
	prefix, port, path, err := rec.address(func() (string, string, bool, error) {
		credentials, err := redaction.Load(ctx, db, rec.engine.model, rec.ID)
		if err != nil {
			return "", "", false, err
		}
		if credentials.PasswordIsShared() {
			if err := rec.addParents(ctx, db); err != nil {
				return "", "", false, err
			}
		}
		return credentials.Connection(p)
	})
	if err != nil || prefix == "" {
		return err
	}
	d["internal_db_url"] = prefix + rec.UUID + ":" + port + path
	if public, ok := d["public_port"].(json.Number); d["is_public"] == true && ok && public.String() != "0" {
		server, _ := rec.dest["server"].(map[string]any)
		ip := databaseText(server, "ip")
		if server != nil && (rec.server == 0 || ip == "host.docker.internal") {
			// The host of Coolify itself: base_ip() of PHP.
			err := db.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(public_ipv4,''),NULLIF(public_ipv6,''),'localhost') FROM instance_settings WHERE id=0`).Scan(&ip)
			if err != nil {
				return err
			}
		}
		if ip != "" {
			d["external_db_url"] = prefix + net.JoinHostPort(ip, public.String()) + path
		}
	}
	return nil
}

// address gives the parts of the connection URL before and after the host. prefix is empty when the caller cannot read
// the credentials. connection reads the credentials of a Redis, KeyDB or Dragonfly database.
func (rec DatabaseRecord) address(connection func() (user, password string, hidden bool, err error)) (prefix, port, path string, err error) {
	d := rec.data
	scheme, user, password := "", "", ""
	auth := ""
	ssl := d["enable_ssl"] == true
	mode := databaseText(d, "ssl_mode")
	switch rec.engine.name {
	case "postgresql":
		scheme, port, user, password, path = "postgres", "5432", "postgres_user", "postgres_password", "/"+databaseText(d, "postgres_db")
		if ssl {
			path += "?sslmode=" + mode
			if mode == "verify-ca" || mode == "verify-full" {
				path += "&sslrootcert=/etc/ssl/certs/coolify-ca.crt"
			}
		}
	case "mysql", "mariadb":
		prefix := rec.engine.name
		scheme, port, user, password, path = "mysql", "3306", prefix+"_user", prefix+"_password", "/"+databaseText(d, prefix+"_database")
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
		name := databaseText(d, "clickhouse_db")
		if d["clickhouse_db"] == nil {
			name = "default"
		}
		scheme, port, user, password, path = "clickhouse", "9000", "clickhouse_admin_user", "clickhouse_admin_password", "/"+name
	case "influxdb":
		scheme, port = "http", "8086"
	case "redis", "keydb", "dragonfly":
		username, pass, hidden, err := connection()
		if err != nil || hidden {
			return "", "", "", err
		}
		scheme, port, path = "redis", "6379", "/0"
		if ssl {
			scheme, port = "rediss", "6380"
		}
		auth = ":" + databaseURLEscape(pass) + "@"
		if rec.engine.name == "redis" {
			_, tag, _ := strings.Cut(databaseText(d, "image"), ":")
			suffix := strings.TrimLeft(tag, "0123456789")
			n, _ := strconv.Atoi(strings.TrimSuffix(tag, suffix))
			if n > 6 || (n == 6 && strings.HasPrefix(suffix, ".")) {
				auth = databaseURLEscape(username) + auth
			} else {
				auth = strings.TrimPrefix(auth, ":")
			}
		}
	default:
		return "", "", "", nil
	}
	prefix = scheme + "://" + auth
	if user != "" {
		encode := func(key string) string { return databaseURLEscape(databaseText(d, key)) }
		prefix += encode(user) + ":" + encode(password) + "@"
	}
	return prefix, port, path, nil
}

// addParents adds the relations that PHP loads to resolve the password, because it serializes them too.
func (rec DatabaseRecord) addParents(ctx context.Context, db *sql.DB) error {
	const dates = `jsonb_build_object('created_at',to_char(%[1]s.created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),'updated_at',to_char(%[1]s.updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'))`
	var raw []byte
	err := db.QueryRowContext(ctx, `SELECT to_jsonb(e)||`+fmt.Sprintf(dates, "e")+`||jsonb_build_object('project',
 to_jsonb(p)||`+fmt.Sprintf(dates, "p")+`||jsonb_build_object('team',to_jsonb(t)||`+fmt.Sprintf(dates, "t")+`))
 FROM environments e JOIN projects p ON p.id=e.project_id JOIN teams t ON t.id=p.team_id WHERE e.uuid=$1`, rec.Environment).Scan(&raw)
	if err != nil {
		return err
	}
	rec.data["environment"] = json.RawMessage(raw)
	return nil
}

func databaseURLEscape(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }
