#!/usr/bin/env bash
# Opt-in integration test. Requires Docker Compose, PHP and Composer dependencies.
set -euo pipefail
cd "$(dirname "$0")/../.."

test_stack() (
    local name=$1
    local work
    work=$(mktemp -d)
    local project="test-$name-$(basename "$work" | tr -dc 'a-z0-9')"
    compose() { docker compose --env-file "$work/.env" -p "$project" -f "$work/compose.yaml" "$@"; }
    trap 'compose down --volumes; rm -rf "$work"' EXIT

    # Supply the volumes and generated values that Coolify adds at deployment.
    php -r '
        require "vendor/autoload.php";
        use Symfony\Component\Yaml\Yaml;
        $catalog = json_decode(file_get_contents("templates/service-templates-latest.json"), true, flags: JSON_THROW_ON_ERROR);
        $stack = Yaml::parse(base64_decode($catalog[$argv[1]]["compose"], true));
        unset($stack["services"]["minio-init"]["exclude_from_hc"]);
        foreach ($stack["services"] as $service) {
            foreach ($service["volumes"] ?? [] as $volume) {
                $stack["volumes"][explode(":", $volume)[0]] = null;
            }
        }
        echo Yaml::dump($stack, 10, 2);
    ' "$name" > "$work/compose.yaml"
    php -r '
        foreach (["POSTGRES", "MAILPIT", "MINIO"] as $service) {
            echo "SERVICE_USER_$service=", bin2hex(random_bytes(6)), PHP_EOL;
            echo "SERVICE_PASSWORD_$service=", bin2hex(random_bytes(16)), PHP_EOL;
        }
        echo "SERVICE_REALBASE64_64_PENPOT=", base64_encode(random_bytes(64)), PHP_EOL;
        echo "SERVICE_URL_FRONTEND_8080=http://frontend:8080", PHP_EOL;
    ' > "$work/.env"

    compose up -d --wait --wait-timeout 180
    compose exec -T penpot-backend curl -fsS -o /dev/null http://frontend:8080/
)

test_stack penpot
test_stack penpot-with-s3
