# Source this file. It starts a disposable PostgreSQL 15 and Redis 7 and exports
# the settings for PHP and Go. $work is a private directory; everything is
# removed on exit. The database cache in ~/.cache holds only the empty schema.
set -euo pipefail
if [[ ! -x vendor/bin/pest ]]; then
    echo 'Install PHP dependencies with composer install first.' >&2
    exit 1
fi
work=$(mktemp -d "${TMPDIR:-/tmp}/coolify-go.XXXXXXXX")
containers=()
cleanup() {
    if (( ${#containers[@]} > 0 )); then docker stop "${containers[@]}" >/dev/null || true; fi
    rm -rf -- "$work"
}
trap cleanup EXIT

# At most LARAVEL_GO_MAX_RUNS runs (default 2) of all checkouts work at the same time.
if command -v flock >/dev/null; then
    slots="$HOME/.cache/coolify-laravel-go/slots"
    mkdir -p -m 700 "${slots%/*}" "$slots"
    waiting=
    until [[ -n "${slot:-}" ]]; do
        for ((i = 1; i <= ${LARAVEL_GO_MAX_RUNS:-2}; i++)); do
            exec {slot}>>"$slots/$i"
            if flock -n "$slot"; then break 2; fi
            exec {slot}>&-
            slot=
        done
        if [[ -z "$waiting" ]]; then echo "Waiting: ${LARAVEL_GO_MAX_RUNS:-2} other comparisons are running." >&2; fi
        waiting=1
        sleep 1
    done
fi
# Each container has the process ID of its script as a label. Remove the containers of scripts that are gone.
label=coolify.laravel-go-test
owner=$BASHPID
docker ps -a --filter "label=$label" --format "{{.ID}} {{.Label \"$label\"}}" | while read -r id pid; do
    if ! kill -0 "$pid" 2>/dev/null; then docker rm -fv "$id" >/dev/null 2>&1 || true; fi
done
# The trap does not run after a SIGKILL. This process waits for the end of the script, cleans up and then frees the slot.
setsid bash -c 'while kill -0 "$1" 2>/dev/null; do sleep 1; done
    docker ps -aq --filter "label=$2=$1" | xargs -r docker rm -fv
    rm -rf -- "$3"' watcher "$owner" "$label" "$work" </dev/null >/dev/null 2>&1 &
disown
if [[ -n "${slot:-}" ]]; then exec {slot}>&-; fi

# PHP reads some lists without an ORDER BY. Autovacuum and parallel scans would change their order at a random time.
containers+=("$(docker run --rm -d --label "$label=$owner" --memory 1g --cpus 2 ${LARAVEL_GO_DOCKER_ARGS:-} -e POSTGRES_DB=coolify_testing -e POSTGRES_PASSWORD=postgres \
    -p 127.0.0.1::5432 postgres:15 -c fsync=off -c full_page_writes=off -c autovacuum=off \
    -c synchronize_seqscans=off -c max_parallel_workers_per_gather=0)")
containers+=("$(docker run --rm -d --label "$label=$owner" --memory 256m --cpus 1 ${LARAVEL_GO_DOCKER_ARGS:-} -p 127.0.0.1::6379 redis:7-alpine redis-server --save '' --appendonly no)")
deadline=$((SECONDS + 60))
until docker exec "${containers[0]}" pg_isready -qh 127.0.0.1 -U postgres -d coolify_testing &&
    docker exec "${containers[1]}" redis-cli ping | grep -q PONG; do
    if (( SECONDS >= deadline )); then
        echo 'PostgreSQL or Redis did not become ready in one minute.' >&2
        exit 1
    fi
    sleep 1
done
# LARAVEL_GO_COMPOSE_VERSION=2 gives each application and service of any comparison this compose_parsing_version.
if [[ "${LARAVEL_GO_COMPOSE_VERSION:-}" =~ ^[0-9]+$ ]]; then
    for database in template1 coolify_testing; do
        docker exec -i "${containers[0]}" psql -qU postgres -v ON_ERROR_STOP=1 -d "$database" <<SQL
CREATE FUNCTION public.old_compose_version() RETURNS trigger LANGUAGE plpgsql AS
    'BEGIN NEW.compose_parsing_version := $LARAVEL_GO_COMPOSE_VERSION; RETURN NEW; END';
CREATE FUNCTION public.old_compose_versions() RETURNS event_trigger LANGUAGE plpgsql AS \$\$
DECLARE command record;
BEGIN
    FOR command IN SELECT * FROM pg_event_trigger_ddl_commands() WHERE object_identity ~ '\.(applications|services)\$' LOOP
        EXECUTE 'CREATE TRIGGER old_compose_version BEFORE INSERT OR UPDATE ON ' || command.object_identity || ' FOR EACH ROW EXECUTE FUNCTION public.old_compose_version()';
    END LOOP;
END \$\$;
CREATE EVENT TRIGGER old_compose_versions ON ddl_command_end WHEN TAG IN ('CREATE TABLE') EXECUTE FUNCTION public.old_compose_versions();
SQL
    done
fi
port=$(docker port "${containers[0]}" 5432/tcp)
unset DB_URL DB_READ_HOST DATABASE_URL REDIS_URL REDIS_USERNAME REDIS_PASSWORD
export LARAVEL_GO_PG_CONTAINER="${containers[0]}"
export DB_HOST=127.0.0.1 DB_PORT="${port##*:}" DB_USERNAME=postgres DB_PASSWORD=postgres
port=$(docker port "${containers[1]}" 6379/tcp)
export REDIS_HOST=127.0.0.1 REDIS_PORT="${port##*:}" REDIS_DB=0 REDIS_CACHE_DB=1
export REDIS_PREFIX=pilot_database_ CACHE_PREFIX=pilot_cache_ HORIZON_PREFIX=pilot_horizon:
export COOLIFY_QUEUE_URL="redis://127.0.0.1:$REDIS_PORT/0" COOLIFY_CACHE_URL="redis://127.0.0.1:$REDIS_PORT/1"
export TEST_REDIS_URL="$COOLIFY_CACHE_URL"
export TEST_DATABASE_URL="postgres://postgres:postgres@127.0.0.1:$DB_PORT/coolify_testing?sslmode=disable"
# PHP and Go trust the certificate of tests/Support/LaravelGoStubs/ftps-server.php.
export LARAVEL_GO_CERTIFICATE="$work/localhost.pem" SSL_CERT_FILE="$work/localhost.pem"
openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=localhost -addext subjectAltName=DNS:localhost \
    -keyout "$work/localhost.key" -out "$work/localhost.crt" 2>/dev/null
cat "$work/localhost.crt" "$work/localhost.key" > "$LARAVEL_GO_CERTIFICATE"
mkdir "$work/php"
echo "curl.cainfo=$LARAVEL_GO_CERTIFICATE" > "$work/php/certificate.ini"
export PHP_INI_SCAN_DIR="${PHP_INI_SCAN_DIR:-}:$work/php"
