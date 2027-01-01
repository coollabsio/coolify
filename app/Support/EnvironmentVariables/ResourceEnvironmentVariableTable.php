<?php

namespace App\Support\EnvironmentVariables;

use App\Models\Application;
use App\Models\EnvironmentVariable;
use App\Models\NodeWorkload;
use App\Models\Service;
use App\Models\User;
use App\Services\ProjectConfig\ManagedResources;
use App\Traits\EnvironmentVariableProtection;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Str;

/**
 * The read side of Livewire Project\Shared\EnvironmentVariable\All for the Svelte section
 * (Web\Resource\Sections\EnvironmentVariablesSection): the rows of one page of the table (managed variables, then the
 * variables that Docker Compose defines, production before preview), the filters, and the developer view text.
 * It applies the same redaction as All and Show: values only for users with `viewSensitive`, never locked values,
 * Compose defaults only for users who may `update` the resource.
 */
final class ResourceEnvironmentVariableTable
{
    public const VARIABLE_FILTERS = ['managed', 'user', 'buildtime', 'runtime', 'multiline', 'literal'];

    public const ENVIRONMENT_FILTERS = ['all', 'production', 'preview'];

    public const SORTS = ['default', 'name_asc', 'name_desc'];

    /** All::LIST_COLUMNS: the row columns without the encrypted value. */
    private const LIST_COLUMNS = [
        'id', 'uuid', 'key', 'comment', 'order', 'is_preview', 'is_multiline', 'is_literal', 'is_runtime', 'is_buildtime',
        'is_required', 'is_shown_once', 'is_shared', 'config_meta', 'compose_services', 'resourceable_type', 'resourceable_id',
        'created_at', 'updated_at', 'version', 'is_file_secret', 'secret_file_uid', 'secret_file_gid', 'secret_file_mode',
    ];

    private ?Collection $hardcodedCache = null;

    private ?Collection $hardcodedPreviewCache = null;

    private ?bool $canViewValues = null;

    private ?bool $canUpdateResource = null;

    /** @var list<string>|null */
    private ?array $serviceEndpointVariableKeys = null;

    /**
     * @param  list<string>  $variableFilters
     * @param  list<string>  $serviceFilters
     */
    public function __construct(
        public readonly Model $resource,
        public readonly ?User $user,
        public readonly string $search = '',
        public readonly array $variableFilters = [],
        public readonly array $serviceFilters = [],
        public readonly string $environmentFilter = 'all',
        public readonly string $tableSort = 'default',
        public readonly int $page = 1,
        public readonly int $perPage = 10,
    ) {}

    public function showPreview(): bool
    {
        if ($this->resource instanceof NodeWorkload) {
            return $this->resource->canHavePreviews();
        }

        return $this->resource instanceof Application
            && filled(data_get($this->resource, 'git_repository'))
            && blank(data_get($this->resource, 'dockerfile'));
    }

    public function isEnvSortingEnabled(): bool
    {
        return $this->resource instanceof NodeWorkload
            ? $this->resource->is_env_sorting_enabled === true
            : (bool) data_get($this->resource, 'settings.is_env_sorting_enabled', false);
    }

    public function canViewValues(): bool
    {
        return $this->canViewValues ??= $this->user !== null && Gate::forUser($this->user)->allows('viewSensitive', $this->resource);
    }

    /**
     * All::canViewComposeContent(): the coolify.json read-only lock does not hide the Compose defaults.
     */
    private function canUpdateResource(): bool
    {
        return $this->canUpdateResource ??= ManagedResources::canUpdateIgnoringFile($this->user, $this->resource);
    }

    /**
     * All::serviceEndpointVariableKeys(): the Domains page edits the endpoint URLs of a service and overwrites these.
     *
     * @return list<string>
     */
    public function serviceEndpointVariableKeys(): array
    {
        if (! $this->resource instanceof Service) {
            return [];
        }

        return $this->serviceEndpointVariableKeys ??= $this->resource->endpointVariableKeys();
    }

    private function searchTerm(): string
    {
        return trim($this->search);
    }

    public function total(): int
    {
        return collect($this->segments())->sum('count');
    }

    public function lastPage(): int
    {
        return max(1, (int) ceil($this->total() / $this->perPage));
    }

    public function currentPage(): int
    {
        return max(1, min($this->page, $this->lastPage()));
    }

    /**
     * All::getEnvironmentVariablePageRowsProperty().
     *
     * @return list<array{kind: 'managed', scope: string, variable: EnvironmentVariable, composeInfo: ?array, sameAsProduction: bool}|array{kind: 'hardcoded', scope: string, variable: array<string, mixed>, index: int}>
     */
    public function pageRows(): array
    {
        $offset = max(0, ($this->currentPage() - 1) * $this->perPage);
        $remaining = $this->perPage;
        $rows = [];

        foreach ($this->segments() as $segment) {
            $segmentCount = $segment['count'];
            if ($segmentCount === 0) {
                continue;
            }
            if ($offset >= $segmentCount) {
                $offset -= $segmentCount;

                continue;
            }

            $take = min($remaining, $segmentCount - $offset);
            $scope = $segment['is_preview'] ? 'preview' : 'production';

            if ($segment['kind'] === 'managed') {
                $variables = $this->managedQuery($segment['is_preview'])->select(self::LIST_COLUMNS)->skip($offset)->take($take)->get();
                $sameAsProductionIds = $this->previewVariableIdsWithProductionValues($variables);
                foreach ($variables as $variable) {
                    $variable->setAppends([]);
                    $rows[] = [
                        'kind' => 'managed',
                        'scope' => $scope,
                        'variable' => $variable,
                        'composeInfo' => $this->composeInfoFor($variable->key),
                        'sameAsProduction' => (bool) $variable->is_preview && in_array((int) $variable->id, $sameAsProductionIds, true),
                    ];
                }
            } else {
                $hardcoded = $this->hardcodedVariables($segment['is_preview']);
                foreach ($hardcoded->slice($offset, $take)->values() as $index => $variable) {
                    $references = $this->composeReferences($variable['value'] ?? null);
                    $rows[] = [
                        'kind' => 'hardcoded',
                        'scope' => $scope,
                        'variable' => [...$variable, 'compose_type' => $references === [] ? 'literal' : 'derived', 'references' => $references],
                        'index' => $offset + $index,
                    ];
                }
            }

            $remaining -= $take;
            $offset = 0;
            if ($remaining <= 0) {
                break;
            }
        }

        return $rows;
    }

    /**
     * All::previewVariableIdsWithProductionValues(): compared on the server, so the "Production value" badge sends no
     * values to the browser. Only the given (visible) preview variables are compared.
     *
     * @param  Collection<int, EnvironmentVariable>  $variables
     * @return array<int, int>
     */
    private function previewVariableIdsWithProductionValues(Collection $variables): array
    {
        // A preview of a cluster application resolves production values at deploy, so no row copies one.
        if (! $this->showPreview() || ! $this->resource instanceof Application) {
            return [];
        }
        $previewIds = $variables
            ->filter(fn (EnvironmentVariable $variable): bool => (bool) $variable->is_preview)
            ->map(fn (EnvironmentVariable $variable): int => (int) $variable->id)
            ->values()
            ->all();

        return $previewIds === [] ? [] : array_map('intval', $this->resource->previewEnvironmentVariableIdsWithProductionValues($previewIds));
    }

    /**
     * All::getServiceFilterOptionsProperty().
     *
     * @return list<string>
     */
    public function serviceFilterOptions(): array
    {
        $compose = $this->composeSource();
        if (blank($compose)) {
            return [];
        }

        return extractHardcodedEnvironmentVariables($compose)->pluck('service_name')->filter()->unique()->sort()->values()->all();
    }

    /**
     * A variable that Docker Compose defines, for ShowHardcoded::copyValue().
     *
     * @return array<string, mixed>|null
     */
    public function findHardcoded(bool $isPreview, string $key, ?string $serviceName): ?array
    {
        return $this->hardcodedVariables($isPreview, applyFilters: false)
            ->first(fn (array $variable): bool => $variable['key'] === $key && ($variable['service_name'] ?? null) === $serviceName);
    }

    /**
     * All::getDevView(): the developer view text of production or preview variables.
     */
    public function devViewText(bool $isPreview): string
    {
        if ($isPreview && ! $this->showPreview()) {
            return '';
        }

        $query = $isPreview ? $this->resource->environment_variables_preview() : $this->resource->environment_variables();
        $query->orderByRaw("CASE WHEN is_required = true AND (value IS NULL OR value = '') THEN 0 ELSE 1 END");
        if ($this->isEnvSortingEnabled()) {
            $query->orderBy('key');
        } else {
            $query->orderBy('order')->orderBy('id');
        }

        $canViewValues = $this->canViewValues();
        $withContainers = composeServiceNamesForEnvironmentScope($this->resource) !== [];
        $endpointKeys = $this->serviceEndpointVariableKeys();
        $protection = new class
        {
            use EnvironmentVariableProtection {
                isProtectedEnvironmentVariable as public;
            }
        };

        return $query->get()
            ->each(function (EnvironmentVariable $variable) use ($canViewValues): void {
                $variable->setAppends([]);
                if ($variable->is_shown_once || ! $canViewValues) {
                    $variable->value = null;
                    $variable->real_value = null;
                }
            })
            ->reject(fn (EnvironmentVariable $variable): bool => $protection->isProtectedEnvironmentVariable($variable->key) || in_array($variable->key, $endpointKeys, true))
            ->map(fn (EnvironmentVariable $variable): string => $this->composeDefaultHint($variable).formatEnvVariableForDevView($variable, $canViewValues, $withContainers))
            ->join("\n");
    }

    /**
     * All::composeDefaultHint().
     */
    private function composeDefaultHint(EnvironmentVariable $variable): string
    {
        if (filled($variable->value) || ! $this->showsHardcoded()) {
            return '';
        }

        $default = $this->composeInfoFor($variable->key)['default'] ?? null;
        if (blank($default) || str_contains($default, "\n")) {
            return '';
        }

        return "# Compose default: {$default}\n";
    }

    /**
     * All::environmentVariableSegments().
     *
     * @return list<array{kind: string, is_preview: bool, count: int}>
     */
    private function segments(): array
    {
        $segments = [];
        foreach ([false, true] as $isPreview) {
            $included = $isPreview
                ? $this->showPreview() && in_array($this->environmentFilter, ['all', 'preview'], true)
                : in_array($this->environmentFilter, ['all', 'production'], true);
            if (! $included) {
                continue;
            }
            $segments[] = ['kind' => 'managed', 'is_preview' => $isPreview, 'count' => $this->managedQuery($isPreview)->count()];
            if ($this->includesHardcoded() && $this->showsHardcoded()) {
                $segments[] = ['kind' => 'hardcoded', 'is_preview' => $isPreview, 'count' => $this->hardcodedVariables($isPreview)->count()];
            }
        }

        return $segments;
    }

    /**
     * All::managedEnvironmentVariablesQuery().
     */
    private function managedQuery(bool $isPreview): Builder
    {
        $query = EnvironmentVariable::query()
            ->where('resourceable_type', $this->resource->getMorphClass())
            ->where('resourceable_id', $this->resource->id)
            ->where('is_preview', $isPreview);

        $hardcodedKeys = $this->hardcodedKeys();
        if ($hardcodedKeys !== []) {
            $query->whereNotIn('key', $hardcodedKeys);
        }
        $endpointKeys = $this->serviceEndpointVariableKeys();
        if ($endpointKeys !== []) {
            $query->whereNotIn('key', $endpointKeys);
        }
        if ($this->serviceFilters !== []) {
            $query->whereRaw('1 = 0');
        }

        $missingRequiredIds = EnvironmentVariable::query()
            ->where('resourceable_type', $this->resource->getMorphClass())
            ->where('resourceable_id', $this->resource->id)
            ->where('is_preview', $isPreview)
            ->where('is_required', true)
            ->get()
            ->filter(fn (EnvironmentVariable $variable): bool => $variable->is_really_required)
            ->pluck('id')
            ->map(fn (int|string $id): int => (int) $id)
            ->values()
            ->all();
        if ($missingRequiredIds !== []) {
            $placeholders = implode(', ', array_fill(0, count($missingRequiredIds), '?'));
            $query->orderByRaw("CASE WHEN id IN ({$placeholders}) THEN 0 ELSE 1 END", $missingRequiredIds);
        }

        $query->orderByRaw("CASE WHEN key LIKE 'SERVICE_FQDN%' OR key LIKE 'SERVICE_URL%' OR key LIKE 'SERVICE_NAME%' THEN 0 ELSE 1 END");

        if ($this->searchTerm() !== '') {
            $escapedSearch = addcslashes(Str::lower($this->searchTerm()), '%_\\');
            $query->whereRaw("LOWER(key) LIKE ? ESCAPE '\\'", ['%'.$escapedSearch.'%']);
        }

        if (in_array('managed', $this->variableFilters, true) || in_array('user', $this->variableFilters, true)) {
            $method = in_array('managed', $this->variableFilters, true) ? 'where' : 'whereNot';
            $query->{$method}(function (Builder $query): void {
                $query->where('key', 'like', 'SERVICE_FQDN%')
                    ->orWhere('key', 'like', 'SERVICE_URL%')
                    ->orWhere('key', 'like', 'SERVICE_NAME%');
            });
        }

        foreach (['buildtime', 'runtime', 'multiline', 'literal'] as $filter) {
            if (in_array($filter, $this->variableFilters, true)) {
                $query->where('is_'.$filter, true);
            }
        }

        if ($this->tableSort === 'name_asc') {
            $query->orderBy('key');
        } elseif ($this->tableSort === 'name_desc') {
            $query->orderByDesc('key');
        } elseif ($this->isEnvSortingEnabled()) {
            $query->orderBy('key');
        } else {
            $query->orderBy('order')->orderBy('id');
        }

        return $query;
    }

    private function showsHardcoded(): bool
    {
        return $this->resource->type() === 'service' || $this->resource?->build_pack === 'dockercompose';
    }

    private function includesHardcoded(): bool
    {
        return ! in_array('user', $this->variableFilters, true)
            && collect($this->variableFilters)->intersect(['buildtime', 'runtime', 'multiline', 'literal'])->isEmpty();
    }

    /**
     * All::composeSource(): the raw compose, or the generated compose with its locked values redacted.
     */
    private function composeSource(): ?string
    {
        if (filled($this->resource->docker_compose_raw)) {
            return $this->resource->docker_compose_raw;
        }
        if (! $this->resource instanceof Application && ! $this->resource instanceof Service) {
            return null;
        }

        return redactLockedValuesInGeneratedCompose($this->resource->docker_compose, $this->resource);
    }

    /**
     * All::getHardcodedVariables(), with the value only for users who can view values.
     */
    private function hardcodedVariables(bool $isPreview, bool $applyFilters = true): Collection
    {
        if ($applyFilters) {
            $cache = $isPreview ? $this->hardcodedPreviewCache : $this->hardcodedCache;
            if ($cache !== null) {
                return $cache;
            }
        }

        $variables = collect();
        $compose = (! $isPreview || $this->showPreview()) && $this->showsHardcoded() ? $this->composeSource() : null;
        if (filled($compose)) {
            $variables = extractHardcodedEnvironmentVariables($compose)
                ->reject(fn (array $variable): bool => $this->isSelfReferencingComposeVariable($variable))
                ->filter(fn (array $variable): bool => ! str($variable['key'])->startsWith(['SERVICE_FQDN_', 'SERVICE_URL_', 'SERVICE_NAME_'])
                    && ! in_array($variable['key'], $this->serviceEndpointVariableKeys(), true));

            if ($applyFilters && $this->searchTerm() !== '') {
                $variables = $variables->filter(fn (array $variable): bool => str($variable['key'])->contains($this->searchTerm(), true));
            }
            if ($applyFilters && $this->serviceFilters !== []) {
                $variables = $variables->filter(fn (array $variable): bool => in_array($variable['service_name'] ?? '', $this->serviceFilters, true));
            }
            if ($this->isEnvSortingEnabled()) {
                $variables = $variables->sortBy('key')->values();
            }

            $canViewValues = $this->canViewValues();
            $variables = $variables->map(fn (array $variable): array => [
                ...$variable,
                'value' => $canViewValues ? $variable['value'] : null,
                'is_value_hidden' => ! $canViewValues,
            ]);
        }

        if ($applyFilters) {
            $isPreview ? $this->hardcodedPreviewCache = $variables : $this->hardcodedCache = $variables;
        }

        return $variables;
    }

    /**
     * All::hardcodedEnvironmentVariableKeys().
     *
     * @return list<string>
     */
    private function hardcodedKeys(): array
    {
        if (! $this->showsHardcoded()) {
            return [];
        }
        $compose = $this->composeSource();
        if (blank($compose)) {
            return [];
        }

        $assignments = extractHardcodedEnvironmentVariables($compose);
        $editableKeys = $assignments->filter(fn (array $variable): bool => $this->isSelfReferencingComposeVariable($variable))->pluck('key')->unique();

        return $assignments
            ->reject(fn (array $variable): bool => $editableKeys->contains($variable['key']))
            ->pluck('key')
            ->reject(fn (string $key): bool => str($key)->startsWith(['SERVICE_FQDN_', 'SERVICE_URL_', 'SERVICE_NAME_'])
                || in_array($key, $this->serviceEndpointVariableKeys(), true))
            ->unique()
            ->values()
            ->all();
    }

    private function isSelfReferencingComposeVariable(array $variable): bool
    {
        if ($variable['is_passthrough'] ?? false) {
            return true;
        }
        $reference = $this->directComposeReference($variable['value'] ?? null);

        return $reference !== null && $reference['key'] === $variable['key'];
    }

    /**
     * All::composeInfoFor(): the default only for users who may update the resource.
     *
     * @return array{services: list<string>, default: ?string, operator: ?string, required: bool}|null
     */
    public function composeInfoFor(string $key): ?array
    {
        $composeInfo = dockerComposeEnvironmentVariableInfo($this->composeSource(), $key);
        if ($composeInfo !== null && ! $this->canUpdateResource()) {
            $composeInfo['default'] = null;
        }

        return $composeInfo;
    }

    /** @return list<string> */
    private function composeReferences(mixed $value): array
    {
        if (! is_string($value) || ! str_contains($value, '$')) {
            return [];
        }

        return extractDockerComposeEnvironmentVariableReferences($value)->all();
    }

    /** @return array{key: string, default: ?string, operator: ?string, required: bool}|null */
    private function directComposeReference(mixed $value): ?array
    {
        if (! is_string($value)) {
            return null;
        }
        if (preg_match('/^\$([A-Za-z_][A-Za-z0-9_]*)$/', $value, $bareMatch) === 1) {
            return ['key' => $bareMatch[1], 'default' => null, 'operator' => null, 'required' => false];
        }
        $balanced = extractBalancedBraceContent($value);
        if ($balanced === null || $balanced['start'] !== 1 || $balanced['end'] !== strlen($value) - 1) {
            return null;
        }
        $split = splitOnOperatorOutsideNested($balanced['content']);
        if ($split === null) {
            return ['key' => $balanced['content'], 'default' => null, 'operator' => null, 'required' => false];
        }

        return [
            'key' => $split['variable'],
            'default' => str_contains($split['operator'], '-') ? $split['default'] : null,
            'operator' => $split['operator'],
            'required' => str_contains($split['operator'], '?'),
        ];
    }
}
