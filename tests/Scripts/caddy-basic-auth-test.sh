#!/usr/bin/env bash
# Run the actual proxy and Caddy parsers without adding Go to the PHP test suite.
set -euo pipefail
cd "$(dirname "$0")/../.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cat > "$work/go.mod" <<'MOD'
module caddytest
go 1.26
require github.com/lucaslorentz/caddy-docker-proxy/v2 v2.13.1
MOD
cat > "$work/main.go" <<'GO'
package main

import (
    "encoding/json"
    "log"
    "os"
    "strings"

    "github.com/caddyserver/caddy/v2"
    "github.com/caddyserver/caddy/v2/caddyconfig/caddyfile"
    proxy "github.com/lucaslorentz/caddy-docker-proxy/v2/caddyfile"
)

func main() {
    var labels map[string]string
    if err := json.NewDecoder(os.Stdin).Decode(&labels); err != nil {
        log.Fatal(err)
    }
    for user, label := range labels {
        key, value, _ := strings.Cut(label, "=")
        config, err := proxy.FromLabels(map[string]string{"caddy_0": "example.com", key: value}, nil, nil)
        if err != nil {
            log.Printf("%q: %v", user, err)
            continue
        }
        rendered, logs := proxy.Process(config.Marshal())
        blocks, err := caddyfile.Parse("Caddyfile", rendered)
        if err != nil || len(blocks) != 1 || len(blocks[0].Segments) != 1 {
            log.Printf("%q: %v %s", user, err, logs)
            continue
        }
        tokens := blocks[0].Segments[0]
        // The basic_auth handler replaces the placeholders of a username when it loads the configuration.
        if len(tokens) != 5 || caddy.NewReplacer().ReplaceAll(tokens[2].Text, "") != user || !strings.HasPrefix(tokens[3].Text, "$2y$04$") {
            log.Printf("%q: unexpected tokens %v", user, tokens)
            continue
        }
        delete(labels, user)
    }
    if len(labels) != 0 {
        os.Exit(1)
    }
}
GO
php <<'PHP' | (cd "$work" && go run -mod=mod .)
<?php
require 'vendor/autoload.php';
$app = require 'bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

foreach (['a={{', 'a.\\', 'demo@example.com', 'a. "b', 'a. b\\', 'a={{.}}', 'demo{user}', '{b}', '{http.request.host}', 'a.}', 'demo\\', '{a}\\', 'a"b\\', 'a\\\\'] as $username) {
    $labels = fqdnLabelsForCaddy('coolify', 'app', collect(['https://example.com']),
        is_http_basic_auth_enabled: true,
        http_basic_auth_username: $username,
        http_basic_auth_password: 'secret',
        supports_basic_auth_directive: true,
        http_basic_auth_bcrypt_cost: 4,
    );
    $cases[$username] = $labels->first(fn ($label) => str_starts_with($label, 'caddy_0.basic_auth.'));
}
echo json_encode($cases, JSON_THROW_ON_ERROR);
PHP
