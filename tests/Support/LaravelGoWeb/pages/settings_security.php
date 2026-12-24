<?php

use App\Models\CloudInitScript;
use App\Models\CloudProviderToken;
use App\Models\DnsProviderZone;
use App\Models\IntegrationToken;
use App\Models\PersonalAccessToken;
use App\Models\PrivateKey;
use App\Models\TrustedPublisher;
use App\Models\User;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use phpseclib3\Crypt\DSA;
use phpseclib3\Crypt\EC;
use phpseclib3\Crypt\RSA;

function webTeam(string $name = 'Bakery'): int
{
    return DB::table('teams')->where('name', $name)->value('id');
}

/** Sends a form as fetch() of the Svelte pages does, for an action with a JSON answer. */
function jsonForm(LaravelGoWebBrowser $browser, string $path, array $form = [], string $method = 'POST'): LaravelGoWebReply
{
    return $browser->send($method, $path, $form, ['Accept' => 'application/json', 'X-Requested-With' => 'XMLHttpRequest', 'Content-Type' => 'application/json',
        'X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP'] ?? ''), 'Referer' => LaravelGoWebLab::ORIGIN.'/security/api-tokens?ui=svelte']);
}

/** Rows of the session team and one row of another team for each kind of record. */
function securityRows(): void
{
    $script = fn (string $uuid, string $team, string $content, string $created): CloudInitScript => CloudInitScript::forceCreate(['uuid' => $uuid, 'team_id' => webTeam($team), 'name' => "Script <$uuid>", 'script' => $content, 'created_at' => $created, 'updated_at' => $created]);
    $script('script-old', 'Bakery', "#cloud-config\npackages: [curl]", '2026-01-02 03:04:05');
    $script('script-new', 'Bakery', "#!/bin/sh\necho \"é\"", '2026-02-02 03:04:05');
    $script('script-foreign', 'Garage', '#!/bin/sh', '2026-02-02 03:04:05');

    $cloud = fn (string $uuid, string $team, string $provider): CloudProviderToken => CloudProviderToken::forceCreate(['uuid' => $uuid, 'team_id' => webTeam($team), 'provider' => $provider, 'token' => "$uuid-secret", 'name' => "Token $uuid", 'description' => 'About & more', 'created_at' => '2026-01-02 03:04:05']);
    foreach (['hetzner', 'digitalocean', 'vultr', 'hostinger'] as $provider) {
        $cloud("cloud-$provider", 'Bakery', $provider);
    }
    $used = $cloud('cloud-used', 'Bakery', 'hetzner');
    $cloud('cloud-foreign', 'Garage', 'hetzner');
    DB::table('servers')->where('name', 'node 2')->update(['cloud_provider_token_id' => $used->id]);
    DB::table('servers')->where('name', 'Internal')->update(['cloud_provider_token_id' => $used->id, 'deleted_at' => now()]);

    $integration = fn (string $uuid, string $provider, ?array $metadata = null, array $capabilities = ['secrets'], string $team = 'Bakery'): IntegrationToken => IntegrationToken::forceCreate(['uuid' => $uuid, 'team_id' => webTeam($team),
        'provider' => $provider, 'name' => "Token $uuid", 'token' => $provider === 'doppler' ? 'dp.st.stored' : 'stored-secret', 'capabilities' => $capabilities, 'metadata' => $metadata,
        'created_at' => '2026-01-01 00:00:'.str_pad((string) (crc32($uuid) % 60), 2, '0', STR_PAD_LEFT)]);
    $cloudflare = $integration('int-cloudflare', 'cloudflare', ['zones_synced_at' => '2026-01-01T00:00:00+00:00', 'proxied_dns' => true], ['dns']);
    $integration('int-hetzner', 'hetzner', ['automatic_dns' => false], ['dns']);
    $integration('int-doppler', 'doppler');
    $integration('int-infisical', 'infisical', ['base_url' => 'https://app.infisical.com', 'client_id' => 'client', 'timeout' => 7]);
    $integration('int-vault', 'vault', ['namespace' => 'team', 'base_url' => 'https://user:pass@vault.sslip.io:8200/v?x=1', 'old' => 'kept']);
    $integration('int-foreign', 'cloudflare', null, ['dns'], 'Garage');
    foreach (['used.example', 'gone.example'] as $zone) {
        DnsProviderZone::forceCreate(['uuid' => "zone-$zone", 'integration_token_id' => $cloudflare->id, 'provider_zone_id' => $zone, 'name' => $zone, 'account_name' => 'Acme']);
    }
    // PHP lists the cloud tokens in their order in the table: a changed row must get its place after the others in both runs.
    DB::unprepared('CLUSTER cloud_provider_tokens USING cloud_provider_tokens_pkey');
}

function integrationReplies(int $status = 200): array
{
    $zone = ['id' => 'zone-a', 'name' => 'A.example', 'account' => ['id' => 'account', 'name' => 'Acme']];
    $zones = ['success' => true, 'result' => [$zone], 'result_info' => ['total_pages' => 1]];

    return [
        ['match' => '/user/tokens/verify', 'status' => $status, 'body' => ['success' => true, 'result' => ['status' => 'active']]], ['match' => 'cloudflare.com/client/v4/zones?', 'status' => $status, 'body' => $zones],
        ['match' => '/dns_records', 'status' => $status, 'body' => ['ok' => true]], ['match' => '/cfd_tunnel', 'status' => $status, 'body' => ['ok' => true]],
        ['match' => 'api.hetzner.cloud', 'status' => $status, 'body' => ['zones' => [['id' => 42, 'name' => 'Hetz.example']], 'meta' => ['pagination' => ['next_page' => null]]]],
        ['match' => 'api.digitalocean.com', 'status' => $status, 'body' => ['domains' => [['name' => 'ocean.example']]]],
        ['match' => 'api.doppler.com', 'status' => $status, 'body' => ['ok' => true]], ['match' => 'universal-auth/login', 'status' => $status, 'body' => ['accessToken' => 'x']],
        ['match' => 'lookup-self', 'status' => $status, 'body' => ['data' => []]],
    ];
}

describe('security pages', function () {
    it('open for each kind of user', function (string $user, string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $path) {
            securityRows();
            $user === 'guest' || $browser->login($user);
            $browser->visit($path);
        });
    })->with(['owner', 'member', 'granted', 'root', 'guest'])->with([
        '/security/cloud-init-scripts', '/security/cloud-init-scripts/script-new', '/security/cloud-init-scripts/script-foreign', '/security/cloud-tokens', '/security/cloud-tokens/cloud-vultr',
        '/security/cloud-tokens/cloud-foreign', '/security/integration-tokens', '/security/private-key', '/security/api-tokens', '/security/private-key/x',
    ]);

    it('refuse forms of members and of other teams', function (string $user, string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $path) {
            securityRows();
            $browser->login($user);
            $form = ['name' => 'x', 'script' => '#!/bin/sh', 'teamId' => webTeam(), 'provider' => 'hetzner', 'token' => 'x', 'capabilities' => ['dns']];
            inertiaForm($browser, "/security/$path", $form, page: '/security/private-key');
            jsonForm($browser, "/security/$path", $form);
        });
    })->with(['member', 'granted', 'owner'])->with([
        'cloud-init-scripts/script-foreign', 'cloud-init-scripts/script-foreign/delete', 'cloud-tokens/cloud-foreign', 'cloud-tokens/cloud-foreign/validate', 'cloud-tokens/cloud-foreign/delete',
        'integration-tokens/int-foreign', 'integration-tokens/int-foreign/zones', 'integration-tokens/int-foreign/delete',
    ]);

    it('refuse forms of members', function (string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($path) {
            securityRows();
            $browser->login('member');
            inertiaForm($browser, "/security/$path", ['name' => 'x', 'script' => '#!/bin/sh', 'teamId' => webTeam(), 'provider' => 'hetzner', 'token' => 'x', 'capabilities' => ['dns'], 'metadata' => []], page: '/security/private-key');
        });
    })->with(['cloud-init-scripts', 'cloud-init-scripts/script-new', 'cloud-init-scripts/script-new/delete', 'cloud-tokens', 'cloud-tokens/cloud-vultr', 'cloud-tokens/cloud-vultr/validate', 'cloud-tokens/cloud-vultr/delete',
        'integration-tokens', 'integration-tokens/int-vault', 'integration-tokens/int-vault/zones', 'integration-tokens/int-vault/delete']);
});

describe('security scripts', function () {
    it('are created and changed', function (string $path, array $form, bool $list = true) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($path, $form, $list) {
            securityRows();
            DB::table('cloud_init_scripts')->where('uuid', 'script-old')->update(['uuid' => null]);
            $browser->login();
            inertiaForm($browser, "/security/cloud-init-scripts$path", ['teamId' => webTeam(), ...$list ? ['from' => 'list'] : [], ...$form], page: '/security/cloud-init-scripts');
        });
    })->with(['', '/script-new'])->with([
        [['name' => 'New <b>', 'script' => "#cloud-config\nruncmd:\n  - ls"]], [['name' => 'Plain', 'script' => "#!/bin/bash\nls"], false], [[]], [['name' => str_repeat('x', 256), 'script' => ['x']], false],
        [['name' => 5, 'script' => 'a: b: c']], [['name' => 'x', 'script' => "#cloud-config\na: [b"]], [['name' => 'x', 'script' => 'ls', 'teamId' => 999]],
        [['name' => 'Script <script-new>', 'script' => "#!/bin/sh\necho \"é\""]],
    ]);

    it('are deleted', function (array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form) {
            securityRows();
            $browser->login();
            jsonForm($browser, '/security/cloud-init-scripts/script-new/delete', $form);
            $browser->visit('/security/cloud-init-scripts');
        });
    })->with([[[]], [['from' => 'list']]]);
});

describe('security cloud tokens', function () {
    it('are created', function (array $form, array $http = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form, $http) {
            $browser->login();
            $browser->outside(http: $http);
            inertiaForm($browser, '/security/cloud-tokens', ['teamId' => webTeam(), ...$form], page: '/security/cloud-tokens');
        });
    })->with(function () {
        $form = ['provider' => 'hetzner', 'token' => ' secret ', 'name' => 'New', 'description' => ' About '];

        return [
            [$form, [['match' => 'hetzner', 'body' => []]]], [[...$form, 'provider' => 'digitalocean'], [['match' => 'digitalocean', 'body' => []]]], [[...$form, 'provider' => 'vultr', 'description' => null], [['match' => 'vultr', 'body' => []]]],
            [[...$form, 'provider' => 'hostinger'], [['match' => 'hostinger', 'body' => []]]], [$form, [['match' => 'hetzner', 'status' => 401]]], [$form, [['match' => 'hetzner', 'error' => 'timeout']]],
            [[]], [['provider' => 'x', 'token' => ['x'], 'name' => str_repeat('x', 256), 'description' => str_repeat('x', 1001)]], [[...$form, 'teamId' => null]],
        ];
    });

    it('are changed, checked and deleted', function (string $token, array $http = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($token, $http) {
            securityRows();
            $browser->login();
            $browser->outside(http: $http);
            $page = '/security/cloud-tokens';
            foreach ([['name' => 'Changed', 'description' => " \t"], ['name' => 'List', 'description' => ' x ', 'from' => 'list'], [], ['description' => ['x'], 'from' => 'list']] as $form) {
                inertiaForm($browser, "$page/$token", $form, page: isset($form['from']) ? $page : "$page/$token");
            }
            jsonForm($browser, "$page/$token/validate");
            jsonForm($browser, "$page/$token/delete", $token === 'cloud-vultr' ? ['from' => 'list'] : []);
            $browser->visit($page);
        });
    })->with([['cloud-hetzner', [['match' => 'hetzner', 'body' => []]]], ['cloud-digitalocean', [['match' => 'digitalocean', 'status' => 401]]], ['cloud-vultr', [['match' => 'vultr', 'error' => 'timeout']]],
        ['cloud-hostinger', [['match' => 'hostinger', 'body' => []]]], ['cloud-used', [['match' => 'hetzner', 'body' => []]]]]);
});

describe('security integration tokens', function () {
    it('are created', function (array $form, array $http = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form, $http) {
            $browser->login();
            $browser->outside(http: $http ?: array_map(fn (array $reply): array => [...$reply, 'optional' => true], integrationReplies()));
            inertiaForm($browser, '/security/integration-tokens', ['teamId' => webTeam(), 'name' => 'New', 'token' => 'secret', 'automaticDns' => true, 'proxiedDns' => false, ...$form], page: '/security/integration-tokens');
        });
    })->with(function () {
        $vault = ['provider' => 'vault', 'capabilities' => ['secrets'], 'metadata' => ['base_url' => 'https://vault.sslip.io', 'namespace' => 'a', 'client_id' => 'ignored', 'timeout' => 30]];
        $dns = fn (string $provider, array ...$more): array => ['provider' => $provider, 'capabilities' => ['dns'], ...array_merge(...$more, ...[[]])];
        $refused = array_map(fn (array $reply): array => [...$reply, 'optional' => true], integrationReplies(401));

        return [
            [$dns('cloudflare')], [[...$dns('cloudflare'), 'capabilities' => ['tunnel', 'dns'], 'automaticDns' => false, 'proxiedDns' => 'on']], [$dns('hetzner', ['automaticDns' => false, 'proxiedDns' => true])], [$dns('digitalocean')],
            [['provider' => 'doppler', 'token' => 'dp.st.x', 'capabilities' => ['secrets'], 'metadata' => ['base_url' => 'https://x.sslip.io']]], [$vault], [['metadata' => ['base_url' => 'https://vault.sslip.io', 'namespace' => null]] + $vault],
            [['provider' => 'infisical', 'capabilities' => ['secrets'], 'metadata' => ['base_url' => 'https://infisical.sslip.io', 'client_id' => 'me', 'timeout' => '']]],
            [$dns('cloudflare'), $refused], [$dns('hetzner'), $refused], [$dns('digitalocean'), $refused], [['provider' => 'doppler', 'token' => 'dp.sa.x', 'capabilities' => ['secrets']], $refused], [$vault, $refused],
            [$dns('cloudflare'), [['match' => 'https', 'error' => 'connect']]], [$dns('hetzner'), [['match' => 'https', 'error' => 'timeout']]],
            [['metadata' => ['base_url' => 'http://10.0.0.1']] + $vault], [['metadata' => ['base_url' => 'ftp://x', 'timeout' => 301, 'namespace' => ['x']]] + $vault], [['provider' => 'infisical', 'capabilities' => ['secrets'], 'metadata' => 'x']],
            [['provider' => 'doppler', 'capabilities' => ['secrets']]], [[...$dns('cloudflare'), 'capabilities' => ['tunnel']]], [[...$dns('hetzner'), 'capabilities' => ['dns', 'tunnel']]], [['provider' => ['x'], 'capabilities' => []]],
            [['provider' => 'x', 'capabilities' => 'dns', 'name' => str_repeat('x', 256), 'token' => null]], [[...$dns('cloudflare'), 'teamId' => 999]],
        ];
    });

    it('are changed', function (string $token, array $form, array $http = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($token, $form, $http) {
            securityRows();
            $browser->login();
            $browser->outside(http: $http ?: array_map(fn (array $reply): array => [...$reply, 'optional' => true], integrationReplies()));
            inertiaForm($browser, "/security/integration-tokens/$token", ['name' => 'Changed', 'newToken' => null, 'automaticDns' => true, 'proxiedDns' => true, ...$form], page: '/security/integration-tokens');
        });
    })->with(function () {
        $vault = ['capabilities' => ['secrets'], 'metadata' => ['base_url' => 'https://vault.sslip.io:8200/v?x=1', 'namespace' => 'team']];
        $infisical = ['capabilities' => ['secrets'], 'metadata' => ['base_url' => 'https://app.infisical.com', 'client_id' => 'client', 'timeout' => '7']];

        return [
            ['int-cloudflare', ['capabilities' => ['dns']]], ['int-cloudflare', ['capabilities' => ['dns', 'tunnel']]], ['int-cloudflare', ['capabilities' => ['dns'], 'newToken' => 'new']], ['int-cloudflare', ['capabilities' => ['dns'], 'proxiedDns' => false, 'automaticDns' => false]],
            ['int-hetzner', ['capabilities' => ['dns']]], ['int-doppler', ['capabilities' => ['secrets'], 'newToken' => 'dp.sa.new']], ['int-doppler', ['capabilities' => ['secrets'], 'newToken' => 'x']],
            ['int-vault', $vault], ['int-vault', ['metadata' => ['base_url' => 'https://vault.sslip.io']] + $vault], ['int-vault', ['metadata' => ['base_url' => 'https://vault.sslip.io', 'timeout' => 5], 'newToken' => 'new'] + $vault],
            ['int-vault', ['metadata' => ['base_url' => 'http://10.0.0.1'], 'newToken' => 'new'] + $vault], ['int-infisical', $infisical], ['int-infisical', ['metadata' => ['base_url' => 'https://app.infisical.com', 'client_id' => 'other']] + $infisical],
            ['int-infisical', ['newToken' => 'new'] + $infisical, [['match' => 'universal-auth/login', 'status' => 500]]], ['int-hetzner', ['capabilities' => ['dns'], 'newToken' => 'new'], [['match' => 'https', 'error' => 'connect']]],
            ['int-vault', ['name' => null, 'newToken' => ['x'], 'capabilities' => [], 'metadata' => ['base_url' => 'x']]], ['int-cloudflare', ['capabilities' => ['tunnel'], 'name' => ['x']]],
        ];
    });

    it('refresh their zones and are deleted', function (string $token, bool $managed = false, array $http = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($token, $managed, $http) {
            securityRows();
            $managed && DB::table('managed_dns_records')->insert(['uuid' => 'record', 'team_id' => webTeam(), 'integration_token_id' => DB::table('integration_tokens')->where('uuid', $token)->value('id'),
                'dns_provider_zone_id' => DB::table('dns_provider_zones')->where('name', 'used.example')->value('id'), 'provider_record_id' => 'r', 'type' => 'A', 'name' => 'x.used.example', 'content' => '1.2.3.4', 'created_at' => now(), 'updated_at' => now()]);
            $browser->login();
            $browser->outside(http: $http ?: array_map(fn (array $reply): array => [...$reply, 'optional' => true], integrationReplies()));
            inertiaForm($browser, "/security/integration-tokens/$token/zones", page: '/security/integration-tokens');
            jsonForm($browser, "/security/integration-tokens/$token/delete");
            $browser->visit('/security/integration-tokens');
        });
    })->with([['int-cloudflare'], ['int-cloudflare', true], ['int-hetzner'], ['int-vault'], ['int-hetzner', false, [['match' => 'api.hetzner.cloud', 'status' => 403]]]]);
});

/** API tokens and publishers of the owner, and tokens that the page must not show. */
function apiTokenRows(): void
{
    $token = fn (int $id, string $user, string $team, array $values = []) => PersonalAccessToken::forceCreate(['id' => $id, 'tokenable_type' => User::class, 'tokenable_id' => User::firstWhere('name', $user)->id, 'team_id' => (string) webTeam($team),
        'name' => "Token $id", 'token' => hash('sha256', "secret-$id"), 'abilities' => ['read'], 'created_at' => "2026-01-01 00:00:$id", 'updated_at' => '2026-01-01 00:00:00', ...$values]);
    $scope = fn (string $scope, string $uuid): array => ['scope' => $scope, 'uuid' => $uuid];
    $token(11, 'owner', 'Bakery', ['abilities' => ['write', 'read'], 'last_used_at' => now()->subDays(3), 'expires_at' => now()->addDays(5), 'api_token_expiration_warning_sent_at' => now()]);
    $token(12, 'owner', 'Bakery', ['paused_at' => now(), 'expires_at' => '2026-01-05 00:00:00', 'abilities' => ['root'], 'scopes' => [$scope('environment', 'env-staging'), $scope('project', 'project-blog'), $scope('resource', 'app-shop'), $scope('resource', 'gone')]]);
    $token(13, 'owner', 'Bakery', ['abilities' => ['terminal'], 'expires_at' => now()->addDays(30), 'scopes' => [$scope('server', DB::table('servers')->where('name', 'node 2')->value('uuid'))]]);
    $token(14, 'owner', 'Garage');
    $token(15, 'member', 'Bakery');
    $token(16, 'granted', 'Bakery', ['scopes' => [$scope('resource', 'app-shop'), $scope('project', 'project-blog')]]);
    $publisher = fn (int $id, string $user, string $team, array $values = []) => TrustedPublisher::forceCreate(['id' => $id, 'uuid' => "publisher-$id", 'user_id' => User::firstWhere('name', $user)->id, 'team_id' => webTeam($team), 'name' => "CI $id",
        'issuer' => TrustedPublisher::GITHUB_ISSUER, 'audience' => 'coolify', 'subject' => 'repo:a/b:*', 'abilities' => ['deploy'], 'token_ttl_minutes' => 15, ...$values]);
    $publisher(21, 'owner', 'Bakery', ['claims' => ['ref' => 'main', 'environment' => 'prod'], 'scopes' => [$scope('project', 'project-shop')], 'last_used_at' => now()->subHour()]);
    $publisher(22, 'owner', 'Bakery');
    $publisher(23, 'owner', 'Garage');
    $publisher(24, 'member', 'Bakery');
    foreach ([[31, 21, 5], [32, 21, -5], [33, 22, 5], [34, 22, 5]] as [$id, $publisherId, $minutes]) {
        $token($id, 'owner', 'Bakery', ['trusted_publisher_id' => $publisherId, 'expires_at' => now()->addMinutes($minutes)]);
    }
}

describe('security API tokens', function () {
    it('are listed', function (string $user, array $settings = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $settings) {
            apiTokenRows();
            instanceSettingsRow($settings);
            $browser->login($user);
            $browser->visit('/security/api-tokens');
        });
    })->with([['owner'], ['member', ['is_api_enabled' => true, 'fqdn' => 'https://coolify.sslip.io']], ['granted', ['public_ipv4' => '1.2.3.4', 'is_wire_navigate_enabled' => false]], ['root', ['is_api_enabled' => false, 'public_ipv6' => '::1']]]);

    it('are created', function (array $form, string $user = 'owner') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form, $user) {
            $browser->random(['token']);
            $browser->login($user);
            jsonForm($browser, '/security/api-tokens', $form);
            $browser->visit('/security/api-tokens');
        });
    })->with(function () {
        $form = ['description' => 'My <token>', 'expiresInDays' => '30', 'permissions' => ['write', 'read'], 'scopeMode' => 'team', 'selectedScopes' => []];
        $scoped = fn (string ...$scopes): array => [...$form, 'permissions' => ['read'], 'scopeMode' => 'selected', 'selectedScopes' => $scopes];

        return [
            [$form], [[...$form, 'expiresInDays' => null]], [[...$form, 'expiresInDays' => 365]], [[...$form, 'permissions' => ['terminal'], 'expiresInDays' => null]], [[...$form, 'permissions' => ['terminal'], 'expiresInDays' => 7]], [[...$form, 'permissions' => ['terminal'], 'expiresInDays' => 365]],
            [[...$form, 'permissions' => ['terminal', 'read']]], [[...$form, 'permissions' => ['write:sensitive', 'delete', 'deploy', 'root', 'read:sensitive']]], [[]], [[...$form, 'description' => 'ab', 'expiresInDays' => 5, 'permissions' => ['x', ['y']], 'scopeMode' => 'x']],
            [[...$form, 'description' => str_repeat('x', 256), 'expiresInDays' => 'keep', 'permissions' => 'read']], [$scoped()], [$scoped('project:project-shop', 'environment:env-staging', 'resource:app-shop', 'resource:service-blog', 'project:project-shop')], [$scoped('x:y')], [$scoped('project:project-cars')],
            [$scoped('environment:env-cars')], [$scoped('resource:nothing')], [$scoped('server:nothing')], [$form, 'member'], [[...$form, 'permissions' => ['read']], 'member'], [[...$form, 'permissions' => ['write:sensitive']], 'member'], [[...$form, 'permissions' => ['terminal']], 'member'],
            [[...$form, 'permissions' => ['read']], 'granted'], [$scoped('resource:app-shop'), 'granted'], [$scoped('environment:env-staging'), 'granted'], [['permissions' => ['write']] + $scoped('environment:env-staging'), 'granted'], [['permissions' => ['write']] + $scoped('resource:app-shop'), 'granted'],
            [$scoped('server:x'), 'granted'], [$scoped('project:project-cars'), 'granted'], [$scoped('project:project-shop'), 'granted'],
        ];
    });

    it('are limited to servers', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $browser->random(['token']);
            $browser->login($user);
            $uuid = fn (string $name): string => 'server:'.DB::table('servers')->where('name', $name)->value('uuid');
            foreach (['node 2', 'Foreign'] as $name) {
                jsonForm($browser, '/security/api-tokens', ['description' => 'Server', 'permissions' => ['read'], 'scopeMode' => 'selected', 'selectedScopes' => [$uuid($name)]]);
            }
            $browser->visit('/security/api-tokens');
        });
    })->with(['owner', 'member', 'granted']);

    it('are changed', function (int $id, array $form, string $user = 'owner') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($id, $form, $user) {
            apiTokenRows();
            $browser->login($user);
            jsonForm($browser, "/security/api-tokens/$id", ['description' => 'Changed', 'expiresInDays' => 'keep', 'permissions' => ['read'], 'scopeMode' => 'team', ...$form]);
        });
    })->with([[11, []], [11, ['expiresInDays' => null]], [11, ['expiresInDays' => '60', 'permissions' => ['deploy']]], [11, ['permissions' => ['terminal']]], [12, ['permissions' => ['terminal']]], [13, ['permissions' => ['terminal'], 'expiresInDays' => 365]],
        [12, ['scopeMode' => 'selected', 'selectedScopes' => ['project:project-shop']]], [11, ['description' => null]], [11, ['permissions' => ['root', 'terminal']]], [14, []], [15, []], [999, []], [15, ['permissions' => ['write']], 'member'], [15, [], 'member']]);

    it('are paused, rolled and revoked', function (int $id, string $user = 'owner') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($id, $user) {
            apiTokenRows();
            $browser->random(['token']);
            $browser->login($user);
            foreach ([['pause', ['paused' => true]], ['pause', ['paused' => true]], ['pause', ['paused' => false]], ['pause', []], ['roll', []], ['revoke', []], ['revoke', []]] as [$action, $form]) {
                jsonForm($browser, "/security/api-tokens/$id/$action", $form);
            }
        });
    })->with([[11], [12], [14], [15], [15, 'member'], [31]]);

    it('of trusted publishers are set up and removed', function (array $form, string $user = 'owner') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form, $user) {
            apiTokenRows();
            $browser->login($user);
            jsonForm($browser, '/security/api-tokens/publishers', $form);
            foreach ([21, 21, 22, 23, 24] as $id) {
                jsonForm($browser, "/security/api-tokens/publishers/$id/delete");
            }
            $browser->visit('/security/api-tokens');
        });
    })->with(function () {
        $form = ['description' => 'CI', 'permissions' => ['deploy', 'read'], 'scopeMode' => 'team', 'selectedScopes' => [], 'issuerPreset' => 'github', 'audience' => 'coolify', 'subject' => 'repo:a/b:*', 'claims' => null, 'tokenTtlMinutes' => 15];
        $form['description'] = 'CI workflow';

        return [
            [$form], [[...$form, 'issuerPreset' => 'gitlab', 'claims' => "ref = main\r\n\n environment=a=b", 'tokenTtlMinutes' => '60', 'expiresInDays' => 5]], [[...$form, 'issuerPreset' => 'custom', 'customIssuer' => 'https://issuer.sslip.io']],
            [[...$form, 'issuerPreset' => 'custom', 'customIssuer' => 'https://10.0.0.1']], [[...$form, 'issuerPreset' => 'custom', 'customIssuer' => 'http://x.sslip.io']], [[...$form, 'issuerPreset' => 'custom']], [[...$form, 'claims' => 'sub=x']], [[...$form, 'claims' => "a b=c\nx=y"]], [[...$form, 'claims' => 'ref']],
            [[...$form, 'permissions' => ['root']]], [[...$form, 'permissions' => ['terminal']]], [[...$form, 'subject' => '**', 'audience' => null, 'tokenTtlMinutes' => 61, 'issuerPreset' => 'x', 'claims' => ['x']]], [[]],
            [[...$form, 'scopeMode' => 'selected', 'selectedScopes' => ['project:project-shop']]], [$form, 'member'], [[...$form, 'permissions' => ['read']], 'member'],
        ];
    });
});

/** @return array<string, string> */
function privateKeyTexts(): array
{
    static $keys;

    return $keys ??= ['ed' => EC::createKey('Ed25519')->toString('OpenSSH'), 'rsa' => RSA::createKey(2048)->toString('PKCS1'), 'new' => EC::createKey('Ed25519')->toString('OpenSSH'), 'github' => RSA::createKey(2048)->toString('PKCS1'),
        'foreign' => EC::createKey('Ed25519')->toString('OpenSSH'), 'spare' => EC::createKey('nistp256')->toString('OpenSSH'), 'dsa' => DSA::createKey(1024, 160)->toString('PKCS1')];
}

/** Keys of the session team: used by a server and an application, used only by a GitHub App, and not used. */
function privateKeyRows(): void
{
    $key = fn (string $uuid, string $text, string $team = 'Bakery'): int => PrivateKey::withoutEvents(fn () => PrivateKey::forceCreate(['uuid' => $uuid, 'name' => "Key $uuid", 'description' => 'About <it>', 'team_id' => webTeam($team),
        'private_key' => privateKeyTexts()[$text], 'fingerprint' => PrivateKey::generateFingerprint(privateKeyTexts()[$text])]))->id;
    $used = $key('key-used', 'rsa');
    $github = $key('key-github', 'github');
    $key('key-spare', 'spare');
    $key('key-dsa', 'dsa');
    $key('key-foreign', 'foreign', 'Garage');
    DB::table('servers')->whereIn('name', ['node 2', 'Node 10', 'Foreign'])->update(['private_key_id' => $used]);
    DB::table('applications')->where('uuid', 'app-shop')->update(['private_key_id' => $used]);
    foreach (['github' => $github, 'gitea' => $used] as $kind => $id) {
        DB::table("{$kind}_apps")->insert(['uuid' => "$kind-app", 'name' => "App 100% $kind", 'team_id' => webTeam(), 'private_key_id' => $id, 'html_url' => 'https://git.example', 'api_url' => 'https://git.example', 'created_at' => now(), 'updated_at' => now()]);
    }
    DB::unprepared('CLUSTER private_keys USING private_keys_pkey');
    DB::unprepared('CLUSTER servers USING servers_pkey');
}

describe('security private keys', function () {
    it('are listed', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            privateKeyRows();
            $browser->login($user);
            $browser->visit('/security/private-key');
            foreach (['key-used/editor', 'key-github/editor', 'key-dsa/editor', 'key-foreign/editor', 'key-used/editor?search=NODE', 'key-used/editor?search=100%25', 'key-used/editor?search=zzz'] as $path) {
                $browser->get("/security/private-keys/$path", ['Accept' => 'application/json']);
            }
        });
    })->with(['owner', 'member', 'granted']);

    it('of the root team are closed for its members', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            privateKeyRows();
            DB::table('private_keys')->where('uuid', 'key-spare')->update(['team_id' => 0]);
            DB::table('team_user')->insert(['team_id' => 0, 'user_id' => User::firstWhere('name', 'member')->id, 'role' => 'member']);
            DB::table('users')->where('name', 'member')->update(['current_team_id' => 0]);
            $browser->login('member');
            $browser->visit('/security/private-key');
            $browser->get('/security/private-keys/key-spare/editor', ['Accept' => 'application/json']);
            jsonForm($browser, '/security/private-keys/key-spare/delete');
        });
    });

    it('are created', function (array $form, string $user = 'owner') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form, $user) {
            privateKeyRows();
            $browser->login($user);
            $form = ['teamId' => webTeam(), ...$form];
            jsonForm($browser, '/security/private-keys/inspect', $form);
            inertiaForm($browser, '/security/private-keys', $form, page: '/security/private-key');
            jsonForm($browser, '/security/private-keys', $form);
        });
    })->with([[fn () => ['name' => 'New <b>key</b>', 'description' => 'x', 'value' => privateKeyTexts()['new']], 'owner'], [fn () => ['name' => 'Double', 'value' => privateKeyTexts()['spare']], 'owner'], [['name' => 'Bad', 'value' => 'text']], [[]],
        [['name' => str_repeat('x', 256), 'description' => ['x'], 'value' => 5]], [fn () => ['name' => 'Other team', 'value' => privateKeyTexts()['new'], 'teamId' => 999], 'owner'], [fn () => ['name' => 'Member', 'value' => privateKeyTexts()['new']], 'member']]);

    it('are generated', function (mixed $type, string $user = 'owner', int $times = 1) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($type, $user, $times) {
            $browser->random(['private_key', 'fingerprint', 'name', 'publicKey'], false);
            $browser->login($user);
            foreach (range(1, $times) as $try) {
                inertiaForm($browser, '/security/private-keys/generate', ['type' => $type], page: '/security/private-key');
            }
        });
    })->with([['ed25519'], ['rsa'], ['x'], [null], ['ed25519', 'member'], ['ed25519', 'owner', 11]]);

    it('are changed', function (string $key, array $form, string $user = 'owner') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($key, $form, $user) {
            privateKeyRows();
            $browser->login($user);
            inertiaForm($browser, "/security/private-keys/$key", $form, page: '/security/private-key');
        });
    })->with([['key-used', ['name' => 'Changed', 'description' => '', 'newPrivateKey' => null, 'isGitRelated' => true]], ['key-used', fn () => ['name' => 'Changed', 'description' => 'x', 'newPrivateKey' => privateKeyTexts()['new'], 'isGitRelated' => '0']],
        ['key-spare', fn () => ['name' => 'Double', 'newPrivateKey' => privateKeyTexts()['rsa']]], ['key-spare', ['name' => 'Bad', 'newPrivateKey' => 'x']], ['key-spare', ['name' => null, 'newPrivateKey' => ['x'], 'isGitRelated' => 'x']], ['key-foreign', ['name' => 'x']], ['key-used', ['name' => 'x'], 'member']]);

    it('are deleted', function (string $path, string $user = 'owner') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($path, $user) {
            privateKeyRows();
            $browser->login($user);
            jsonForm($browser, "/security/private-keys/$path");
            $browser->visit('/security/private-key');
        });
    })->with([['key-spare/delete'], ['key-used/delete'], ['key-github/delete'], ['key-foreign/delete'], ['key-spare/delete', 'member'], ['cleanup'], ['cleanup', 'member']]);

    it('are shown after a password', function (string $key, array $passwords, string $user = 'owner', array $settings = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($key, $passwords, $user, $settings) {
            privateKeyRows();
            instanceSettingsRow($settings);
            $browser->login($user);
            foreach ($passwords as $password) {
                jsonForm($browser, "/security/private-keys/$key/reveal", ['password' => $password]);
            }
        });
    })->with([['key-used', [LARAVEL_GO_WEB_PASSWORD, null, 'x', ['x']]], ['key-used', ['x', 'x', 'x', 'x', 'x', 'x']], ['key-used', [LARAVEL_GO_WEB_PASSWORD], 'member'], ['key-foreign', [LARAVEL_GO_WEB_PASSWORD]], ['key-used', [null], 'owner', ['disable_two_step_confirmation' => true]], ['key-used', [null], 'sso']]);

    it('are rotated', function (string $key, array $form, string $user = 'owner', ?array $state = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($key, $form, $user, $state) {
            privateKeyRows();
            if ($state !== null) {
                Cache::put("private-key-rotation:$key", ['new_private_key_id' => DB::table('private_keys')->where('uuid', 'key-spare')->value('id'), 'started_at' => now()->subMinutes($state['minutes'])->toIso8601String(), 'servers' => []] + $state, 86400);
            }
            $browser->random(['private_key', 'fingerprint'], false);
            $browser->login($user);
            jsonForm($browser, "/security/private-keys/$key/rotate", $form);
            $browser->get("/security/private-keys/$key/editor", ['Accept' => 'application/json']);
            jsonForm($browser, "/security/private-keys/$key/rotate", $form);
        });
    })->with([['key-used', ['keyType' => 'ed25519']], ['key-used', ['keyType' => 'rsa']], ['key-spare', ['keyType' => 'ed25519']], ['key-used', []], ['key-used', ['keyType' => 'x']], ['key-used', ['keyType' => 'ed25519'], 'member'], ['key-foreign', ['keyType' => 'ed25519']],
        ['key-used', ['keyType' => 'ed25519'], 'owner', ['status' => 'running', 'minutes' => 10]], ['key-used', ['keyType' => 'ed25519'], 'owner', ['status' => 'running', 'minutes' => 70]], ['key-used', ['keyType' => 'ed25519'], 'owner', ['status' => 'failed', 'minutes' => 1, 'error' => 'No']]]);
});
