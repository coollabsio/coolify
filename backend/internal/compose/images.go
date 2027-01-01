package compose

import (
	"regexp"
	"slices"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// databaseImages are the last segments of DATABASE_DOCKER_IMAGES.
var databaseImages = []string{
	"mariadb", "mongodb", "redis", "mysql", "mysql-server", "postgis", "postgres", "postgresql", "mongo", "memcached",
	"couchdb", "neo4j", "influxdb", "clickhouse-server", "cassandra", "timescaledb", "timescaledb-ha", "pgvector",
}

// applicationImages have the name of a database but are applications.
var applicationImages = []string{
	"supertokens/supertokens-mysql", "supertokens/supertokens-postgresql", "supertokens/supertokens-mongodb",
	"registry.supertokens.io/supertokens", "metabase/metabase", "amancevice/superset", "nocodb/nocodb",
	"ghcr.io/umami-software/umami", "infisical/infisical", "postgrest/postgrest", "supabase/postgres-meta",
	"bluewaveuptime/uptime_redis",
}

var imageDigest = regexp.MustCompile(`(?i)^(.+)@sha256:([a-f0-9]{64})\n?$`)

// imageName is the image without its tag or digest.
func imageName(image string) string {
	if match := imageDigest.FindStringSubmatch(image); match != nil {
		return match[1]
	}
	lastSegment := strings.LastIndexByte(image, '/') + 1
	if tag := strings.IndexByte(image[lastSegment:], ':'); tag >= 0 {
		return image[:lastSegment+tag]
	}
	return image
}

// isDatabase is isDatabaseImage(). service is the Compose service, or nil.
func isDatabase(image string, service any) bool {
	name := imageName(image)
	if !slices.Contains(databaseImages, afterLast(name, "/")) {
		return false
	}
	if service == nil {
		return true
	}
	return !containsAny(name, applicationImages...) && looksLikeDatabase(service)
}

func looksLikeDatabase(service any) bool {
	hasPort := false
	if ports, ok := get(service, "ports").(*php.Array); ok {
		hasPort = slices.ContainsFunc(ports.Values(), func(port any) bool {
			return containsAny(text(port), "3306", "5432", "27017", "6379", "8086", "9200", "7687", "8123")
		})
	}
	hasDatabaseVariables, hasApplicationVariables := false, false
	if environment, ok := get(service, "environment").(*php.Array); ok {
		for _, value := range environment.Values() {
			variable := phpvalue.ASCIIUpper(text(value))
			hasDatabaseVariables = hasDatabaseVariables ||
				containsAny(variable, "MYSQL_ROOT_PASSWORD", "POSTGRES_PASSWORD", "MONGO_INITDB_ROOT_PASSWORD", "REDIS_PASSWORD")
			hasApplicationVariables = hasApplicationVariables ||
				containsAny(variable, "SERVICE_FQDN", "API_KEYS", "APP_", "APPLICATION_")
		}
	}
	healthcheck := ""
	switch test := get(service, "healthcheck", "test").(type) {
	case string:
		healthcheck = phpvalue.ASCIIUpper(test)
	case *php.Array:
		var words []string
		for _, word := range test.Values() {
			words = append(words, text(word))
		}
		healthcheck = phpvalue.ASCIIUpper(strings.Join(words, " "))
	}
	dependsOnDatabase := false
	if dependencies, ok := get(service, "depends_on").(*php.Array); ok {
		// PHP reads the keys, so only the long syntax has names here.
		dependsOnDatabase = slices.ContainsFunc(dependencies.StringKeys(), func(name string) bool {
			return containsAny(name, "mysql", "postgres", "mongo", "redis", "mariadb")
		})
	}
	switch {
	case hasApplicationVariables && dependsOnDatabase,
		containsAny(healthcheck, "CURL", "WGET", "HTTP://", "HTTPS://", "/HEALTH", "/API/", "/HELLO"):
		return false
	case hasPort && containsAny(healthcheck, "PG_ISREADY", "MYSQLADMIN PING", "MONGO", "REDIS-CLI PING"), hasDatabaseVariables:
		return true
	}
	return !dependsOnDatabase
}

// databaseType is ServiceDatabase::databaseTypeOfImage() without its prefix.
func databaseType(image string) string {
	name := imageName(image)
	switch {
	case strings.Contains(name, "supabase/postgres"):
		return "supabase/postgres"
	case containsAny(name, "timescale", "pgvector", "postgres", "postgis"):
		return "postgresql"
	}
	return name
}

func backupEngine(kind string) string {
	for _, engine := range []string{"postgres", "mysql", "mariadb", "cassandra", "mongo"} {
		if strings.Contains(kind, engine) {
			return engine
		}
	}
	return ""
}

var imageVariable = regexp.MustCompile(`\$\$|\$\{(` + namePattern + `)(?:(:?[-?+])([^}]*))?\}|\$(` + namePattern + `)`)

// resolveImage replaces the variables of an image. ok is false when one has no value.
func resolveImage(image string, value func(key string) string) (resolved string, ok bool) {
	ok = true
	resolved = imageVariable.ReplaceAllStringFunc(phpvalue.Trim(image), func(reference string) string {
		if reference == "$$" {
			return "$"
		}
		match := imageVariable.FindStringSubmatch(reference)
		operator, found := match[2], value(match[1]+match[4])
		switch {
		case strings.HasSuffix(operator, "+"):
			if found == "" {
				return ""
			}
			return match[3]
		case found != "":
			return found
		case strings.HasSuffix(operator, "-"):
			return match[3]
		}
		ok = false
		return ""
	})
	resolved = phpvalue.Trim(resolved)
	return resolved, ok && resolved != "" && !strings.Contains(resolved, "$")
}
