<?php

use App\Models\EnvironmentVariable;
use App\Models\IntegrationToken;
use App\Models\SecretManagerLink;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

$doppler = 'https://api.doppler.com/v3/configs/config/secrets/download';
$types = ['applications' => 'store-application', 'services' => 'store-service', 'databases' => 'store-database'];

return [
    'fixtures' => function (object $f): void {
        foreach ([$f, $f->other] as $side) {
            foreach ([
                'doppler' => ['doppler', 'dp.st.token', null],
                'account' => ['doppler', 'dp.sa.token', null],
                'infisical' => ['infisical', 'client-secret', ['client_id' => 'client', 'base_url' => 'https://infisical.example.com/', 'timeout' => 3]],
                'vault' => ['vault', 'vault-token', ['base_url' => 'https://vault.example.com', 'namespace' => 'team/a']],
                'private' => ['vault', 'vault-token', ['base_url' => 'http://10.1.2.3:8200']],
                'cloudflare' => ['cloudflare', 'cf-token', null],
            ] as $name => [$provider, $token, $metadata]) {
                $side->{$name} = IntegrationToken::forceCreate(['uuid' => "$side->name-$name", 'team_id' => $side->team->id, 'provider' => $provider, 'name' => ucfirst($name), 'token' => $token, 'capabilities' => [$provider === 'cloudflare' ? 'dns' : 'secrets'], 'metadata' => $metadata]);
            }
        }
        IntegrationToken::forceCreate(['uuid' => 'store-limited', 'team_id' => $f->team->id, 'provider' => 'doppler', 'name' => 'Limited', 'token' => 'dp.st.x', 'capabilities' => ['dns']]);
        $f->mysql = Fixtures::database($f, 'mysql');
    },

    'run' => function (object $f, Calls $call) use ($doppler, $types): void {
        $routes = [['PATCH', '', ['integration_token_uuid' => 'store-doppler']], ['DELETE', '', null], ['GET', '/keys', null], ['POST', '/references', ['key' => 'A']], ['POST', '/import', ['x' => 1]]];
        foreach ($types as $type => $uuid) {
            $base = "/api/v1/$type/$uuid/secret-manager";
            foreach ($routes as [$method, $path, $body]) {
                foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
                    $call($method, $base.$path, $body, $status, $role);
                }
                $call($method, "/api/v1/$type/missing/secret-manager$path", $body, 404);
                if ($method !== 'PATCH') {
                    $call($method, $base.$path, $body, 404);
                    $call($method, "$base$path?name=urls", $body, 404);
                    $call($method, "$base$path?name=NO.", $body, 422);
                }
            }

            // Link
            foreach (['store-doppler' => 403, 'store-vault' => 422] as $token => $status) {
                foreach (['scoped', 'granted'] as $role) {
                    $call('PATCH', $base, ['integration_token_uuid' => $token], $status, $role);
                }
            }
            foreach (['other-doppler', 'store-cloudflare', 'store-limited', 'missing', 5, null] as $token) {
                $call('PATCH', $base, ['integration_token_uuid' => $token], 404);
            }
            foreach (['store-account', 'store-infisical', 'store-vault'] as $token) {
                foreach ([[], ['settings' => 'x'], ['settings' => ['project' => 1, 'project_id' => ' ', 'mount' => [], 'secret_path' => 7]], ['settings' => [], 'x' => 1, 'team_id' => 0]] as $body) {
                    $call('PATCH', $base, ['integration_token_uuid' => $token] + $body, 422);
                }
            }
            $call('PATCH', $base, ['integration_token_uuid' => 'store-doppler', 'name' => 'Not valid'], 422);
            $call('PATCH', $base, ['integration_token_uuid' => 'store-doppler', 'name' => null], 422);
            $call('PATCH', "$base?name=urls", ['integration_token_uuid' => 'store-doppler', 'settings' => ['project' => 'ignored']], 200, 'write');
            foreach (['{"name":', null, '[]'] as $body) {
                $call('PATCH', $base, $body, 400);
            }
            $call('PATCH', $base, ['integration_token_uuid' => 'store-account', 'settings' => ['project' => ' shop ', 'config' => 'prd', 'other' => 1]]);
            $call('PATCH', $base, ['integration_token_uuid' => 'store-account', 'settings' => ['config' => 'prd', 'project' => 'shop']]);
            $call('PATCH', $base, ['integration_token_uuid' => 'store-infisical', 'settings' => ['project_id' => 'p 1', 'environment' => 'prod', 'secret_path' => '']]);
            $call('PATCH', $base, ['integration_token_uuid' => 'store-doppler']);

            // Read the names of the secrets
            $secrets = ['match' => "GET $doppler", 'body' => ['B_KEY' => 'b', 'A.KEY' => 'a', 'EXISTS' => 'x', 'db-password' => 'c', '10' => 1, '9' => ['a/b' => null], 'a_key' => null]];
            $call->outside(http: [$secrets]);
            $call('GET', "$base/keys", null, 200, 'granted');
            $call('GET', "$base/keys?name=urls", null, 200, 'scoped');
            foreach ([['status' => 401, 'body' => ['messages' => ['Invalid token']]], ['status' => 500], ['status' => 200, 'body' => 'no json']] as $reply) {
                $call->outside(http: [['match' => $doppler] + $reply]);
                $call('GET', "$base/keys", null, $reply['status'] === 200 ? 200 : 400);
            }
            foreach (['connect', 'timeout'] as $error) {
                $call->outside(http: [['match' => $doppler, 'error' => $error]]);
                $call('GET', "$base/keys", null, 400);
            }
            $call->outside(http: [['match' => $doppler, 'error' => 'timeout']]);
            $call('POST', "$base/import", null, 400);
            $call('POST', "$base/references", ['key' => 'B_KEY'], 400);

            // Reference one secret
            $call->outside(http: [$secrets]);
            foreach ([['x' => 1], ['key' => 5], ['key' => str_repeat('a', 256)], ['key' => null], ['key' => 'MISSING'], ['key' => 'db-password'], ['key' => 'b_key']] as $body) {
                $call('POST', "$base/references", $body, 422);
            }
            foreach (['{"key":', null, '[]'] as $body) {
                $call('POST', "$base/references", $body, 400);
            }
            $call('POST', "$base/references", ['key' => 'EXISTS'], 201, 'scoped');
            $call('POST', "$base/references", ['key' => 'EXISTS'], 422);
            $call('POST', "$base/references?name=default", ['key' => 'B_KEY', 'name' => 'urls'], 201, 'write');

            // Import the others
            $call('POST', "$base/import?name=urls", null, 200, 'granted');
            $call('POST', "$base/import");
            EnvironmentVariable::query()->delete();
            $call('POST', "$base/import", ['name' => 'urls']);

            // Remove
            $call('DELETE', "$base?name=urls", null, 200, 'scoped');
            $call('DELETE', $base, ['name' => 'default']);
            $call('DELETE', $base, null, 404);
        }

        // Infisical
        $base = '/api/v1/databases/store-mysql/secret-manager';
        $login = ['match' => 'POST https://infisical.example.com/api/v1/auth/universal-auth/login', 'body' => ['accessToken' => 'access']];
        $found = ['imports' => [['secrets' => [['secretKey' => 'IMPORTED', 'secretValue' => '1'], ['secretKey' => 'OWN', 'secretValue' => '1']]], []], 'secrets' => [['secretKey' => 'OWN', 'secretValue' => '2'], ['secretKey' => 'EMPTY']]];
        $call('PATCH', $base, ['integration_token_uuid' => 'store-infisical', 'settings' => ['project_id' => 'p 1', 'environment' => 'prod', 'secret_path' => '/a b/c']]);
        $call->outside(http: [$login, ['match' => 'GET https://infisical.example.com/api/v4/secrets', 'body' => $found]]);
        $call('GET', "$base/keys");
        $call->outside(http: [$login, ['match' => '/api/v4/secrets', 'status' => 404], ['match' => 'GET https://infisical.example.com/api/v3/secrets/raw', 'body' => $found]]);
        $call('GET', "$base/keys");
        foreach ([['status' => 401, 'body' => ['message' => 'Invalid credentials']], ['status' => 502], ['status' => 200, 'body' => ['accessToken' => '']], ['error' => 'connect']] as $reply) {
            $call->outside(http: [$reply + $login]);
            $call('GET', "$base/keys", null, 400);
        }
        foreach ([['status' => 403, 'body' => ['message' => 'No access']], ['status' => 302, 'headers' => ['Location' => 'http://10.0.0.1/']]] as $reply) {
            $call->outside(http: [$login, ['match' => '/api/v4/secrets'] + $reply]);
            $call('GET', "$base/keys", null, 400);
        }

        // Vault
        $call('PATCH', $base, ['integration_token_uuid' => 'store-vault', 'settings' => ['mount' => '/kv/', 'path' => '/apps/shop x']]);
        $call->outside(http: [['match' => 'GET https://vault.example.com/v1/kv/data/apps/shop', 'body' => ['data' => ['data' => ['TOKEN' => 'x', 'NUMBER' => 1.5, 'LIST' => ['ü/x', true]]]]]]);
        $call('GET', "$base/keys");
        $call('POST', "$base/references", ['key' => 'NUMBER'], 201);
        foreach ([['status' => 403, 'body' => ['errors' => ['permission denied']]], ['status' => 404, 'body' => ['errors' => []]]] as $reply) {
            $call->outside(http: [['match' => 'vault.example.com'] + $reply]);
            $call('GET', "$base/keys", null, 400);
        }
        $call->outside(http: [['match' => 'vault.example.com', 'body' => ['data' => null]]]);
        $call('GET', "$base/keys");
        // The server is on an address that the instance does not allow.
        $call('PATCH', $base, ['integration_token_uuid' => 'store-private', 'settings' => ['mount' => 'kv', 'path' => 'a']]);
        $call('GET', "$base/keys", null, 400);

        // A token that moved to another team does not work any more.
        SecretManagerLink::query()->update(['integration_token_id' => $f->other->vault->id]);
        $call('GET', "$base/keys", null, 400);
        $call('POST', "$base/import", null, 400);
        $call('DELETE', $base);
    },
];
