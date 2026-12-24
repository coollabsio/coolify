<?php

use App\Models\TrustedPublisher;
use Firebase\JWT\JWT;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use phpseclib3\Crypt\RSA;
use Tests\Support\LaravelGoWrites\Support\Calls;

const OIDC_ISSUER = 'https://ci.example.com';
const OIDC_SUBJECT = 'repo:acme/shop:ref:refs/heads/main';

return [
    'fixtures' => function (object $f): void {
        foreach (['signing' => 2048, 'rotated' => 2048, 'unknown' => 2048, 'short' => 1024] as $name => $bits) {
            $f->{$name} = RSA::createKey($bits)->toString('PKCS1');
        }
        $publisher = fn (string $uuid, array $more = []): TrustedPublisher => TrustedPublisher::forceCreate(['uuid' => $uuid, 'name' => $uuid, 'user_id' => $f->user->id, 'team_id' => $f->team->id,
            'issuer' => OIDC_ISSUER, 'audience' => 'coolify', 'subject' => $uuid, 'abilities' => ['read', 'deploy'], 'token_ttl_minutes' => 15, ...$more]);
        $publisher('oidc-main', ['subject' => 'repo:acme/shop:*', 'claims' => ['repository_id' => '123456', 'protected' => 'true'], 'name' => 'Deploy "ü"/x']);
        $publisher('oidc-second-audience', ['audience' => 'other', 'subject' => '*', 'token_ttl_minutes' => 60, 'abilities' => ['write', 'root', 'terminal', 'write:sensitive']]);
        $publisher('oidc-twin-1', ['subject' => 'twin:*']);
        $publisher('oidc-twin-2', ['subject' => 'twin:a?c.(d)']);
        $publisher('oidc-scoped', ['scopes' => [['scope' => 'project', 'uuid' => $f->project->uuid]]]);
        $publisher('oidc-no-scope', ['scopes' => []]);
        $publisher('oidc-no-ability', ['abilities' => ['root']]);
        $publisher('oidc-elsewhere', ['issuer' => 'https://down.example.com']);
        $publisher('oidc-plain', ['issuer' => 'http://plain.example.com']);
        $publisher('oidc-private', ['issuer' => 'https://10.0.0.8']);
        $publisher('oidc-slash', ['issuer' => 'https://slash.example.com/a/']);
        foreach (['member', 'granted'] as $role) {
            $id = DB::table('personal_access_tokens')->where('id', (int) $f->tokens[$role])->value('tokenable_id');
            foreach (['read' => ['read'], 'write' => ['write'], 'deploy' => ['deploy'], 'secret' => ['write', 'write:sensitive']] as $name => $abilities) {
                $publisher("oidc-$role-$name", ['user_id' => $id, 'abilities' => $abilities]);
                $publisher("oidc-$role-$name-project", ['user_id' => $id, 'abilities' => $abilities, 'scopes' => [['scope' => 'project', 'uuid' => $f->project->uuid]]]);
                $publisher("oidc-$role-$name-environment", ['user_id' => $id, 'abilities' => $abilities, 'scopes' => [['scope' => 'environment', 'uuid' => $f->environment->uuid]]]);
                $publisher("oidc-$role-$name-server", ['user_id' => $id, 'abilities' => $abilities, 'scopes' => [['scope' => 'server', 'uuid' => $f->server->uuid]]]);
                $publisher("oidc-$role-$name-application", ['user_id' => $id, 'abilities' => $abilities, 'scopes' => [['scope' => 'resource', 'uuid' => $f->application->uuid]]]);
            }
            $publisher("oidc-$role-missing", ['user_id' => $id, 'scopes' => [['scope' => 'project', 'uuid' => 'gone']]]);
        }
        $publisher('oidc-stranger', ['user_id' => $f->other->user->id]);
    },
    'run' => function (object $f, Calls $call): void {
        $call->random(['access_token', 'token']);
        $encode = fn (string $text): string => rtrim(strtr(base64_encode($text), '+/', '-_'), '=');
        $jwk = function (string $pem, string $kid, array $more = []) use ($encode): array {
            $details = openssl_pkey_get_details(openssl_pkey_get_private($pem))['rsa'];

            return ['kty' => 'RSA', 'kid' => $kid, 'n' => $encode($details['n']), 'e' => $encode($details['e']), ...$more];
        };
        $serve = function (array $keys, array $discovery = [], array $more = []) use ($call): void {
            $call->outside(http: [...$more, ['match' => 'ci.example.com/.well-known/openid-configuration', 'body' => $discovery + ['issuer' => OIDC_ISSUER, 'jwks_uri' => 'https://ci.example.com/keys']], ['match' => 'ci.example.com/keys', 'body' => ['keys' => $keys]]]);
        };
        $step = 0;
        $now = function () use (&$step): int {
            return 1770091506 + 60 * $step;
        };
        $send = function (mixed $body, int $status, array $headers = [], string $role = 'anonymous') use ($call, $now, &$step): mixed {
            // The library reads the clock of the host, but the case has its own time.
            JWT::$timestamp = $now();
            Cache::forget(md5('trusted-publishertrusted-publisher:127.0.0.1'));
            try {
                return $call('POST', '/api/v1/auth/oidc/token', $body, $status, $role, $headers);
            } finally {
                $step++;
                JWT::$timestamp = null;
            }
        };
        $id = 0;
        $token = function (array $claims = [], ?string $key = null, ?string $kid = 'key-1', string $algorithm = 'RS256', array $without = []) use ($f, $now, $encode, &$id): string {
            $text = $encode(json_encode(array_filter(['typ' => 'JWT', 'alg' => $algorithm, 'kid' => $kid]))).'.'.$encode(json_encode(array_diff_key($claims + ['iss' => OIDC_ISSUER, 'aud' => 'coolify', 'sub' => OIDC_SUBJECT, 'repository_id' => '123456', 'protected' => true, 'repository' => 'acme/shop',
                'run_id' => '987', 'jti' => 'jti-'.++$id, 'iat' => $now(), 'exp' => $now() + 300], array_flip($without))));
            if ($algorithm === 'HS256') {
                return $text.'.'.$encode(hash_hmac('sha256', $text, $key, true));
            }
            openssl_sign($text, $signature, $key ?? $f->signing, $algorithm === 'RS512' ? OPENSSL_ALGO_SHA512 : OPENSSL_ALGO_SHA256);

            return $text.'.'.$encode($signature);
        };
        $keys = [['kty' => 'EC', 'crv' => 'P-521', 'kid' => 'curve'], $jwk($f->unknown, 'encryption', ['use' => 'enc']), $jwk($f->signing, 'key-1', ['use' => 'sig', 'alg' => 'RS256'])];

        // The body
        foreach ([null, [], ['token' => null], ['token' => ' '], ['token' => 5], ['token' => ['x']], ['token' => str_repeat('a', 16385)], '{', '[]', '"x"'] as $body) {
            $send($body, 422);
        }
        foreach (['x', 'a.b', 'a.b.c.d', 'a.!.c', 'a.'.$encode('[]').'.c', 'a.'.$encode('{"iss":5}').'.c', 'a.'.$encode('{"iss":""}').'.c', 'a.'.$encode('{"iss":"https://none.example.com/'.str_repeat('é', 300).'"}').'.c'] as $text) {
            $send(['token' => $text], 401);
        }
        $send(null, 422, ['Content-Type' => 'application/x-www-form-urlencoded']);

        // The documents of the issuer. A failed read is not cached.
        foreach ([['status' => 500, 'body' => ['issuer' => OIDC_ISSUER]], ['body' => 'text'], ['body' => '5'], ['body' => ['issuer' => 'https://other.example.com', 'jwks_uri' => 'https://ci.example.com/keys']], ['body' => ['issuer' => OIDC_ISSUER]],
            ['body' => ['issuer' => OIDC_ISSUER, 'jwks_uri' => 'http://ci.example.com/keys']], ['body' => ['issuer' => OIDC_ISSUER, 'jwks_uri' => 'https://127.0.0.1/keys']], ['body' => ['issuer' => OIDC_ISSUER, 'jwks_uri' => 'https://ci.example.com/none']],
            ['status' => 302, 'headers' => ['Location' => 'https://ci.example.com/moved'], 'body' => ''], ['error' => 'connect']] as $reply) {
            $call->outside(http: [['match' => '.well-known', ...$reply], ['match' => '/none', 'body' => ['keys' => 'x']]]);
            $send(['token' => $token()], 401);
        }
        $call->outside();
        foreach (['http://plain.example.com', 'https://10.0.0.8'] as $issuer) {
            $send(['token' => $token(['iss' => $issuer])], 401);
        }
        $call->outside(http: [['match' => 'slash.example.com/a/.well-known', 'body' => ['issuer' => 'https://slash.example.com/a/', 'jwks_uri' => 'https://slash.example.com/keys']], ['match' => 'slash.example.com/keys', 'body' => ['keys' => ['a' => $jwk($f->signing, 'key-1')]]]]);
        $send(['token' => $token(['iss' => 'https://slash.example.com/a/', 'sub' => 'oidc-slash'])], 200);

        // Success. The keys come from the cache after the first request.
        $serve($keys);
        $first = $token();
        $send(['token' => $first], 200);
        $send(['token' => $first], 401);
        $send(['token' => $first], 401);
        $call->outside();
        $send(['token' => ' '.$token(['run_id' => null, 'repository' => null, 'project_path' => 'group/app', 'pipeline_id' => 77]).' '], 200);
        $send(['token' => $token(['aud' => 'other', 'sub' => 'anything', 'nbf' => $now(), 'iat' => (string) $now()])], 200);

        // The claims
        foreach ([['sub' => 'repo:acme/shop'], ['sub' => 'repo:other/shop:x'], ['repository_id' => 123457], ['repository_id' => null], ['repository_id' => ['123456']], ['protected' => false], ['protected' => 'false'], ['sub' => ''], ['sub' => 5], ['sub' => null],
            ['jti' => null], ['jti' => ''], ['jti' => 5], ['aud' => 'unknown'], ['aud' => null], ['aud' => ['a' => 'coolify']], ['aud' => []], ['aud' => ['coolify', 'x']], ['aud' => ['coolify', 'x'], 'azp' => 'x'], ['azp' => 'x'],
            ['iat' => 'x'], ['nbf' => 'x'], ['exp' => 'x'], ['exp' => null], ['exp' => []], ['exp' => $now() - 1], ['exp' => 5.5], ['sub' => 'twin:a?c.(d)']] as $claims) {
            $send(['token' => $token($claims)], 401);
        }
        foreach (['exp' => -60, 'nbf' => 61, 'iat' => 61] as $claim => $seconds) {
            $send(['token' => $token([$claim => $now() + $seconds])], 401);
            $send(['token' => $token([$claim => $now() + $seconds.'.0'])], 401);
        }
        foreach ([['sub' => 'twin:abc.(d)'], ['repository_id' => 123456, 'protected' => 'true'], ['aud' => ['coolify']], ['aud' => ['x', 'coolify'], 'azp' => 'coolify'], ['azp' => 'coolify'], ['nbf' => $now(), 'iat' => 1870091506], ['sub' => "repo:acme/shop:a\nb"]] as $claims) {
            $send(['token' => $token($claims)], 200);
        }
        $send(['token' => $token(['exp' => $now() - 59])], 200);
        $send(['token' => $token(['nbf' => $now() + 60])], 200);
        $send(['token' => $token(without: ['exp'])], 401);
        $send(['token' => $token(without: ['iat', 'repository', 'run_id'])], 200);

        // The signature and the algorithm
        [$header, $payload, $signature] = explode('.', $token(['exp' => $now() + 7200]));
        $public = openssl_pkey_get_details(openssl_pkey_get_private($f->signing))['key'];
        $forged = fn (array|string $header, string $signature = ''): string => $encode(is_array($header) ? json_encode($header) : $header).".$payload.$signature";
        foreach ([$forged(['alg' => 'none', 'kid' => 'key-1']), $forged(['alg' => 'None', 'kid' => 'key-1']), $token([], $public.str_repeat('x', 64), 'key-1', 'HS256'), $token([], null, 'key-1', 'RS512'), $forged(['alg' => 'rs256', 'kid' => 'key-1'], $signature), $forged(['kid' => 'key-1'], $signature),
            $forged(['alg' => 'RS256'], $signature), $forged(['alg' => 'RS256', 'kid' => 5], $signature), $forged(['alg' => 'RS256', 'kid' => ''], $signature), $forged('[]'), $forged('5'), $forged('{'), "!!!.$payload.$signature", "$header.$payload.", "$header.$payload.AAAA", "$header.$payload.".strrev($signature),
            "$header.".explode('.', $token(['sub' => 'repo:acme/shop:other']))[1].".$signature", $token([], $f->unknown)] as $text) {
            $send(['token' => $text], 401);
        }
        $send(['token' => "$header.$payload.$signature"], 200);

        // An unknown key refreshes the document once each minute, and a failed refresh keeps the cached keys.
        $call->outside(http: [['match' => '.well-known', 'status' => 503, 'body' => 'x']]);
        $send(['token' => $token([], $f->rotated, 'key-2')], 401);
        $serve([$jwk($f->rotated, 'key-2'), $jwk($f->unknown, 'encryption', ['use' => 'enc']), $jwk($f->short, 'short'), $jwk($f->signing, 'wrong', ['alg' => 'RS512']), ['kty' => 'EC', 'crv' => 'P-256', 'kid' => 'curve', 'x' => str_repeat('A', 43), 'y' => str_repeat('A', 43)],
            ['kty' => 'OKP', 'crv' => 'Ed25519', 'x' => str_repeat('A', 43), 'kid' => 'edwards'], ['kty' => 'oct', 'k' => $encode('secret'), 'kid' => 'secret'], ['kty' => 'new', 'kid' => 'new']]);
        $send(['token' => $token()], 200);
        $send(['token' => $token([], $f->rotated, 'key-2')], 401);

        // Access of the owner
        $call->outside();
        foreach (['oidc-scoped' => 200, 'oidc-no-scope' => 200, 'oidc-no-ability' => 401, 'oidc-stranger' => 401, 'oidc-member-missing' => 401, 'oidc-granted-missing' => 401] as $subject => $status) {
            $send(['token' => $token(['sub' => $subject])], $status);
        }
        foreach (TrustedPublisher::query()->orderBy('id')->get() as $publisher) {
            if (preg_match('/^oidc-(member|granted)-(read|write|deploy|secret)/', $publisher->uuid)) {
                $member = str_contains($publisher->uuid, '-member-');
                $project = preg_match('/-(project|environment|application)$/', $publisher->uuid) === 1;
                $allowed = str_contains($publisher->uuid, '-read') ? $member || $project : ! $member && $project && ! str_contains($publisher->uuid, '-secret');
                $send(['token' => $token(['sub' => $publisher->uuid])], $allowed ? 200 : 401);
            }
        }

        // The instance settings
        $settings = instanceSettings();
        $settings->update(['is_api_enabled' => false]);
        $send(['token' => $token()], 403);
        $settings->update(['is_api_enabled' => true, 'allowed_ips' => '203.0.113.9']);
        $send(['token' => $token()], 403);
        $settings->update(['allowed_ips' => null]);
        $send(['token' => $token()], 200, [], 'member');
    },
];
