<?php

namespace App\Livewire\Project\Shared\EnvironmentVariable;

use App\Models\Application;
use App\Models\EnvironmentVariable;
use App\Models\NodeWorkload;
use App\Models\Service;
use App\Services\ProjectConfig\ManagedResources;
use App\Support\ValidationPatterns;
use App\Traits\AuditsApplicationSettings;
use App\Traits\EnvironmentVariableProtection;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Illuminate\Support\Str;
use Livewire\Component;

class All extends Component
{
    use AuditsApplicationSettings, AuthorizesRequests, EnvironmentVariableProtection;

    public $resource;

    public string $resourceClass;

    public bool $showPreview = false;

    public ?string $variables = null;

    public ?string $variablesPreview = null;

    public string $view = 'normal';

    public string $search = '';

    public string $environmentFilter = 'all';

    /** @var list<string> */
    public array $variableFilters = [];

    /** @var list<string> */
    public array $serviceFilters = [];

    public string $tableSort = 'default';

    public int $page = 1;

    public int $perPage = 10;

    public function updatedPerPage(): void
    {
        $this->perPage = max(1, min(100, $this->perPage));

        $this->page = 1;
        $this->clearEnvironmentVariableCaches();
    }

    public bool $is_env_sorting_enabled = false;

    public bool $use_build_secrets = false;

    public bool $include_coolify_default_variables = true;

    public bool $redact_all_env_values_in_logs = true;

    /**
     * Environment variable rows are loaded after first paint via wire:init
     * so the surrounding configuration page can render immediately.
     */
    public bool $readyToLoad = false;

    public const SELECTION_RESET_EVENT = 'environment-variable-selection-reset';

    private const BULK_AVAILABILITY_FIELDS = ['is_buildtime', 'is_runtime'];

    private ?Collection $composeEnvironmentAssignments = null;

    private ?bool $canViewComposeContent = null;

    /** @var list<string>|null */
    private ?array $serviceEndpointVariableKeys = null;

    protected $listeners = [
        'saveKey' => 'submit',
        'refreshEnvs',
        'environmentVariableDeleted' => 'refreshEnvs',
    ];

    public function updatedSearch(): void
    {
        $this->page = 1;
        $this->clearEnvironmentVariableCaches();
    }

    public function focusComposeEnvironmentVariable(string $key): void
    {
        if (preg_match('/^[A-Za-z_][A-Za-z0-9_]*$/', $key) !== 1) {
            return;
        }

        $this->search = $key;
        $this->variableFilters = [];
        $this->serviceFilters = [];
        $this->environmentFilter = 'all';
        $this->page = 1;
        $this->clearEnvironmentVariableCaches();
    }

    private function clearEnvironmentVariableCaches(): void
    {
        unset($this->environmentVariables);
        unset($this->environmentVariablesPreview);
        unset($this->hardcodedEnvironmentVariables);
        unset($this->hardcodedEnvironmentVariablesPreview);
        unset($this->hasEnvironmentVariables);
        unset($this->environmentVariableRows);
        unset($this->environmentVariablePageRows);
        unset($this->environmentVariableRowCount);
        unset($this->environmentVariableLastPage);
        unset($this->currentEnvironmentVariablePage);

        $this->dispatch(self::SELECTION_RESET_EVENT);
    }

    public function mount()
    {
        $this->is_env_sorting_enabled = $this->resource instanceof NodeWorkload
            ? $this->resource->is_env_sorting_enabled === true
            : data_get($this->resource, 'settings.is_env_sorting_enabled', false);
        $this->use_build_secrets = data_get($this->resource, 'settings.use_build_secrets', false);
        $coolifyDefaultVariablesOwner = $this->resource instanceof Application ? $this->resource->settings : $this->resource;
        $this->include_coolify_default_variables = data_get($coolifyDefaultVariablesOwner, 'include_coolify_default_variables') !== false;
        if ($this->hasLogRedactionSetting()) {
            $this->redact_all_env_values_in_logs = $this->resource->redactsAllEnvValuesInLogs();
        }
        $this->resourceClass = get_class($this->resource);
        $resourceWithPreviews = [Application::class];
        $simpleDockerfile = filled(data_get($this->resource, 'dockerfile'));
        $hasGitRepository = filled(data_get($this->resource, 'git_repository'));
        if (str($this->resourceClass)->contains($resourceWithPreviews) && $hasGitRepository && ! $simpleDockerfile) {
            $this->showPreview = true;
        }
        // A Git cluster application has preview variables (decision 0025), shown like v4 shows them for an application.
        if ($this->resource instanceof NodeWorkload && $this->resource->canHavePreviews()) {
            $this->showPreview = true;
        }
        // Intentionally skip loading env vars / developer-view bulk text here.
        // loadEnvironmentVariables() is triggered from the frontend via wire:init.
    }

    /**
     * Frontend-initiated load of environment variables after the page shell paints.
     */
    public function loadEnvironmentVariables(): void
    {
        if ($this->readyToLoad) {
            return;
        }

        $this->readyToLoad = true;
        $this->clearEnvironmentVariableCaches();

        if ($this->view === 'dev') {
            $this->getDevView();
        }
    }

    /**
     * Applications, services, and standalone databases have the "Environment values in logs" setting.
     */
    public function hasLogRedactionSetting(): bool
    {
        return method_exists($this->resource, 'redactsAllEnvValuesInLogs');
    }

    public function saveLogRedactionSetting()
    {
        try {
            $this->authorize('manageEnvironment', $this->resource);
            $this->authorize('update', $this->resource);

            if ($this->resource instanceof Application) {
                $this->resource->settings->redact_all_env_values_in_logs = $this->redact_all_env_values_in_logs;
                $this->saveApplicationSettingsWithAudit($this->resource);
            } elseif ($this->hasLogRedactionSetting()) {
                // Services and databases use the Auditable trait, so saving records the changed field.
                $this->resource->redact_all_env_values_in_logs = $this->redact_all_env_values_in_logs;
                $this->resource->save();
            } else {
                return;
            }

            $this->dispatch('success', 'Log redaction setting updated.');
        } catch (\Throwable $e) {
            if ($this->hasLogRedactionSetting()) {
                $this->resource->refresh();
                $this->redact_all_env_values_in_logs = $this->resource->redactsAllEnvValuesInLogs();
            }

            return handleError($e, $this);
        }
    }

    public function instantSave()
    {
        try {
            $this->authorize('manageEnvironment', $this->resource);
            $this->authorize('update', $this->resource);

            $this->page = 1;
            if ($this->resource instanceof NodeWorkload) {
                // An image workload has no build, so only the order applies.
                $this->resource->is_env_sorting_enabled = $this->is_env_sorting_enabled;
                $this->resource->save();
            } else {
                $this->resource->settings->is_env_sorting_enabled = $this->is_env_sorting_enabled;
                $this->resource->settings->use_build_secrets = $this->use_build_secrets;
                if ($this->resource instanceof Application) {
                    $this->saveApplicationSettingsWithAudit($this->resource);
                } else {
                    $this->resource->settings->save();
                }
            }
            $this->clearEnvironmentVariableCaches();
            if ($this->readyToLoad && $this->view === 'dev') {
                $this->getDevView();
            }
            $this->dispatch('success', 'Environment variable settings updated.');
            $this->dispatch('configurationChanged');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function saveCoolifyDefaultVariables()
    {
        try {
            $this->authorize('manageEnvironment', $this->resource);
            $this->authorize('update', $this->resource);

            if ($this->resource instanceof Application) {
                $this->resource->settings->include_coolify_default_variables = $this->include_coolify_default_variables;
                $this->saveApplicationSettingsWithAudit($this->resource);
            } else {
                $this->resource->include_coolify_default_variables = $this->include_coolify_default_variables;
                $this->resource->save();
            }
            $this->dispatch('success', 'Environment variable settings updated.');
            $this->dispatch('configurationChanged');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function getEnvironmentVariablesProperty()
    {
        if (! $this->readyToLoad) {
            return collect();
        }

        return $this->getEnvironmentVariables(false);
    }

    public function getEnvironmentVariablesPreviewProperty()
    {
        if (! $this->readyToLoad) {
            return collect();
        }

        return $this->getEnvironmentVariables(true);
    }

    private function getEnvironmentVariables(bool $isPreview, bool $withSearch = true, bool $withValue = true): Collection
    {
        if ($isPreview && ! $this->supportsPreviewEnvironmentVariables()) {
            return collect();
        }

        // Full-value loads (dev view / tests) still use relationship queries.
        // List/table pagination uses fetchManagedEnvironmentVariables() without values.
        $query = $isPreview
            ? $this->resource->environment_variables_preview()
            : $this->resource->environment_variables();

        $query->orderByRaw("CASE WHEN is_required = true AND (value IS NULL OR value = '') THEN 0 ELSE 1 END");

        if ($withSearch && $this->searchTerm() !== '') {
            $escapedSearch = addcslashes(Str::lower($this->searchTerm()), '%_\\');

            $query->whereRaw("LOWER(key) LIKE ? ESCAPE '\\'", ['%'.$escapedSearch.'%']);
        }

        if ($this->is_env_sorting_enabled) {
            $query->orderBy('key');
        } else {
            $query->orderBy('order')->orderBy('id');
        }

        if (! $withValue) {
            $query->select(self::LIST_COLUMNS);
        }

        $variables = $query->get()->each(fn (EnvironmentVariable $environmentVariable) => $environmentVariable->setAppends([]));

        return $withValue
            ? $this->nullLockedValues($variables)
            : $variables;
    }

    private function searchTerm(): string
    {
        return trim($this->search);
    }

    private function supportsPreviewEnvironmentVariables(): bool
    {
        return $this->showPreview && ($this->resource instanceof Application || $this->resource instanceof NodeWorkload);
    }

    public function getHasEnvironmentVariablesProperty(): bool
    {
        if (! $this->readyToLoad) {
            return false;
        }

        return $this->environmentVariableRowCount > 0;
    }

    private function canViewEnvironmentValues(): bool
    {
        return auth()->user()?->can('viewSensitive', $this->resource) ?? false;
    }

    private function nullLockedValues($envs)
    {
        $hideValues = ! $this->canViewEnvironmentValues();

        $envs->each(function ($env) use ($hideValues) {
            if ($env->is_shown_once || $hideValues) {
                $env->value = null;
                $env->real_value = null;
            }
        });

        return $envs;
    }

    public function getIsSearchActiveProperty(): bool
    {
        return $this->searchTerm() !== '';
    }

    public function getHardcodedEnvironmentVariablesProperty()
    {
        if (! $this->readyToLoad) {
            return collect();
        }

        return $this->getHardcodedVariables(false);
    }

    public function getHardcodedEnvironmentVariablesPreviewProperty()
    {
        if (! $this->readyToLoad) {
            return collect();
        }

        return $this->getHardcodedVariables(true);
    }

    /**
     * Full in-memory row list. Prefer page/count helpers for UI rendering so large
     * variable sets stay cheap; this remains for tests and non-paginated callers.
     */
    public function getEnvironmentVariableRowsProperty(): Collection
    {
        if (! $this->readyToLoad) {
            return collect();
        }

        $rows = collect();

        foreach ($this->environmentVariableSegments() as $segment) {
            if ($segment['kind'] === 'managed') {
                $variables = $this->fetchManagedEnvironmentVariables($segment['is_preview'], null, null);
                $sameAsProductionIds = $this->previewVariableIdsWithProductionValues($variables);
                foreach ($variables as $environmentVariable) {
                    $rows->push($this->managedEnvironmentVariableRow($environmentVariable, $sameAsProductionIds));
                }

                continue;
            }

            $hardcoded = $segment['is_preview']
                ? $this->hardcodedEnvironmentVariablesPreview
                : $this->hardcodedEnvironmentVariables;

            foreach ($hardcoded->values() as $index => $environmentVariable) {
                $rows->push($this->hardcodedEnvironmentVariableRow(
                    $environmentVariable,
                    $segment['is_preview'],
                    $index,
                ));
            }
        }

        return $rows->values();
    }

    public function getEnvironmentVariablePageRowsProperty(): Collection
    {
        if (! $this->readyToLoad) {
            return collect();
        }

        $page = $this->currentEnvironmentVariablePage;
        $offset = max(0, ($page - 1) * $this->perPage);
        $remaining = $this->perPage;
        $rows = collect();

        foreach ($this->environmentVariableSegments() as $segment) {
            $segmentCount = $segment['count'];

            if ($segmentCount === 0) {
                continue;
            }

            if ($offset >= $segmentCount) {
                $offset -= $segmentCount;

                continue;
            }

            $take = min($remaining, $segmentCount - $offset);

            if ($segment['kind'] === 'managed') {
                $variables = $this->fetchManagedEnvironmentVariables($segment['is_preview'], $offset, $take);
                $sameAsProductionIds = $this->previewVariableIdsWithProductionValues($variables);
                foreach ($variables as $environmentVariable) {
                    $rows->push($this->managedEnvironmentVariableRow($environmentVariable, $sameAsProductionIds));
                }
            } else {
                $hardcoded = $segment['is_preview']
                    ? $this->hardcodedEnvironmentVariablesPreview
                    : $this->hardcodedEnvironmentVariables;

                foreach ($hardcoded->slice($offset, $take)->values() as $index => $environmentVariable) {
                    $rows->push($this->hardcodedEnvironmentVariableRow(
                        $environmentVariable,
                        $segment['is_preview'],
                        $offset + $index,
                    ));
                }
            }

            $remaining -= $take;
            $offset = 0;

            if ($remaining <= 0) {
                break;
            }
        }

        return $rows->values();
    }

    public function getEnvironmentVariableRowCountProperty(): int
    {
        if (! $this->readyToLoad) {
            return 0;
        }

        return collect($this->environmentVariableSegments())->sum('count');
    }

    public function getEnvironmentVariableLastPageProperty(): int
    {
        return max(1, (int) ceil($this->environmentVariableRowCount / $this->perPage));
    }

    public function getCurrentEnvironmentVariablePageProperty(): int
    {
        return min($this->page, $this->environmentVariableLastPage);
    }

    public function setEnvironmentFilter(string $filter): void
    {
        if (! in_array($filter, ['all', 'production', 'preview'], true)) {
            return;
        }

        $this->environmentFilter = $filter;
        $this->page = 1;
        $this->clearEnvironmentVariableCaches();
    }

    public function toggleVariableFilter(string $filter): void
    {
        if (! in_array($filter, ['all', 'managed', 'user', 'buildtime', 'runtime', 'multiline', 'literal'], true)) {
            return;
        }

        if ($filter === 'all') {
            $this->variableFilters = [];
        } elseif (in_array($filter, $this->variableFilters, true)) {
            $this->variableFilters = array_values(array_diff($this->variableFilters, [$filter]));
        } else {
            if ($filter === 'managed') {
                $this->variableFilters = array_values(array_diff($this->variableFilters, ['user']));
            } elseif ($filter === 'user') {
                $this->variableFilters = array_values(array_diff($this->variableFilters, ['managed']));
            }
            $this->variableFilters[] = $filter;
        }

        $this->page = 1;
        $this->clearEnvironmentVariableCaches();
    }

    public function setTableSort(string $sort): void
    {
        if (! in_array($sort, ['default', 'name_asc', 'name_desc'], true)) {
            return;
        }

        $this->tableSort = $sort;
        $this->page = 1;
        $this->clearEnvironmentVariableCaches();
    }

    public function toggleServiceFilter(string $service): void
    {
        if (! in_array($service, $this->serviceFilterOptions, true)) {
            return;
        }

        $this->serviceFilters = in_array($service, $this->serviceFilters, true)
            ? array_values(array_diff($this->serviceFilters, [$service]))
            : [...$this->serviceFilters, $service];
        $this->page = 1;
        $this->clearEnvironmentVariableCaches();
    }

    public function clearFilters(): void
    {
        $this->variableFilters = [];
        $this->serviceFilters = [];
        $this->environmentFilter = 'all';
        $this->page = 1;
        $this->clearEnvironmentVariableCaches();
    }

    /**
     * The raw compose, or else the generated compose with its locked values redacted, because it holds resolved values.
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

    public function bulkUpdateAvailability(string $field, bool $value, array $ids): void
    {
        try {
            $this->authorize('manageEnvironment', $this->resource);

            if (! in_array($field, self::BULK_AVAILABILITY_FIELDS, true)) {
                throw new \InvalidArgumentException('Only build time and runtime availability can be changed in bulk.');
            }

            $ids = collect($ids)
                ->filter(fn (mixed $id): bool => is_int($id) || (is_string($id) && ctype_digit($id)))
                ->map(fn (int|string $id): int => (int) $id)
                ->unique()
                ->values();

            if ($ids->isEmpty()) {
                $this->dispatch('error', 'Select at least one environment variable first.');

                return;
            }

            $this->ensureEnvironmentVariablesLoaded();
            $visibleIdsBefore = $this->visibleManagedRowIds();

            $updatedIds = EnvironmentVariable::query()
                ->where('resourceable_type', $this->resource->getMorphClass())
                ->where('resourceable_id', $this->resource->id)
                ->whereIn('id', $ids->all())
                ->get()
                ->reject(fn (EnvironmentVariable $environmentVariable): bool => $this->isAvailabilityLocked($environmentVariable))
                ->filter(fn (EnvironmentVariable $environmentVariable): bool => (bool) $environmentVariable->{$field} !== $value)
                ->each(function (EnvironmentVariable $environmentVariable) use ($field, $value): void {
                    $environmentVariable->{$field} = $value;
                    $environmentVariable->save();
                })
                ->map(fn (EnvironmentVariable $environmentVariable): int => (int) $environmentVariable->id)
                ->values()
                ->all();

            $this->clearEnvironmentVariableCaches();

            if ($updatedIds === []) {
                $this->dispatch('info', 'The selected environment variables already have this availability.');

                return;
            }

            // Rows do not listen to refreshEnvs. Refresh them only when the update keeps the same rows
            // on the page: a row that a filter now hides must not get an update (snapshot race).
            if ($this->visibleManagedRowIds() === $visibleIdsBefore) {
                $this->dispatch('refresh')->to(Show::class);
            }

            $label = $field === 'is_buildtime' ? 'Build time' : 'Runtime';
            $count = count($updatedIds);
            $this->dispatch('success', sprintf(
                '%s availability updated for %d %s.',
                $label,
                $count,
                Str::plural('environment variable', $count),
            ));
            $this->dispatch('envsUpdated');
            $this->dispatch('configurationChanged');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    private function isAvailabilityLocked(EnvironmentVariable $environmentVariable): bool
    {
        if (str($environmentVariable->key)->startsWith(['SERVICE_FQDN', 'SERVICE_URL', 'SERVICE_NAME'])) {
            return true;
        }

        return $this->resource->type() === 'standalone-redis'
            && in_array($environmentVariable->key, ['REDIS_PASSWORD', 'REDIS_USERNAME'], true);
    }

    /** @return list<int> */
    private function visibleManagedRowIds(): array
    {
        return $this->environmentVariablePageRows
            ->filter(fn (array $row): bool => $row['kind'] === 'managed')
            ->map(fn (array $row): int => (int) $row['environmentVariable']->id)
            ->values()
            ->all();
    }

    public function getServiceFilterOptionsProperty(): array
    {
        $compose = $this->composeSource();
        if (blank($compose)) {
            return [];
        }

        return extractHardcodedEnvironmentVariables($compose)
            ->pluck('service_name')
            ->filter()
            ->unique()
            ->sort()
            ->values()
            ->all();
    }

    public function setEnvironmentVariablePage(int $page): void
    {
        $this->page = max(1, min($page, $this->environmentVariableLastPage));
        $this->clearEnvironmentVariableCaches();
    }

    public function previousEnvironmentVariablePage(): void
    {
        $this->setEnvironmentVariablePage($this->currentEnvironmentVariablePage - 1);
    }

    public function nextEnvironmentVariablePage(): void
    {
        $this->setEnvironmentVariablePage($this->currentEnvironmentVariablePage + 1);
    }

    /**
     * Ordered segments used for pagination: production managed → production hardcoded
     * → preview managed → preview hardcoded.
     *
     * @return list<array{kind: string, is_preview: bool, count: int}>
     */
    private function environmentVariableSegments(): array
    {
        $includeProduction = $this->environmentFilter === 'all' || $this->environmentFilter === 'production';
        $includePreview = $this->supportsPreviewEnvironmentVariables()
            && ($this->environmentFilter === 'all' || $this->environmentFilter === 'preview');

        $segments = [];

        if ($includeProduction) {
            $segments[] = [
                'kind' => 'managed',
                'is_preview' => false,
                'count' => $this->countManagedEnvironmentVariables(false),
            ];

            if ($this->includesHardcodedVariables() && $this->showsHardcodedEnvironmentVariables()) {
                $segments[] = [
                    'kind' => 'hardcoded',
                    'is_preview' => false,
                    'count' => $this->hardcodedEnvironmentVariables->count(),
                ];
            }

        }

        if ($includePreview) {
            $segments[] = [
                'kind' => 'managed',
                'is_preview' => true,
                'count' => $this->countManagedEnvironmentVariables(true),
            ];

            if ($this->includesHardcodedVariables() && $this->showsHardcodedEnvironmentVariables()) {
                $segments[] = [
                    'kind' => 'hardcoded',
                    'is_preview' => true,
                    'count' => $this->hardcodedEnvironmentVariablesPreview->count(),
                ];
            }

        }

        return $segments;
    }

    private function managedEnvironmentVariablesQuery(bool $isPreview): Builder
    {
        $query = EnvironmentVariable::query()
            ->where('resourceable_type', $this->resource->getMorphClass())
            ->where('resourceable_id', $this->resource->id)
            ->where('is_preview', $isPreview);

        $hardcodedKeys = $this->hardcodedEnvironmentVariableKeys();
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

        $missingRequiredIds = $this->missingRequiredEnvironmentVariableIds($isPreview);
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
        } elseif ($this->is_env_sorting_enabled) {
            $query->orderBy('key');
        } else {
            $query->orderBy('order')->orderBy('id');
        }

        return $query;
    }

    /** @return list<int> */
    private function missingRequiredEnvironmentVariableIds(bool $isPreview): array
    {
        return EnvironmentVariable::query()
            ->where('resourceable_type', $this->resource->getMorphClass())
            ->where('resourceable_id', $this->resource->id)
            ->where('is_preview', $isPreview)
            ->where('is_required', true)
            ->get()
            ->filter(fn (EnvironmentVariable $environmentVariable): bool => $environmentVariable->is_really_required)
            ->pluck('id')
            ->map(fn (int|string $id): int => (int) $id)
            ->values()
            ->all();
    }

    private function countManagedEnvironmentVariables(bool $isPreview): int
    {
        if ($isPreview && ! $this->supportsPreviewEnvironmentVariables()) {
            return 0;
        }

        return $this->managedEnvironmentVariablesQuery($isPreview)->count();
    }

    /**
     * Columns needed to render the table row / nested Show component without decrypting secrets.
     * The encrypted `value` column is intentionally omitted until edit/dev view loads it.
     *
     * @var list<string>
     */
    private const LIST_COLUMNS = [
        'id',
        'uuid',
        'key',
        'comment',
        'order',
        'is_preview',
        'is_multiline',
        'is_literal',
        'is_runtime',
        'is_buildtime',
        'is_required',
        'is_shown_once',
        'is_shared',
        'is_file_secret',
        'secret_file_uid',
        'secret_file_gid',
        'secret_file_mode',
        'config_meta',
        'compose_services',
        'resourceable_type',
        'resourceable_id',
        'created_at',
        'updated_at',
        'version',
    ];

    private function fetchManagedEnvironmentVariables(?bool $isPreview, ?int $offset, ?int $limit, bool $withValue = false): Collection
    {
        if ($isPreview === true && ! $this->supportsPreviewEnvironmentVariables()) {
            return collect();
        }

        if ($isPreview === null) {
            $variables = collect();

            if ($this->environmentFilter === 'all' || $this->environmentFilter === 'production') {
                $variables = $variables->concat($this->fetchManagedEnvironmentVariables(false, null, null, $withValue));
            }

            if ($this->supportsPreviewEnvironmentVariables()
                && ($this->environmentFilter === 'all' || $this->environmentFilter === 'preview')) {
                $variables = $variables->concat($this->fetchManagedEnvironmentVariables(true, null, null, $withValue));
            }

            return $variables->values();
        }

        $query = $this->managedEnvironmentVariablesQuery($isPreview);

        if (! $withValue) {
            $query->select(self::LIST_COLUMNS);
        }

        if ($offset !== null) {
            $query->skip($offset);
        }

        if ($limit !== null) {
            $query->take($limit);
        }

        $variables = $query->get()->each(function (EnvironmentVariable $environmentVariable) {
            // Prevent accidental real_value / is_shared accessor work during Livewire hydration.
            $environmentVariable->setAppends([]);
        });

        return $withValue
            ? $this->nullLockedValues($variables)
            : $variables;
    }

    /** @param  array<int, int>  $sameAsProductionIds */
    private function managedEnvironmentVariableRow(EnvironmentVariable $environmentVariable, array $sameAsProductionIds): array
    {
        return [
            'id' => 'environment-'.$environmentVariable->id,
            'kind' => 'managed',
            'scope' => $environmentVariable->is_preview ? 'preview' : 'production',
            'environmentVariable' => $environmentVariable,
            'composeInfo' => $this->composeInfoFor($environmentVariable->key),
            'sameAsProduction' => $environmentVariable->is_preview
                && in_array($environmentVariable->id, $sameAsProductionIds, true),
        ];
    }

    /**
     * Compared on the server, so the "Production value" badge sends no values to the browser.
     * Only the given (visible) preview variables are compared.
     *
     * @return array<int, int>
     */
    private function previewVariableIdsWithProductionValues(Collection $variables): array
    {
        // A preview of a cluster application resolves production values at deploy, so no row copies one.
        if (! $this->supportsPreviewEnvironmentVariables() || ! $this->resource instanceof Application) {
            return [];
        }

        $previewIds = $variables
            ->filter(fn (EnvironmentVariable $environmentVariable): bool => $environmentVariable->is_preview)
            ->map(fn (EnvironmentVariable $environmentVariable): int => (int) $environmentVariable->id)
            ->values()
            ->all();

        return $this->resource->previewEnvironmentVariableIdsWithProductionValues($previewIds);
    }

    private function hardcodedEnvironmentVariableRow(array $environmentVariable, bool $isPreview, int $index): array
    {
        $scope = $isPreview ? 'preview' : 'production';
        $references = $this->composeReferences($environmentVariable['value'] ?? null);
        $environmentVariable['compose_type'] = $references === [] ? 'literal' : 'derived';
        $environmentVariable['references'] = $references;

        return [
            'id' => 'hardcoded-'.$scope.'-'.$environmentVariable['key'].'-'.($environmentVariable['service_name'] ?? 'default').'-'.$index,
            'kind' => 'hardcoded',
            'scope' => $scope,
            'environmentVariable' => $environmentVariable,
        ];
    }

    private function showsHardcodedEnvironmentVariables(): bool
    {
        return $this->resource->type() === 'service' || $this->resource?->build_pack === 'dockercompose';
    }

    private function includesHardcodedVariables(): bool
    {
        return ! in_array('user', $this->variableFilters, true)
            && collect($this->variableFilters)->intersect(['buildtime', 'runtime', 'multiline', 'literal'])->isEmpty();
    }

    protected function getHardcodedVariables(bool $isPreview)
    {
        if ($isPreview && ! $this->supportsPreviewEnvironmentVariables()) {
            return collect([]);
        }

        // Only for services and docker-compose applications
        if ($this->resource->type() !== 'service' &&
            ($this->resourceClass !== 'App\Models\Application' ||
             ($this->resourceClass === 'App\Models\Application' && $this->resource->build_pack !== 'dockercompose'))) {
            return collect([]);
        }

        $dockerComposeRaw = $this->composeSource();

        if (blank($dockerComposeRaw)) {
            return collect([]);
        }

        // Extract all hard-coded variables
        $hardcodedVars = extractHardcodedEnvironmentVariables($dockerComposeRaw);

        // Compose self-references are inputs supplied through Coolify's .env file,
        // not hard-coded values. Keep them editable in the environment variables UI.
        $hardcodedVars = $hardcodedVars->reject(
            fn (array $variable): bool => $this->isSelfReferencingComposeVariable($variable)
        );

        // Filter out magic variables (SERVICE_FQDN_*, SERVICE_URL_*, SERVICE_NAME_*)
        $hardcodedVars = $hardcodedVars->filter(function ($var) {
            $key = $var['key'];

            return ! str($key)->startsWith(['SERVICE_FQDN_', 'SERVICE_URL_', 'SERVICE_NAME_'])
                && ! in_array($key, $this->serviceEndpointVariableKeys(), true);
        });

        if ($this->searchTerm() !== '') {
            $hardcodedVars = $hardcodedVars->filter(function ($var) {
                return str($var['key'])->contains($this->searchTerm(), true);
            });
        }

        if ($this->serviceFilters !== []) {
            $hardcodedVars = $hardcodedVars->filter(
                fn ($var) => in_array($var['service_name'] ?? '', $this->serviceFilters, true)
            );
        }

        // Apply sorting based on is_env_sorting_enabled
        if ($this->is_env_sorting_enabled) {
            $hardcodedVars = $hardcodedVars->sortBy('key')->values();
        }
        // Otherwise keep order from docker-compose file

        $canViewValues = $this->canViewEnvironmentValues();

        return $hardcodedVars->map(fn (array $variable): array => [
            ...$variable,
            'value' => $canViewValues ? $variable['value'] : null,
            'is_value_hidden' => ! $canViewValues,
        ]);
    }

    /** @return list<string> */
    private function hardcodedEnvironmentVariableKeys(): array
    {
        if (! $this->showsHardcodedEnvironmentVariables()) {
            return [];
        }

        $dockerComposeRaw = $this->composeSource();

        if (blank($dockerComposeRaw)) {
            return [];
        }

        $assignments = extractHardcodedEnvironmentVariables($dockerComposeRaw);
        $editableKeys = $assignments
            ->filter(fn (array $variable): bool => $this->isSelfReferencingComposeVariable($variable))
            ->pluck('key')
            ->unique();

        return $assignments
            ->reject(fn (array $variable): bool => $editableKeys->contains($variable['key']))
            ->pluck('key')
            ->reject(fn (string $key): bool => str($key)->startsWith(['SERVICE_FQDN_', 'SERVICE_URL_', 'SERVICE_NAME_'])
                || in_array($key, $this->serviceEndpointVariableKeys(), true))
            ->unique()
            ->values()
            ->all();
    }

    /**
     * Endpoint URLs are edited on the Domains page, which overwrites these variables.
     *
     * @return list<string>
     */
    private function serviceEndpointVariableKeys(): array
    {
        if (! $this->resource instanceof Service) {
            return [];
        }

        return $this->serviceEndpointVariableKeys ??= $this->resource->endpointVariableKeys();
    }

    private function isSelfReferencingComposeVariable(array $variable): bool
    {
        if ($variable['is_passthrough'] ?? false) {
            return true;
        }

        $reference = $this->directComposeReference($variable['value'] ?? null);

        return $reference !== null && $reference['key'] === $variable['key'];
    }

    /** @return array{services: list<string>, default: ?string, operator: ?string, required: bool}|null */
    private function composeInfoFor(string $key): ?array
    {
        $composeInfo = dockerComposeEnvironmentVariableInfo(
            $this->composeSource(),
            $key
        );

        if ($composeInfo !== null && ! $this->canViewComposeContent()) {
            $composeInfo['default'] = null;
        }

        return $composeInfo;
    }

    /**
     * Compose defaults are compose content, which only users who can update the resource may see.
     */
    private function canViewComposeContent(): bool
    {
        return $this->canViewComposeContent ??= ManagedResources::canUpdateIgnoringFile(auth()->user(), $this->resource);
    }

    private function composeEnvironmentAssignments(): Collection
    {
        if ($this->composeEnvironmentAssignments !== null) {
            return $this->composeEnvironmentAssignments;
        }

        $dockerCompose = $this->composeSource();

        return $this->composeEnvironmentAssignments = blank($dockerCompose)
            ? collect()
            : extractHardcodedEnvironmentVariables($dockerCompose);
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

        $balancedReference = extractBalancedBraceContent($value);
        if ($balancedReference === null || $balancedReference['start'] !== 1 || $balancedReference['end'] !== strlen($value) - 1) {
            return null;
        }

        $splitReference = splitOnOperatorOutsideNested($balancedReference['content']);
        if ($splitReference === null) {
            return [
                'key' => $balancedReference['content'],
                'default' => null,
                'operator' => null,
                'required' => false,
            ];
        }

        return [
            'key' => $splitReference['variable'],
            'default' => str_contains($splitReference['operator'], '-') ? $splitReference['default'] : null,
            'operator' => $splitReference['operator'],
            'required' => str_contains($splitReference['operator'], '?'),
        ];
    }

    public function getDevView()
    {
        $this->variables = $this->formatEnvironmentVariables($this->getEnvironmentVariables(false, false));
        if ($this->showPreview) {
            $this->variablesPreview = $this->formatEnvironmentVariables($this->getEnvironmentVariables(true, false));
        }
    }

    private function formatEnvironmentVariables($variables)
    {
        $canViewValues = $this->canViewEnvironmentValues();
        $withContainers = composeServiceNamesForEnvironmentScope($this->resource) !== [];

        return $variables
            ->reject(fn ($item): bool => $this->isProtectedEnvironmentVariable($item->key) || in_array($item->key, $this->serviceEndpointVariableKeys(), true))
            ->map(fn ($item) => $this->composeDefaultHint($item).formatEnvVariableForDevView($item, $canViewValues, $withContainers))
            ->join("\n");
    }

    /**
     * An empty value makes the deployment use the Compose default, so show that default above the line.
     */
    private function composeDefaultHint(EnvironmentVariable $variable): string
    {
        if (filled($variable->value) || ! $this->showsHardcodedEnvironmentVariables()) {
            return '';
        }

        $default = $this->composeInfoFor($variable->key)['default'] ?? null;
        if (blank($default) || str_contains($default, "\n")) {
            return '';
        }

        return "# Compose default: {$default}\n";
    }

    public function switch()
    {
        $this->authorize('view', $this->resource);
        $this->view = $this->view === 'normal' ? 'dev' : 'normal';
        if ($this->view === 'dev') {
            $this->ensureEnvironmentVariablesLoaded();
            $this->getDevView();
        }
    }

    public function submit($data = null)
    {
        // Parse before the save, so that an invalid "# coolify:" line changes nothing and keeps the edited text.
        try {
            $this->authorize('manageEnvironment', $this->resource);
            $this->ensureEnvironmentVariablesLoaded();
            if ($data === null) {
                $composeServiceNames = composeServiceNamesForEnvironmentScope($this->resource);
                $allowContainers = $composeServiceNames !== [];
                $variables = $this->normalizeEnvironmentVariables(parseEnvDevView($this->variables, EnvironmentVariable::DEV_VIEW_FLAG_DEFAULTS, $allowContainers));
                $this->ensureKnownComposeServices($variables, false, $composeServiceNames);
                $previewVariables = [];
                if ($this->showPreview) {
                    try {
                        $previewVariables = $this->normalizeEnvironmentVariables(parseEnvDevView($this->variablesPreview, EnvironmentVariable::DEV_VIEW_FLAG_DEFAULTS, $allowContainers));
                        $this->ensureKnownComposeServices($previewVariables, true, $composeServiceNames);
                    } catch (\InvalidArgumentException $e) {
                        throw new \InvalidArgumentException('Preview deployments: '.$e->getMessage(), previous: $e);
                    }
                }
            }
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }

        try {
            if ($data === null) {
                $this->handleBulkSubmit($variables, $previewVariables);
            } else {
                $this->handleSingleSubmit($data);
            }

            $this->updateOrder();
            if ($this->view === 'dev') {
                $this->getDevView();
            }
        } catch (\Throwable $e) {
            return handleError($e, $this);
        } finally {
            $this->refreshEnvs();
        }
    }

    /**
     * A "containers=" flag may name the services of the Compose file, and the names that the variable
     * already has, so that a service removed from the Compose file does not block the save.
     *
     * @param  array<string, array{settings: array<string, mixed>}>  $variables
     * @param  list<string>  $composeServiceNames
     */
    private function ensureKnownComposeServices(array $variables, bool $isPreview, array $composeServiceNames): void
    {
        $method = $isPreview ? 'environment_variables_preview' : 'environment_variables';
        $storedScopes = $this->resource->$method()->whereNotNull('compose_services')->pluck('compose_services', 'key');

        foreach ($variables as $key => $data) {
            $unknown = array_diff($data['settings']['compose_services'] ?? [], $composeServiceNames, $storedScopes[$key] ?? []);
            if ($unknown !== []) {
                throw new \InvalidArgumentException("{$key}: unknown container \"".implode('", "', $unknown).'". Containers in the Compose file: '.implode(', ', $composeServiceNames).'.');
            }
        }
    }

    private function ensureEnvironmentVariablesLoaded(): void
    {
        if (! $this->readyToLoad) {
            $this->loadEnvironmentVariables();
        }
    }

    private function updateOrder()
    {
        $variables = $this->normalizeEnvironmentVariables(parseEnvFormatToArray($this->variables));
        $order = 1;
        foreach ($variables as $key => $value) {
            $env = $this->resource->environment_variables()->where('key', $key)->first();
            if ($env) {
                $env->order = $order;
                $env->save();
            }
            $order++;
        }

        if ($this->showPreview) {
            $previewVariables = $this->normalizeEnvironmentVariables(parseEnvFormatToArray($this->variablesPreview));
            $order = 1;
            foreach ($previewVariables as $key => $value) {
                $env = $this->resource->environment_variables_preview()->where('key', $key)->first();
                if ($env) {
                    $env->order = $order;
                    $env->save();
                }
                $order++;
            }
        }
    }

    private function handleBulkSubmit(array $variables, array $previewVariables)
    {
        $changesMade = false;
        $errorOccurred = false;

        // Try to delete removed variables
        $deletedCount = $this->deleteRemovedVariables(false, $variables);
        if ($deletedCount > 0) {
            $changesMade = true;
        } elseif ($deletedCount < 0) {
            $errorOccurred = true;
        }

        // Update or create variables
        $updatedCount = $this->updateOrCreateVariables(false, $variables);
        if ($updatedCount > 0) {
            $changesMade = true;
        }

        if ($this->showPreview) {
            // Try to delete removed preview variables
            $deletedPreviewCount = $this->deleteRemovedVariables(true, $previewVariables);
            if ($deletedPreviewCount > 0) {
                $changesMade = true;
            } elseif ($deletedPreviewCount < 0) {
                $errorOccurred = true;
            }

            // Update or create preview variables
            $updatedPreviewCount = $this->updateOrCreateVariables(true, $previewVariables);
            if ($updatedPreviewCount > 0) {
                $changesMade = true;
            }
        }

        // Only show success message if changes were actually made and no errors occurred
        if ($changesMade && ! $errorOccurred) {
            $this->dispatch('success', 'Environment variables updated.');
        }
    }

    private function handleSingleSubmit($data)
    {
        $data['key'] = ValidationPatterns::validatedEnvironmentVariableKey($data['key']);
        $found = EnvironmentVariable::query()
            ->forResourceKey($this->resource->getMorphClass(), $this->resource->id, (bool) ($data['is_preview'] ?? false), $data['key'])
            ->exists();
        if ($found) {
            $this->dispatch('error', 'Environment variable already exists.');

            return;
        }

        $maxOrder = (($data['is_preview'] ?? false) ? $this->resource->environment_variables_preview() : $this->resource->environment_variables())->max('order') ?? 0;
        $environment = $this->createEnvironmentVariable($data);
        $environment->order = $maxOrder + 1;
        $environment->save();

        $this->clearEnvironmentVariableCaches();

        $this->dispatch('success', 'Environment variable added.');
    }

    private function createEnvironmentVariable($data)
    {
        $environment = new EnvironmentVariable;
        $environment->key = $data['key'];
        $environment->value = $data['value'];
        $environment->is_multiline = $data['is_multiline'] ?? false;
        $environment->is_literal = $data['is_literal'] ?? false;
        $environment->is_runtime = $data['is_runtime'] ?? true;
        $environment->is_buildtime = $data['is_buildtime'] ?? true;
        $environment->is_preview = $data['is_preview'] ?? false;
        $environment->comment = $data['comment'] ?? null;
        $environment->copyValueToPreview = isset($data['copy_value_to_preview']) ? (bool) $data['copy_value_to_preview'] : null;
        $environment->resourceable_id = $this->resource->id;
        $environment->resourceable_type = $this->resource->getMorphClass();

        return $environment;
    }

    private function deleteRemovedVariables($isPreview, $variables)
    {
        $method = $isPreview ? 'environment_variables_preview' : 'environment_variables';

        // Get all environment variables that will be deleted
        $variablesToDelete = $this->resource->$method()->whereNotIn('key', array_keys($variables))->get();

        // Generated Compose variables are managed by Coolify and must survive a bulk
        // replacement even when they are omitted from the pasted environment file.
        $variablesToDelete = $variablesToDelete->reject(
            fn (EnvironmentVariable $environmentVariable): bool => $this->isProtectedEnvironmentVariable($environmentVariable->key)
                || in_array($environmentVariable->key, $this->serviceEndpointVariableKeys(), true)
        );

        // If there are no variables to delete, return 0
        if ($variablesToDelete->isEmpty()) {
            return 0;
        }

        // Check if any of these variables are used in Docker Compose
        if ($this->resource->type() === 'service' || $this->resource->build_pack === 'dockercompose') {
            foreach ($variablesToDelete as $envVar) {
                [$isUsed, $reason] = $this->isEnvironmentVariableUsedInDockerCompose($envVar->key, $this->resource->docker_compose);

                if ($isUsed) {
                    $this->dispatch('error', "Cannot delete environment variable '{$envVar->key}' <br><br>Please remove it from the Docker Compose file first.");

                    return -1;
                }
            }
        }

        // If we get here, no variables are used in Docker Compose, so we can delete them.
        // Delete each model, so the audit log records each deletion.
        $variablesToDelete->each->delete();

        return $variablesToDelete->count();
    }

    private function normalizeEnvironmentVariables(array $variables): array
    {
        $normalizedVariables = [];

        foreach ($variables as $key => $data) {
            $normalizedKey = ValidationPatterns::validatedEnvironmentVariableKey((string) $key);

            if (array_key_exists($normalizedKey, $normalizedVariables)) {
                throw new \InvalidArgumentException("Duplicate environment variable key after normalization: {$normalizedKey}.");
            }

            $normalizedVariables[$normalizedKey] = $data;
        }

        return $normalizedVariables;
    }

    private function updateOrCreateVariables($isPreview, $variables)
    {
        $count = 0;
        foreach ($variables as $key => $data) {
            if (str($key)->startsWith('SERVICE_FQDN') || str($key)->startsWith('SERVICE_URL') || str($key)->startsWith('SERVICE_NAME')) {
                continue;
            }

            // Extract value and comment from parsed data
            // Handle both array format ['value' => ..., 'comment' => ...] and plain string values
            $value = is_array($data) ? ($data['value'] ?? '') : $data;
            $comment = is_array($data) ? ($data['comment'] ?? null) : null;

            $method = $isPreview ? 'environment_variables_preview' : 'environment_variables';
            // A key can have copies from earlier duplicate saves. Each copy gets the saved value,
            // so that a deployment uses this value whichever copy it reads last.
            $copies = $this->resource->$method()->where('key', $key)->get();

            foreach ($copies as $found) {
                if (! $found->is_shown_once && ! $found->is_multiline && formatEnvValueForDevView($found->value) !== null) {
                    $changed = false;

                    // Update value if it changed
                    if ($found->value !== $value) {
                        $found->value = $value;
                        $changed = true;
                    }

                    // Only update comment from inline comment if one is provided (overwrites existing)
                    // If $comment is null, don't touch existing comment field to preserve it
                    if ($comment !== null && $found->comment !== $comment) {
                        $found->comment = $comment;
                        $changed = true;
                    }

                    // Flags change only when a "# coolify:" line sets them
                    $found->fill($data['settings']);

                    if ($changed || $found->isDirty()) {
                        $found->save();
                        $count++;
                    }
                }
            }

            if ($copies->isEmpty()) {
                $environment = new EnvironmentVariable;
                $environment->key = $key;
                $environment->value = $value;
                $environment->comment = $comment; // Set comment from inline comment
                $environment->is_multiline = false;
                $environment->fill($data['settings']);
                $environment->is_preview = $isPreview;
                $environment->resourceable_id = $this->resource->id;
                $environment->resourceable_type = $this->resource->getMorphClass();

                $environment->save();
                $count++;
            }
        }

        return $count;
    }

    public function refreshEnvs()
    {
        $this->resource->refresh();
        $this->readyToLoad = true;
        $this->clearEnvironmentVariableCaches();
        if ($this->view === 'dev') {
            $this->getDevView();
        }
        $this->dispatch('configurationChanged');
    }
}
