<?php

namespace Tests\Support\LaravelGoStubs;

use App\Models\EnvironmentVariable;
use App\Models\IntegrationToken;
use App\Models\SecretManagerLink;
use Illuminate\Database\Eloquent\Model;

/**
 * Secret managers of a resource: the default source is Doppler, and the source "ops" is a Vault server.
 */
final class Vault
{
    /** Values that each file format must escape. */
    public const SECRETS = ['TOKEN' => 'remote-secret-one', 'DOLLAR' => 'pa$$w${X}rd #1', 'QUOTES' => "it's \"a\" \\ b", 'SLASH' => 'ends with \\', 'LINES' => "first-line\nsecond-line", 'JSON' => '{"a":"$b"}', 'NUMBER' => 12, 'EMPTY' => ''];

    public static function link(Model $resource, int $team = 0): void
    {
        $doppler = IntegrationToken::forceCreate(['uuid' => 'vault-doppler', 'team_id' => $team, 'provider' => 'doppler', 'name' => 'Doppler', 'token' => 'dp.st.token', 'capabilities' => ['secrets']]);
        $vault = IntegrationToken::forceCreate(['uuid' => 'vault-ops', 'team_id' => $team, 'provider' => 'vault', 'name' => 'Vault', 'token' => 'hvs.token', 'capabilities' => ['secrets'], 'metadata' => ['base_url' => 'https://vault.example.com']]);
        foreach (['default' => [$doppler, []], 'ops' => [$vault, ['mount' => 'secret', 'path' => 'app']]] as $name => [$token, $settings]) {
            SecretManagerLink::forceCreate(['uuid' => "vault-link-$name", 'name' => $name, 'integration_token_id' => $token->id, 'resourceable_type' => $resource->getMorphClass(), 'resourceable_id' => $resource->getKey(), 'settings' => $settings]);
        }
    }

    /** @param  array<string, string|array<string, mixed>>  $variables */
    public static function variables(Model $resource, array $variables): void
    {
        foreach ($variables as $key => $variable) {
            EnvironmentVariable::create(['key' => $key, ...is_array($variable) ? $variable : ['value' => $variable], 'resourceable_type' => $resource->getMorphClass(), 'resourceable_id' => $resource->getKey()]);
        }
    }

    /**
     * The replies of both sources.
     *
     * @return list<array<string, mixed>>
     */
    public static function replies(array $secrets = self::SECRETS): array
    {
        return [['match' => 'api.doppler.com', 'body' => $secrets], ['match' => 'vault.example.com', 'body' => ['data' => ['data' => ['TOKEN' => 'ops-secret-two']]]]];
    }

    /** @return list<array<string, mixed>> */
    public static function refusal(): array
    {
        return [['match' => 'api.doppler.com', 'status' => 401, 'body' => ['messages' => ['Invalid token']]], ['match' => 'vault.example.com', 'status' => 503, 'body' => []]];
    }
}
