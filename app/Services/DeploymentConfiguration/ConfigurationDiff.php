<?php

namespace App\Services\DeploymentConfiguration;

use App\Models\EnvironmentVariable;

class ConfigurationDiff
{
    /**
     * @param  array<int, array<string, mixed>>  $changes
     */
    public function __construct(
        protected array $changes = [],
        protected bool $legacyFallback = false,
    ) {}

    public static function unchanged(): self
    {
        return new self;
    }

    /**
     * The last deployment stored no configuration snapshot (it ran before v4.1), so the
     * deployed configuration is unknown. Report no changes, but build on the next deployment.
     */
    public static function legacy(): self
    {
        return new self(legacyFallback: true);
    }

    /**
     * @param  array<int, array<string, mixed>>  $changes
     */
    public static function fromChanges(array $changes): self
    {
        return new self(array_values($changes));
    }

    public function isChanged(): bool
    {
        return $this->changes !== [];
    }

    public function isLegacyFallback(): bool
    {
        return $this->legacyFallback;
    }

    public function count(): int
    {
        return count($this->changes);
    }

    public function requiresBuild(): bool
    {
        return $this->legacyFallback || collect($this->changes)->contains(fn (array $change): bool => $change['impact'] === 'build');
    }

    /**
     * Whether a change can have an effect on the server that builds. It covers more than requiresBuild(): the server that
     * builds also tags the image and pushes it to the registry. The start command and the variables of Nixpacks and Railpack
     * always count, because an older snapshot can have an outdated impact for them.
     */
    public function reachesBuilder(): bool
    {
        return $this->legacyFallback || collect($this->changes)->contains(fn (array $change): bool => ! in_array(str($change['key'])->after('environment.')->value(), EnvironmentVariable::DEPLOYMENT_VARIABLES, true)
            && ($change['impact'] === 'build'
                || preg_match('/^(runtime\.(start_command|docker_registry_image_(name|tag))|(environment\.|shared_variables\.shared:)(NIXPACKS|RAILPACK).+)$/', $change['key']) === 1));
    }

    /**
     * Why the next deployment or restart must build the image, one short reason per change.
     *
     * @return array<int, string>
     */
    public function buildReasons(): array
    {
        if ($this->legacyFallback) {
            return ['The last deployment stored no configuration snapshot'];
        }

        return collect($this->changes)
            ->filter(fn (array $change): bool => $change['impact'] === 'build')
            ->map(fn (array $change): string => data_get($change, 'section') === 'environment'
                ? data_get($change, 'label').' (build-time variable)'
                : (string) data_get($change, 'label'))
            ->values()
            ->all();
    }

    public function requiresRedeploy(): bool
    {
        return $this->isChanged();
    }

    /**
     * @return array<int, array<string, mixed>>
     */
    public function changes(): array
    {
        return $this->changes;
    }

    /**
     * @return array{changed: bool, count: int, requires_build: bool, build_reasons: array<int, string>, requires_redeploy: bool, legacy_fallback: bool, changes: array<int, array<string, mixed>>}
     */
    public function toArray(): array
    {
        return [
            'changed' => $this->isChanged(),
            'count' => $this->count(),
            'requires_build' => $this->requiresBuild(),
            'build_reasons' => $this->buildReasons(),
            'requires_redeploy' => $this->requiresRedeploy(),
            'legacy_fallback' => $this->isLegacyFallback(),
            'changes' => $this->changes(),
        ];
    }
}
