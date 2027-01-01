<?php

use App\Models\EnvironmentVariable;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\User;
use App\Services\TemplateUpdateChecker;
use Illuminate\Support\Facades\DB;

const WEB_COMPOSE = "services:\n  web:\n    image: 'grafana/grafana:11'\n    environment:\n      - SERVICE_URL_WEB_3000\n      - 'GF_SECURITY_ADMIN_PASSWORD=\${SERVICE_PASSWORD_GRAFANA}'\n    volumes:\n      - 'data:/var/lib/grafana'\n  db:\n    image: 'postgres:16'\n    environment:\n      - 'POSTGRES_USER=\${SERVICE_USER_POSTGRES}'\n      - 'POSTGRES_PASSWORD=\${SERVICE_PASSWORD_POSTGRES}'\nvolumes:\n  data: {}\n";
const WEB_SERVICE_ACCESS = ['owner', 'member', 'granted', 'writer', 'root', 'undecided'];

/** A service with an application, a database and variables. */
function webStack(array $service = [], array $app = [], array $database = [], bool $parts = true): Service
{
    $stack = Service::where('uuid', 'service-shop')->sole();
    $stack->forceFill(['docker_compose_raw' => WEB_COMPOSE, 'docker_compose' => WEB_COMPOSE, 'config_hash' => 'old', 'compose_parsing_version' => '5', 'updated_at' => '2026-01-01', ...$service])->saveQuietly();
    if (! $parts) {
        return $stack;
    }
    $web = (new ServiceApplication)->forceFill(['uuid' => 'part-web', 'service_id' => $stack->id, 'name' => 'web', 'image' => 'grafana/grafana:11', 'status' => 'running:healthy',
        'fqdn' => 'https://grafana.example.com', 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01', ...$app]);
    $web->saveQuietly();
    $db = (new ServiceDatabase)->forceFill(['uuid' => 'part-db', 'service_id' => $stack->id, 'name' => 'db', 'image' => 'postgres:16', 'status' => 'running:healthy',
        'created_at' => '2026-01-01', 'updated_at' => '2026-01-01', ...$database]);
    $db->saveQuietly();
    foreach (['SERVICE_PASSWORD_GRAFANA' => 'graf-secret', 'SERVICE_USER_POSTGRES' => 'shop', 'SERVICE_PASSWORD_POSTGRES' => 'pg-secret', 'POSTGRES_DB' => '$SERVICE_USER_POSTGRES'] as $key => $value) {
        webServiceVariable($stack, $key, $value);
    }

    return $stack;
}

function webServiceVariable(Service $stack, string $key, ?string $value): void
{
    EnvironmentVariable::withoutEvents(function () use ($stack, $key, $value) {
        $variable = $stack->environment_variables()->make(['key' => $key, 'value' => $value]);
        $variable->forceFill(['uuid' => 'variable-'.strtolower($key)])->save();
    });
}

/** "writer" is the user "granted" with write access to the service. */
function webServiceUser(string $user): string
{
    if ($user !== 'writer') {
        return $user;
    }
    DB::table('team_user')->where('user_id', User::where('email', 'granted@coolify.test')->value('id'))
        ->update(['access' => json_encode([['scope' => 'resource', 'uuid' => 'service-shop', 'levels' => ['read', 'write']]])]);

    return 'granted';
}

function webTemplate(string $compose, array $service = []): Service
{
    return webStack(['service_type' => 'uptime-kuma', 'docker_compose_raw' => $compose, 'template_reference_hash' => 'old', ...$service], parts: false);
}

const WEB_KUMA = "services:\n  uptime-kuma:\n    image: 'louislam/uptime-kuma:1'\n    environment:\n      - SERVICE_URL_UPTIMEKUMA_3001\n    volumes:\n      - 'uptime-kuma:/app/data'\n    restart: always\n";

describe('service template section', function () {
    it('has the same props for each access', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $service = webTemplate(WEB_KUMA);
            foreach ([1, 2] as $id) {
                DB::table('service_template_revisions')->insert(['id' => $id, 'service_id' => $service->id, 'docker_compose_raw' => "services: {a$id: {}}\n", 'template_reference_hash' => null,
                    'created_at' => "2026-0$id-02 03:04:05", 'updated_at' => '2026-03-01']);
            }
            $browser->login(webServiceUser($user));
            $browser->visit(WEB_SERVICE.'/template');
        });
    })->with(['owner', 'writer', 'root', 'undecided']);

    it('shows the Compose files only with write access', function (string $user, bool $readable) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $readable) {
            $service = webTemplate(WEB_KUMA.'# current-secret');
            DB::table('service_template_revisions')->insert(['service_id' => $service->id, 'docker_compose_raw' => WEB_KUMA.'# old-secret', 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
            $browser->onlyRefusals(! $readable)->login(webServiceUser($user));
            $page = $browser->get(WEB_SERVICE.'/template?ui=svelte');
            $seed = $browser->post(WEB_SERVICE.'/template/seed', ['accepted' => [0]], WEB_JSON);
            expect($page->status)->toBe(200)->and($page->body)->toContain('ServiceTemplate')
                ->and([str_contains($page->body, 'current-secret'), str_contains($page->body, 'old-secret'), $seed->status])->toBe([$readable, $readable, $readable ? 200 : 403]);
        });
    })->with([['owner', true], ['writer', true], ['member', false]]);

    it('has the same props for each template', function (?string $type, ?string $compose) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($type, $compose) {
            webTemplate((string) $compose, ['service_type' => $type]);
            $browser->login();
            $browser->visit(WEB_SERVICE.'/template');
        });
    })->with(['none' => [null, WEB_KUMA], 'unknown' => ['no-such', WEB_KUMA], 'empty' => ['uptime-kuma', ''], 'long' => ['plausible', WEB_KUMA], 'windows lines' => ['uptime-kuma', "services:\r\n  a: 1\r\n"]]);

    it('shows a current template', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $service = webTemplate(WEB_KUMA);
            $service->forceFill(['template_reference_hash' => TemplateUpdateChecker::currentHash('uptime-kuma')])->saveQuietly();
            $browser->login();
            $browser->visit(WEB_SERVICE.'/template');
        });
    });

    it('changes the Compose file', function (string $user, string $action, array $form, string $compose = WEB_KUMA) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $action, $form, $compose) {
            $service = webTemplate($compose);
            foreach (range(1, 6) as $id) {
                DB::table('service_template_revisions')->insert(['id' => $id, 'service_id' => $service->id, 'docker_compose_raw' => WEB_KUMA."# $id\n", 'template_reference_hash' => "h$id",
                    'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
            }
            DB::statement("select setval('service_template_revisions_id_seq', 100)");
            if (($form['reviewedHash'] ?? '') === 'current') {
                $form['reviewedHash'] = TemplateUpdateChecker::currentHash('uptime-kuma');
            }
            $browser->random(['encrypted'])->login(webServiceUser($user));
            $browser->post(WEB_SERVICE."/template/$action", $form, WEB_JSON);
        });
    })->with([
        'dismiss' => ['owner', 'dismiss', []], 'dismiss as member' => ['member', 'dismiss', []], 'dismiss as writer' => ['writer', 'dismiss', []],
        'seed' => ['owner', 'seed', []], 'seed of parts' => ['owner', 'seed', ['accepted' => [0]]], 'seed invalid' => ['owner', 'seed', ['accepted' => ['x', -1]]],
        'apply' => ['owner', 'apply', ['reviewedHash' => 'current', 'accepted' => [0, 1]]], 'apply nothing' => ['owner', 'apply', ['reviewedHash' => 'current']],
        'apply stale' => ['owner', 'apply', ['reviewedHash' => 'x', 'accepted' => [0]]], 'apply as member' => ['member', 'apply', ['accepted' => [0]]],
        'all' => ['owner', 'replace-all', ['reviewedHash' => 'current']], 'all stale' => ['owner', 'replace-all', []],
        'editor' => ['owner', 'apply-editor', ['reviewedHash' => 'current', 'content' => WEB_COMPOSE]], 'editor invalid' => ['owner', 'apply-editor', ['reviewedHash' => 'current', 'content' => "a: [<b>\n"]],
        'editor injection' => ['owner', 'apply-editor', ['reviewedHash' => 'current', 'content' => "services:\n  a:\n    image: x\n    volumes: ['/tmp/\$(id):/a']\n"]],
        'editor empty' => ['owner', 'apply-editor', ['reviewedHash' => 'current']],
        'restore' => ['owner', 'restore', ['revisionId' => 3]], 'restore missing' => ['owner', 'restore', ['revisionId' => 77]], 'restore invalid' => ['owner', 'restore', ['revisionId' => 'x']],
        'restore as member' => ['member', 'restore', ['revisionId' => 3]],
    ]);
});

describe('service configuration section', function () {
    // PHP reads the variables without an order. Without the indexes, PostgreSQL gives the order of the table, as Go does.
    beforeEach(fn () => DB::statement('ALTER ROLE CURRENT_USER SET enable_indexscan = off'));
    beforeEach(fn () => DB::statement('ALTER ROLE CURRENT_USER SET enable_bitmapscan = off'));
    afterEach(fn () => DB::statement('ALTER ROLE CURRENT_USER RESET ALL'));

    it('has the same props for each access', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $stack = webStack(database: ['is_public' => true, 'public_port' => 5433, 'human_name' => 'main data']);
            $stack->environment_variables()->where('key', 'SERVICE_PASSWORD_POSTGRES')->update(['is_shown_once' => true]);
            $browser->login(webServiceUser($user));
            $browser->visit(WEB_SERVICE);
        });
    })->with(WEB_SERVICE_ACCESS);

    it('has the same fields for each image', function (string $image, array $variables = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($image, $variables) {
            $stack = webStack(app: ['image' => $image]);
            foreach ($variables as $key => $value) {
                webServiceVariable($stack, $key, $value);
            }
            $browser->login();
            $browser->visit(WEB_SERVICE);
        });
    })->with([
        'loki' => ['grafana/loki:3'], 'grafana of a registry' => ['docker.io/grafana/grafana-oss:11'], 'grafana on localhost' => ['localhost/grafana/grafana'],
        'drizzle' => ['ghcr.io/drizzle-team/gateway:1'], 'minio' => ['minio/minio:1', ['MINIO_ROOT_USER' => 'root', 'SERVICE_PASSWORD_MINIO' => 'x']],
        'vaultwarden' => ['vaultwarden/server:1', ['DATABASE_URL' => '$SERVICE_USER_POSTGRES', 'SERVICE_PASSWORD_64_ADMIN' => 'x', 'SIGNUP_ALLOWED' => 'true']],
        'jean' => ['ghcr.io/coollabsio/jean-server:1', ['SERVICE_PASSWORD_64_JEAN' => 'x', 'JEAN_ALLOWED_ORIGINS' => null]], 'tolgee' => ['tolgee/tolgee', ['SERVICE_PASSWORD_TOLGEE' => 'x']],
        'ghost' => ['ghost:5', ['MAIL_OPTIONS_AUTH_PASS' => 'x', 'MAIL_OPTIONS_SERVICE' => 'Mailgun', 'MAIL_FROM' => 'a@example.com']],
        'other' => ['nginx:1', ['SERVICE_USER_ADMIN' => null, 'ADMIN_EMAIL' => 'a@example.com', 'SERVICE_PASSWORD_ADMIN' => 'x']], 'registry' => ['registry:2', ['SERVICE_USER_REGISTRY' => 'u']],
        'garage' => ['dxflrs/garage:v2', ['SERVICE_PASSWORD_GARAGE' => 'x', 'SERVICE_HEX_32_RPCSECRET' => 'y', 'GARAGE_RPC_SECRET' => 'z']], 'without an image' => [''],
    ]);

    it('has the same parts', function (array $app, array $database = [], array $service = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($app, $database, $service) {
            webStack($service, $app, $database);
            $browser->login();
            $browser->visit(WEB_SERVICE);
        });
    })->with([
        'unhealthy' => [['status' => 'running:unhealthy'], ['status' => 'running:unhealthy:excluded']],
        'stopped after the limit' => [['status' => 'exited:unhealthy', 'restart_limit_reached' => true, 'restart_count' => 7, 'max_restart_count' => 5], ['status' => 'starting:unknown']],
        'excluded' => [['status' => 'running:healthy:excluded', 'human_name' => 'my_grafana-app', 'description' => '<b>'], ['status' => 'exited:excluded', 'is_removed_from_compose' => true]],
        'ports' => [['fqdn' => 'https://a.example.com,https://b.example.com/x', 'domain_port_overrides' => ['https://a.example.com' => 3000], 'traefik_certificate_resolver' => 'dns']],
        'no domain' => [['fqdn' => null, 'traefik_certificate_resolver' => 'none', 'is_gzip_enabled' => false, 'image' => 'ghcr.io/x/pocketbase:1'], ['image' => 'redis:7', 'is_migrated' => true]],
        'old parser' => [['image' => 'minio/minio:1'], ['image' => 'mystery', 'custom_type' => 'mysql'], ['compose_parsing_version' => '2']],
        'locked' => [[], [], ['config_key' => 'grafana', 'service_type' => 'grafana', 'name' => 'grafana-abc']],
    ]);

    it('saves the service', function (string $user, array $form, array $ssh = [], array $service = [], array $server = []) {
        $fields = ['GF_SECURITY_ADMIN_USER' => 'admin', 'SERVICE_PASSWORD_GRAFANA' => 'graf', 'SERVICE_USER_POSTGRES' => 'shop', 'SERVICE_PASSWORD_POSTGRES' => 'pg', 'POSTGRES_DB' => 'shop'];
        $source = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $form, $ssh, $service, $server, $fields) {
            webStack($service);
            // The space of rows of an earlier test would change the order of the table.
            DB::statement('VACUUM FULL environment_variables');
            webServersWork($server);
            $browser->random(['fs_path_hash', 'config_hash'])->outside($ssh)->login(webServiceUser($user));
            if ($ssh !== []) {
                // Trusts the host key first, because PHP forgets a key that it saw in a transaction that failed.
                $browser->post(WEB_SERVICE.'/configuration/compose/validate', ['dockerComposeRaw' => WEB_COMPOSE], WEB_JSON);
            }
            $browser->post(WEB_SERVICE.'/configuration', ['name' => 'New name', 'description' => 'Text', 'dockerComposeRaw' => WEB_COMPOSE, 'connectToDockerNetwork' => true, ...$form, 'fields' => ($form['fields'] ?? []) + $fields], WEB_JSON);

            return Service::where('uuid', 'service-shop')->value('docker_compose_raw');
        });
        expect($source)->not->toContain('$(id)');
    })->with([
        'owner' => ['owner', ['fields' => ['SERVICE_USER_POSTGRES' => 'new', 'SERVICE_PASSWORD_GRAFANA' => 'p$w"d', 'UNKNOWN' => 'x', 'GF_SECURITY_ADMIN_USER' => 'admin']]],
        'member' => ['member', []], 'writer' => ['writer', ['fields' => ['SERVICE_USER_POSTGRES' => 'new']]], 'granted' => ['granted', []],
        'no name' => ['owner', ['name' => '']], 'bad name' => ['owner', ['name' => 'a<b>']], 'two errors' => ['owner', ['name' => 'a', 'description' => '<x>', 'dockerComposeRaw' => '']],
        'empty field' => ['owner', ['fields' => ['SERVICE_USER_POSTGRES' => '']]], 'compose change' => ['owner', ['dockerComposeRaw' => str_replace('grafana:11', 'grafana:12', WEB_COMPOSE)]],
        'injection' => ['owner', ['dockerComposeRaw' => "services:\n  a:\n    image: x\n    volumes: ['/tmp/\$(id):/a']\n"]], 'not YAML' => ['owner', ['dockerComposeRaw' => "a: [<b>\n"]],
        'refused by Docker' => ['owner', ['dockerComposeRaw' => str_replace('grafana:11', 'grafana:12', WEB_COMPOSE)], [['match' => 'docker compose', 'exit_code' => 15, 'stderr' => 'bad <file>']]],
        'write failure' => ['owner', [], [['match' => 'mkdir', 'exit_code' => 1, 'stderr' => 'disk full']]], 'without a hash' => ['owner', [], [], ['config_hash' => null]],
        'other user' => ['owner', [], [], [], ['user' => 'ubuntu']], 'network' => ['owner', ['connectToDockerNetwork' => 'off']],
    ]);

    it('does not keep a refused file of a service without a hash', function () {
        // An intended difference: PHP stores the refused file together with the first hash.
        inGo(function (LaravelGoWebBrowser $browser) {
            webStack(['config_hash' => null]);
            $browser->login();
            $reply = $browser->post(WEB_SERVICE.'/configuration', ['name' => 'New name', 'connectToDockerNetwork' => true, 'dockerComposeRaw' => "services:\n  a:\n    image: x\n    volumes: ['/tmp/\$(id):/a']\n",
                'fields' => ['GF_SECURITY_ADMIN_USER' => 'admin', 'SERVICE_PASSWORD_GRAFANA' => 'graf', 'SERVICE_USER_POSTGRES' => 'shop', 'SERVICE_PASSWORD_POSTGRES' => 'pg', 'POSTGRES_DB' => 'shop']], WEB_JSON);
            $service = Service::where('uuid', 'service-shop')->sole();
            expect($reply->body)->toContain('volume')->and($service->docker_compose_raw)->toBe(WEB_COMPOSE)->and($service->name)->not->toBe('New name');
        });
    });

    it('changes the switches', function (string $user, string $path, array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $path, $form) {
            webStack();
            $browser->login(webServiceUser($user));
            $browser->post(WEB_SERVICE."/configuration/$path", $form, WEB_JSON);
        });
    })->with([
        ['owner', 'network', ['connectToDockerNetwork' => true]], ['owner', 'network', []], ['member', 'network', ['connectToDockerNetwork' => true]], ['writer', 'network', ['connectToDockerNetwork' => '1']],
        ['owner', 'label-escape', ['isContainerLabelEscapeEnabled' => false]], ['owner', 'label-escape', ['isContainerLabelEscapeEnabled' => 'x']], ['granted', 'label-escape', ['isContainerLabelEscapeEnabled' => false]],
    ]);

    it('checks the Compose file on the server', function (string $user, mixed $source, array $ssh = [], array $server = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $source, $ssh, $server) {
            webStack();
            webServersWork($server);
            $browser->outside($ssh)->login($user);
            $browser->post(WEB_SERVICE.'/configuration/compose/validate', ['dockerComposeRaw' => $source], WEB_JSON);
        });
    })->with([
        'valid' => ['owner', WEB_COMPOSE], 'other user' => ['owner', WEB_COMPOSE, [], ['user' => 'ubuntu']], 'refused' => ['owner', WEB_COMPOSE, [['match' => 'docker compose', 'exit_code' => 15, 'stderr' => 'bad <file>']]],
        'not YAML' => ['owner', "a: [<b>\n"], 'list' => ['owner', ['x']], 'member' => ['member', WEB_COMPOSE],
    ]);
});

describe('parts of a service', function () {
    it('restarts a part', function (string $user, string $part, array $ssh = [], array $server = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $part, $ssh, $server) {
            webStack();
            webServersWork($server);
            $browser->outside($ssh)->login(webServiceUser($user));
            $browser->post(WEB_SERVICE."/configuration/stack/$part/restart", [], WEB_JSON);
        });
    })->with([
        ['owner', 'part-web'], ['owner', 'part-db'], ['owner', 'nothing'], ['member', 'part-web'], ['member', 'nothing'], ['writer', 'part-web'], ['granted', 'part-web'],
        ['owner', 'part-web', [['match' => 'docker restart', 'exit_code' => 1, 'stderr' => 'no <c>']]], ['owner', 'part-web', [], ['user' => 'ubuntu']],
    ]);

    it('saves a part', function (string $user, string $part, array $form, array $app = [], array $database = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $part, $form, $app, $database) {
            webStack(app: $app, database: $database);
            webApp(['fqdn' => 'https://shop.example.com']);
            $browser->login(webServiceUser($user));
            $browser->post(WEB_SERVICE."/configuration/stack/$part", $form, WEB_JSON);
        });
    })->with([
        'application' => ['owner', 'part-web', ['humanName' => 'Graphs', 'description' => 'Text', 'image' => 'grafana/grafana:12', 'excludeFromStatus' => true, 'maxRestartCount' => 3, 'isGzipEnabled' => false]],
        'nothing' => ['owner', 'part-web', []], 'without an image' => ['owner', 'part-web', ['image' => '']], 'bad values' => ['owner', 'part-web', ['excludeFromStatus' => 'x', 'maxRestartCount' => -1]],
        'resolver' => ['owner', 'part-web', ['certificateResolverMode' => 'custom', 'certificateResolverName' => 'dns']], 'no resolver' => ['owner', 'part-web', ['certificateResolverMode' => 'none']],
        'bad resolver' => ['owner', 'part-web', ['certificateResolverMode' => 'custom', 'certificateResolverName' => 'a b']], 'resolver name none' => ['owner', 'part-web', ['certificateResolverMode' => 'custom', 'certificateResolverName' => 'none']],
        'unknown resolver' => ['owner', 'part-web', ['certificateResolverMode' => 'x']], 'conflict' => ['owner', 'part-web', [], ['fqdn' => 'https://shop.example.com:3000']],
        'forced conflict' => ['owner', 'part-web', ['forceSaveDomains' => true], ['fqdn' => 'https://shop.example.com']], 'sslip' => ['owner', 'part-web', [], ['fqdn' => 'https://a.10.0.0.1.sslip.io']],
        'two domains' => ['owner', 'part-web', ['fqdn' => 'https://evil.example.com'], ['fqdn' => 'https://a.example.com,https://b.example.com', 'domain_port_overrides' => ['https://a.example.com' => 3000]]],
        'after the limit' => ['owner', 'part-web', ['maxRestartCount' => 9], ['restart_limit_reached' => true, 'max_restart_count' => 3]],
        'hidden conflict' => ['writer', 'part-web', [], ['fqdn' => 'https://shop.example.com']],
        'member' => ['member', 'part-web', []], 'writer' => ['writer', 'part-web', ['humanName' => 'W']], 'granted' => ['granted', 'part-web', []], 'missing' => ['owner', 'nothing', []],
        'database' => ['owner', 'part-db', ['humanName' => 'Data', 'publicPort' => '5433', 'isLogDrainEnabled' => true, 'image' => 'postgres:17']], 'database port' => ['owner', 'part-db', ['isPublic' => true]],
        'database bad port' => ['owner', 'part-db', ['publicPort' => 70000]], 'database as member' => ['member', 'part-db', []],
    ]);

    it('makes a database public and private', function (string $user, string $part, array $form, array $ssh = [], array $database = [], array $server = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $part, $form, $ssh, $database, $server) {
            webStack(database: $database);
            webServersWork($server);
            $browser->outside($ssh)->login(webServiceUser($user));
            $browser->post(WEB_SERVICE."/configuration/stack/$part/public-access", $form, WEB_JSON);
        });
    })->with([
        'public' => ['owner', 'part-db', ['isPublic' => true, 'publicPort' => 5433]], 'without a port' => ['owner', 'part-db', ['isPublic' => true]], 'stopped' => ['owner', 'part-db', ['isPublic' => true, 'publicPort' => 5433], [], ['status' => 'exited']],
        'private' => ['owner', 'part-db', ['isPublic' => false, 'publicPort' => 5433], [], ['is_public' => true, 'public_port' => 5433]], 'invalid' => ['owner', 'part-db', []],
        'port in use' => ['owner', 'part-db', ['isPublic' => true, 'publicPort' => 5433], [['match' => 'up -d', 'exit_code' => 1, 'stderr' => 'Bind for 0.0.0.0:5433 failed: port is already allocated']]],
        'start failure' => ['owner', 'part-db', ['isPublic' => true, 'publicPort' => 5433], [['match' => 'up -d', 'exit_code' => 1, 'stderr' => 'no <space>']]],
        'stop failure' => ['owner', 'part-db', ['isPublic' => false], [['match' => 'docker', 'exit_code' => 1, 'stderr' => 'no <c>']], ['is_public' => true, 'public_port' => 5433]],
        'application' => ['owner', 'part-web', ['isPublic' => true]], 'member' => ['member', 'part-db', ['isPublic' => true]], 'writer' => ['writer', 'part-db', ['isPublic' => true, 'publicPort' => 5433]],
        'other user' => ['owner', 'part-db', ['isPublic' => true, 'publicPort' => 5433], [], [], ['user' => 'ubuntu']],
    ]);

    it('deletes a part', function (string $user, string $part, ?string $password, array $ssh = [], array $server = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $part, $password, $ssh, $server) {
            webStack();
            webServersWork($server);
            $browser->outside($ssh)->login(webServiceUser($user));
            $browser->post(WEB_SERVICE."/configuration/stack/$part/delete", ['password' => $password], WEB_JSON);
        });
    })->with([
        'application' => ['owner', 'part-web', LARAVEL_GO_WEB_PASSWORD], 'database' => ['owner', 'part-db', LARAVEL_GO_WEB_PASSWORD], 'wrong password' => ['owner', 'part-web', 'x'], 'no password' => ['owner', 'part-web', null],
        'member' => ['member', 'part-web', LARAVEL_GO_WEB_PASSWORD], 'writer' => ['writer', 'part-web', LARAVEL_GO_WEB_PASSWORD], 'server failure' => ['owner', 'part-db', LARAVEL_GO_WEB_PASSWORD, [['match' => 'docker', 'exit_code' => 1, 'stderr' => 'x']]],
        'other user' => ['owner', 'part-db', LARAVEL_GO_WEB_PASSWORD, [], ['user' => 'ubuntu']],
    ]);

    it('converts a part', function (string $user, string $part, array $database = [], array $ssh = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $part, $database, $ssh) {
            webStack(database: $database);
            webServersWork();
            $browser->random(['uuid', 'service_database_uuid', 'service_application_uuid'])->outside($ssh)->login(webServiceUser($user));
            $browser->post(WEB_SERVICE."/configuration/stack/$part/convert", [], WEB_JSON);
        });
    })->with([
        'application' => ['owner', 'part-web'], 'database' => ['owner', 'part-db'], 'public database' => ['owner', 'part-db', ['is_public' => true, 'public_port' => 5433]], 'taken' => ['owner', 'part-web', ['name' => 'web']],
        'taken application' => ['owner', 'part-db', ['name' => 'web']], 'member' => ['member', 'part-db'], 'writer' => ['writer', 'part-web'],
        'proxy failure' => ['owner', 'part-db', ['is_public' => true], [['match' => 'docker', 'exit_code' => 1, 'stderr' => 'no <c>']]],
    ]);

    it('shows the proxy logs of a database', function (string $user, string $path, array $form, array $server = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $path, $form, $server) {
            webStack(database: ['is_public' => true, 'public_port' => 5433]);
            webServersWork($server);
            $browser->outside([['match' => 'docker logs', 'stdout' => "2026-05-01T10:00:00.000000000Z pg-secret connected\n2026-05-01T10:00:01.000000000Z token=abc", 'optional' => true]])->login(webServiceUser($user));
            $browser->post(WEB_SERVICE."/configuration/stack/$path", $form, WEB_JSON);
        });
    })->with([
        ['owner', 'part-db/proxy-logs', []], ['owner', 'part-db/proxy-logs', ['lines' => -1]], ['owner', 'part-db/proxy-logs', ['lines' => 'x', 'since' => '2026-05-01T10:00:00.000000000Z']], ['owner', 'part-db/proxy-logs', ['since' => '$(id)']],
        ['member', 'part-db/proxy-logs', []], ['owner', 'part-web/proxy-logs', []], ['writer', 'part-db/proxy-logs/copy', ['hide_secrets' => false]], ['owner', 'part-db/proxy-logs/copy', ['hide_secrets' => false]],
        ['owner', 'part-db/proxy-logs/copy', ['timestamps' => false, 'lines' => 5]], ['owner', 'part-db/proxy-logs/copy', ['hide_secrets' => 'x']], ['owner', 'part-db/proxy-logs/download', []], ['member', 'part-db/proxy-logs/download', []],
        ['owner', 'part-db/proxy-logs', [], ['user' => 'ubuntu']],
    ]);
});

describe('old pages of a service part', function () {
    it('open the general section', function (string $user, string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $path) {
            webStack();
            $browser->login(webServiceUser($user));
            $browser->setCookie('coolify_ui_stack', 'svelte');
            $browser->get(WEB_SERVICE.$path);
            $browser->get(WEB_SERVICE."$path?ui=svelte");
            $browser->visit(WEB_SERVICE.$path);
        });
    })->with(WEB_SERVICE_ACCESS)->with(['/part-web', '/part-db', '/none', '/part-web/advanced']);
});
