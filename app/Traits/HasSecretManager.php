<?php

namespace App\Traits;

use App\Exceptions\RemoteSecretException;
use App\Models\Application;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\IntegrationToken;
use App\Models\SecretManagerLink;
use App\Models\Service;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneRedis;
use App\Support\RemoteSecretReferences;
use App\Support\RemoteSecretValueFormatter;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\MorphMany;
use Illuminate\Database\Eloquent\Relations\MorphOne;
use Throwable;

trait HasSecretManager
{
    /**
     * Fetched secrets of all fetched sources, keyed by reference label (`KEY`, `<source>.KEY`).
     *
     * @var array<string, string>|null
     */
    private ?array $resolvedSecretManagerValues = null;

    /** @var array<string, int> Token ID used to resolve each cached source. */
    private array $resolvedSecretManagerSources = [];

    /** @var array<string, RemoteSecretException> Sources that could not be fetched; they are not asked again */
    private array $failedSecretManagerSources = [];

    public static function bootHasSecretManager(): void
    {
        // Return nothing: a non-null result halts the "deleting" event and skips later listeners.
        static::deleting(function ($resource): void {
            $resource->secretManagerLinks()->delete();
        });
    }

    /** All secret manager sources of this resource. */
    public function secretManagerLinks(): MorphMany
    {
        return $this->morphMany(SecretManagerLink::class, 'resourceable');
    }

    /** The `default` source, referenced as {{vault.KEY}}. */
    public function secretManagerLink(): MorphOne
    {
        return $this->morphOne(SecretManagerLink::class, 'resourceable')
            ->withAttributes(['name' => RemoteSecretReferences::DEFAULT_SOURCE]);
    }

    /** A source by name; a new link created through it gets that name. */
    public function secretManagerLinkNamed(string $name): MorphOne
    {
        return $this->morphOne(SecretManagerLink::class, 'resourceable')->withAttributes(['name' => $name]);
    }

    /**
     * Recheck the access of the token that fetched the secrets before its cached values are used again.
     * A source that uses another token now does not matter: that change applies at the next deployment.
     */
    public function canReuseSecretsOfToken(int $tokenId): bool
    {
        return (bool) IntegrationToken::query()->find($tokenId)?->allowsEnvironment($this->team()?->id, $this->environment_id);
    }

    /**
     * Names of the sources that this resource cannot use in the given environment.
     *
     * @return list<string>
     */
    public function secretManagerSourcesUnavailableIn(Environment $environment): array
    {
        return $this->secretManagerLinks()->with('integrationToken')->get()
            ->reject(fn (SecretManagerLink $link) => $link->integrationToken?->allowsEnvironment($environment->project->team_id, $environment->id))
            ->map(fn (SecretManagerLink $link) => $link->sourceName())
            ->values()->all();
    }

    public function cloneSecretManagerLinkTo(Model $target): void
    {
        // fresh(): a replicated model keeps the relations of its source, such as the old environment.
        $destination = $target->fresh();
        $targetTeamId = $destination?->team()?->id;

        if ($targetTeamId === null) {
            return;
        }

        foreach ($this->secretManagerLinks()->with('integrationToken')->get() as $link) {
            if (! $link->integrationToken?->allowsEnvironment($targetTeamId, $destination->environment_id)) {
                continue;
            }

            $target->secretManagerLinks()->create([
                'name' => $link->sourceName(),
                'integration_token_id' => $link->integration_token_id,
                'settings' => $link->settings,
            ]);
        }
    }

    /**
     * The value for an `environment:` entry of a generated compose file (standalone databases).
     */
    public function resolveSecretManagerEnvironmentVariable(EnvironmentVariable $environmentVariable): ?string
    {
        $value = $this->resolveSecretManagerEnvironmentVariableValue($environmentVariable);

        return $this->formatEnvironmentVariableValue($environmentVariable, $value);
    }

    /**
     * The value for a line of a dotenv file that Docker Compose reads (the service .env file).
     */
    public function resolveSecretManagerDotenvValue(EnvironmentVariable $environmentVariable): ?string
    {
        $value = $this->resolveSecretManagerEnvironmentVariableValue($environmentVariable);

        if ($value !== null && $this->environmentVariableUsesSecretManager($environmentVariable)) {
            return RemoteSecretValueFormatter::dotenv($value);
        }

        return $value === null ? null : ($this->useExactEscaping($environmentVariable)
            ? escapeComposeEnvFileValue($value, $this->environmentVariableAllowsInterpolation($environmentVariable, $value))
            : $this->legacyFormatEnvironmentVariableValue($environmentVariable, $value));
    }

    /**
     * Formats a resolved value for an `environment:` entry of a generated compose file. Remote secret
     * values are used exactly as they are; other values keep their existing format.
     */
    public function formatEnvironmentVariableValue(EnvironmentVariable $environmentVariable, ?string $value): ?string
    {
        if ($value !== null && $this->environmentVariableUsesSecretManager($environmentVariable)) {
            return RemoteSecretValueFormatter::composeFile($value);
        }

        return $this->formatLocalEnvironmentVariableValue($environmentVariable, $value);
    }

    /**
     * Formats a resolved value that is placed directly in a generated compose file, such as a
     * password in a command or healthcheck. Remote secret values are escaped for compose
     * interpolation; other values stay unchanged, as before.
     */
    public function formatComposeFileValue(EnvironmentVariable $environmentVariable, string $value): string
    {
        if ($this->environmentVariableUsesSecretManager($environmentVariable)) {
            return RemoteSecretValueFormatter::composeFile($value);
        }

        if ($environmentVariable->key === 'REDIS_PASSWORD' && $this->useExactEscaping($environmentVariable)
            && ($this instanceof StandaloneRedis || $this instanceof StandaloneKeydb || $this instanceof StandaloneDragonfly)) {
            return escapeDollarSign($value);
        }

        return $this->composeCommandValue($environmentVariable, $value);
    }

    /**
     * Resolves every remote secret reference of the given variables now, so that an unreachable
     * secret manager or a missing key stops an operation before it stops the running resource.
     * The fetched secrets stay cached on this model for the start that follows.
     *
     * @param  iterable<EnvironmentVariable>  $environmentVariables
     *
     * @throws RemoteSecretException
     */
    public function ensureRemoteSecretsResolvable(iterable $environmentVariables): void
    {
        foreach ($environmentVariables as $environmentVariable) {
            $this->resolveSecretManagerEnvironmentVariableValue($environmentVariable);
        }
    }

    private function formatLocalEnvironmentVariableValue(EnvironmentVariable $environmentVariable, ?string $value): ?string
    {
        if ($value === null) {
            return null;
        }

        if (! $this->useExactEscaping($environmentVariable)) {
            return $this->legacyFormatEnvironmentVariableValue($environmentVariable, $value);
        }

        return $this->environmentVariableAllowsInterpolation($environmentVariable, $value)
            ? $value
            : escapeDollarSign($value);
    }

    /**
     * Decides the escaping of a variable for all paths (service .env, database environment,
     * Redis password). A variable saved before exact escaping keeps the old escaping, so its
     * container gets the same value as before the upgrade, also after it is saved again. Only a
     * variable that is deleted and added again gets exact escaping. Compose references that got
     * the stored value before the upgrade (such as `FOO=${FOO:-}`) use exact escaping, so they
     * keep getting that value. So do old .env lines that Docker Compose cannot read, because
     * they stop the deployment. So do single-line values with edge spaces, because the old line
     * loses them.
     */
    public function useExactEscaping(EnvironmentVariable $environmentVariable): bool
    {
        if (! $environmentVariable->uses_legacy_escaping || self::hasSingleLineEdgeWhitespace($environmentVariable->value)) {
            return true;
        }

        if (! $this instanceof Service && ! $this instanceof Application) {
            return false;
        }

        if ($this->legacyEnvFileLineIsUnreadable($environmentVariable)) {
            return true;
        }

        $parsesCompose = $this instanceof Service
            || ($this->build_pack === 'dockercompose' && ! $this->settings?->is_raw_compose_deployment_enabled);

        return $parsesCompose
            && dockerComposeVariablesWithStoredValueBeforeExactEscaping($this->docker_compose_raw)->contains($environmentVariable->key);
    }

    /**
     * Single-line values were saved without edge whitespace before #4734, so such a value is a
     * new save. The old escaping writes it without quotes, and Docker Compose removes the spaces.
     */
    private static function hasSingleLineEdgeWhitespace(?string $value): bool
    {
        return is_string($value) && ! str_contains($value, "\n") && $value !== trim($value);
    }

    /**
     * The old escaping writes JSON objects and arrays without quotes, so a JSON value with a line
     * break breaks the whole .env file (#8279). It puts other literal and multiline values in single
     * quotes without escaping, and Docker Compose ends the value at the next quote. Other values
     * get no quotes, so Docker Compose ends them at the first line break, for example a plain
     * variable that references a multiline shared variable (#4595). Trailing line breaks are not
     * counted: Docker Compose drops them from the old line, and that line works.
     */
    private function legacyEnvFileLineIsUnreadable(EnvironmentVariable $environmentVariable): bool
    {
        $value = $this->resolvedEnvironmentVariableValue($environmentVariable);

        if (! is_string($value)) {
            return false;
        }

        if (json_validate($value) && (str_starts_with($value, '{') || str_starts_with($value, '['))) {
            return str_contains($value, "\n");
        }

        if ($environmentVariable->is_literal || $environmentVariable->is_multiline) {
            return str_contains($value, "'");
        }

        return str_contains(rtrim($value), "\n");
    }

    /**
     * A variable value for a Docker Compose command or healthcheck. Compose interpolates `$` there
     * too, so the value gets the same `$` escaping as in the environment list, and the command uses
     * the same value as the container.
     */
    public function composeCommandValue(EnvironmentVariable $environmentVariable, string $value): string
    {
        if (! $this->useExactEscaping($environmentVariable) || $this->environmentVariableAllowsInterpolation($environmentVariable, $value)) {
            return $value;
        }

        return escapeDollarSign($value);
    }

    /**
     * The escaping used before exact escaping. Variables saved before the upgrade keep it,
     * so their containers get the same values as before.
     */
    public function legacyFormatEnvironmentVariableValue(EnvironmentVariable $environmentVariable, string $value): string
    {
        if (json_validate($value) && (str_starts_with($value, '{') || str_starts_with($value, '['))) {
            return $value;
        }

        return $environmentVariable->is_literal || $environmentVariable->is_multiline
            ? "'{$value}'"
            : escapeEnvVariables($value);
    }

    /**
     * Whether the container gets a different value than the saved value, because this variable
     * uses the old escaping. Secret manager values are not fetched here, so they never show it.
     */
    public function legacyEscapingChangesValue(EnvironmentVariable $environmentVariable): bool
    {
        if ($this->useExactEscaping($environmentVariable)) {
            return false;
        }

        $value = $this->resolvedEnvironmentVariableValue($environmentVariable);

        if (blank($value) || RemoteSecretReferences::containsReference($value)) {
            return false;
        }

        $isRedisPassword = $environmentVariable->key === 'REDIS_PASSWORD'
            && ($this instanceof StandaloneRedis || $this instanceof StandaloneKeydb || $this instanceof StandaloneDragonfly);

        if ($isRedisPassword && str_contains($value, '$')) {
            return true;
        }

        if (json_validate($value) && (str_starts_with($value, '{') || str_starts_with($value, '['))) {
            return str_contains($value, '$') || (! $this instanceof Application && str_contains($value, "\n"));
        }

        if ($environmentVariable->is_literal || $environmentVariable->is_multiline) {
            // Service and application .env files strip the old single quotes (values with a quote use exact
            // escaping); database environment lists keep them.
            return ! ($this instanceof Service || $this instanceof Application);
        }

        return escapeEnvVariables($value) !== $value
            || (($this instanceof Service || $this instanceof Application) && str_contains($value, ' #'));
    }

    /**
     * Only plain values allow Compose $VAR interpolation.
     */
    public function environmentVariableAllowsInterpolation(EnvironmentVariable $environmentVariable, string $value): bool
    {
        $isJson = json_validate($value) && in_array(ltrim($value)[0] ?? '', ['{', '['], true);

        return ! $isJson
            && ! $environmentVariable->is_literal
            && ! $environmentVariable->is_multiline
            && ! $this->environmentVariableUsesSecretManager($environmentVariable);
    }

    public function resolveSecretManagerEnvironmentVariableValue(EnvironmentVariable $environmentVariable): ?string
    {
        $value = $this->resolvedEnvironmentVariableValue($environmentVariable);

        if ($value === null) {
            return null;
        }

        if ($this->resolvesRemoteSecretReferences($environmentVariable, $value)) {
            $secrets = $this->secretManagerValues(RemoteSecretReferences::referencedSources($value));
            $missing = RemoteSecretReferences::missingKeys($value, $secrets);

            if ($missing !== []) {
                throw new RemoteSecretException('Missing secret keys: '.implode(', ', $missing)." (referenced by {$environmentVariable->key}).");
            }

            $value = RemoteSecretReferences::substitute($value, $secrets);
        }

        return $value;
    }

    public function environmentVariableUsesSecretManager(EnvironmentVariable $environmentVariable): bool
    {
        return $this->resolvesRemoteSecretReferences(
            $environmentVariable,
            $this->resolvedEnvironmentVariableValue($environmentVariable),
        );
    }

    /**
     * Without any source, a literal keeps "{{vault.KEY}}" as text; other references fail closed.
     */
    private function resolvesRemoteSecretReferences(EnvironmentVariable $environmentVariable, ?string $value): bool
    {
        if (! RemoteSecretReferences::containsReference($value)) {
            return false;
        }

        return ! $environmentVariable->is_literal
            || $this->resolvedSecretManagerValues !== null
            || $this->secretManagerLinks()->exists();
    }

    private function resolvedEnvironmentVariableValue(EnvironmentVariable $environmentVariable): ?string
    {
        return $environmentVariable->get_real_environment_variables_with_server(
            $environmentVariable->value,
            $this,
            data_get($this, 'server'),
        );
    }

    /**
     * Fetches each given source once and returns the secrets of all fetched sources, keyed by reference label.
     *
     * @param  list<string>  $sources
     * @return array<string, string>
     */
    private function secretManagerValues(array $sources): array
    {
        foreach ($sources as $source) {
            if (isset($this->resolvedSecretManagerSources[$source])) {
                if (! $this->canReuseSecretsOfToken($this->resolvedSecretManagerSources[$source])) {
                    throw new RemoteSecretException('The secret manager source is no longer available.');
                }

                continue;
            }

            if (isset($this->failedSecretManagerSources[$source])) {
                throw $this->failedSecretManagerSources[$source];
            }

            $link = $this->secretManagerLinkNamed($source)->with('integrationToken')->first();

            if (! $link) {
                throw new RemoteSecretException($source === RemoteSecretReferences::DEFAULT_SOURCE
                    ? 'Environment variables reference remote secrets, but no secret manager source is configured.'
                    : "Environment variables reference the secret manager source \"{$source}\", but this resource has no source with that name.");
            }

            try {
                $secrets = $link->fetchSecrets();
            } catch (RemoteSecretException $e) {
                throw $this->failedSecretManagerSources[$source] = $e;
            } catch (Throwable $e) {
                $from = $source === RemoteSecretReferences::DEFAULT_SOURCE ? '' : " of source \"{$source}\"";
                throw $this->failedSecretManagerSources[$source] = new RemoteSecretException("Could not fetch remote secrets{$from}: ".$e->getMessage(), previous: $e);
            }

            $this->resolvedSecretManagerValues = ($this->resolvedSecretManagerValues ?? []) + RemoteSecretReferences::labelSecrets($source, $secrets);
            $this->resolvedSecretManagerSources[$source] = $link->integration_token_id;
        }

        return $this->resolvedSecretManagerValues ?? [];
    }

    /** @return array<string, string> */
    public function resolvedSecretManagerValuesForRedaction(): array
    {
        return $this->resolvedSecretManagerValues ?? [];
    }
}
