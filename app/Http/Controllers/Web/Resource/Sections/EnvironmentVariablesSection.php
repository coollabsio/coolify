<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\EnvironmentVariables\EnvironmentVariableController;
use App\Http\Controllers\Web\Resource\EnvironmentVariables\SecretManagerController;
use App\Models\Application;
use App\Models\EnvironmentVariable;
use App\Models\NodeWorkload;
use App\Models\User;
use App\Support\EnvironmentVariables\ResourceEnvironmentVariableTable;
use App\Traits\EnvironmentVariableAnalyzer;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;

/**
 * The "Environment variables" section of applications, databases, and services: Livewire
 * Project\Shared\EnvironmentVariable\All (with Show, ShowHardcoded, and Add) and Project\Shared\SecretManagerLinks.
 * Svelte: components/resource/sections/EnvironmentVariables.svelte with components/env-vars/*.
 *
 * The table state (search, filters, sort, page, page size, developer view) is in the query string of the page
 * (env_search, env_filters[], env_services[], env_scope, env_sort, env_page, env_per_page, env_view), so a partial
 * reload of `sectionProps` keeps it. Rows carry no values: a row loads its value when the edit dialog opens
 * (EnvironmentVariableController::values), with the redaction of Show::loadValues().
 */
class EnvironmentVariablesSection extends Controller implements ResourceSection, SectionRoutes
{
    use EnvironmentVariableAnalyzer;

    public static function routeNames(): array
    {
        return ['project.application.environment-variables', 'project.database.environment-variables', 'project.service.environment-variables'];
    }

    public static function component(): string
    {
        return 'EnvironmentVariables';
    }

    public static function routes(string $type): void
    {
        EnvironmentVariableController::routes($type);
        SecretManagerController::routes($type);
    }

    /**
     * The table of the request's query string (All's state).
     *
     * @param  string  $prefix  The prefix of the query parameters: a stack page has one table for each service.
     */
    public static function table(Model $resource, Request $request, string $prefix = 'env_'): ResourceEnvironmentVariableTable
    {
        $filters = array_values(array_intersect(ResourceEnvironmentVariableTable::VARIABLE_FILTERS, array_map('strval', (array) $request->query("{$prefix}filters", []))));
        // All::toggleVariableFilter(): managed and user-defined exclude each other.
        if (in_array('managed', $filters, true) && in_array('user', $filters, true)) {
            $filters = array_values(array_diff($filters, ['user']));
        }
        $scope = (string) $request->query("{$prefix}scope", 'all');
        $sort = (string) $request->query("{$prefix}sort", 'default');

        $table = new ResourceEnvironmentVariableTable(
            resource: $resource,
            user: $request->user(),
            search: is_string($request->query("{$prefix}search")) ? $request->query("{$prefix}search") : '',
            variableFilters: $filters,
            serviceFilters: [],
            environmentFilter: in_array($scope, ResourceEnvironmentVariableTable::ENVIRONMENT_FILTERS, true) ? $scope : 'all',
            tableSort: in_array($sort, ResourceEnvironmentVariableTable::SORTS, true) ? $sort : 'default',
            page: max(1, (int) $request->query("{$prefix}page", 1)),
            perPage: max(1, min(100, (int) $request->query("{$prefix}per_page", 10))),
        );
        // All::toggleServiceFilter(): only services of the Compose file.
        $services = array_values(array_intersect($table->serviceFilterOptions(), array_map('strval', (array) $request->query("{$prefix}services", []))));

        return $services === [] ? $table : new ResourceEnvironmentVariableTable(
            $resource, $request->user(), $table->search, $table->variableFilters, $services, $table->environmentFilter, $table->tableSort, $table->page, $table->perPage,
        );
    }

    public static function props(Model $resource, Request $request): array
    {
        $type = str($request->route()->getName())->after('project.')->before('.')->value();

        return self::panel($resource, $request, $type, $request->route()->parameters());
    }

    /**
     * Everything that Livewire All shows for one resource. ClusterEnvironmentVariablesSection renders it for a cluster
     * application, and for each service of a stack.
     *
     * @param  array<string, string>  $parameters  The route parameters of the resource.
     * @return array<string, mixed>
     */
    public static function panel(Model $resource, Request $request, string $type, array $parameters, string $prefix = 'env_'): array
    {
        /** @var User|null $user */
        $user = $request->user();
        $canManage = Gate::allows('manageEnvironment', $resource);
        $table = self::table($resource, $request, $prefix);
        $view = $canManage && $request->query("{$prefix}view") === 'dev' ? 'dev' : 'normal';
        $isApplication = $resource instanceof Application;
        $settingsOwner = $isApplication ? $resource->settings : $resource;
        $hasLogRedaction = method_exists($resource, 'redactsAllEnvValuesInLogs');

        $rows = [];
        $resourceType = $resource->type();
        $composeServiceNames = composeServiceNamesForEnvironmentScope($resource);
        foreach ($table->pageRows() as $row) {
            $rows[] = $row['kind'] === 'managed'
                ? ['kind' => 'managed', 'scope' => $row['scope'], 'env' => self::managedRow($row['variable'], $row['composeInfo'], $row['sameAsProduction'], $composeServiceNames, $resourceType, $type, $parameters, $canManage)]
                : ['kind' => 'hardcoded', 'scope' => $row['scope'], 'env' => self::hardcodedRow($row['variable'], $row['scope'], $row['index'], $type, $parameters)];
        }

        $total = $table->total();
        $currentPage = $table->currentPage();

        return [
            'canManage' => $canManage,
            'canUpdate' => Gate::allows('update', $resource),
            'isApplication' => $isApplication,
            'isClusterWorkload' => $resource instanceof NodeWorkload,
            'queryPrefix' => $prefix,
            'isDockerCompose' => data_get($resource, 'build_pack') === 'dockercompose',
            'showPreview' => $table->showPreview(),
            'canLeavePreviewValueEmpty' => self::canLeavePreviewValueEmpty($resource, $table->showPreview()),
            'settings' => [
                'isEnvSortingEnabled' => $table->isEnvSortingEnabled(),
                'useBuildSecrets' => (bool) data_get($resource, 'settings.use_build_secrets', false),
                'includeCoolifyDefaultVariables' => data_get($settingsOwner, 'include_coolify_default_variables') !== false,
                'hasLogRedactionSetting' => $hasLogRedaction,
                'redactAllEnvValuesInLogs' => $hasLogRedaction ? $resource->redactsAllEnvValuesInLogs() : true,
            ],
            'view' => $view,
            'devView' => $view === 'dev' ? [
                'variables' => $table->devViewText(false),
                'variablesPreview' => $table->showPreview() ? $table->devViewText(true) : null,
            ] : null,
            'table' => [
                'search' => $table->search,
                'variableFilters' => $table->variableFilters,
                'serviceFilters' => $table->serviceFilters,
                'environmentFilter' => $table->environmentFilter,
                'tableSort' => $table->tableSort,
                'serviceFilterOptions' => $table->serviceFilterOptions(),
                'total' => $total,
                'currentPage' => $currentPage,
                'lastPage' => $table->lastPage(),
                'perPage' => $table->perPage,
                'from' => $total === 0 ? 0 : ($currentPage - 1) * $table->perPage + 1,
                'to' => min($currentPage * $table->perPage, $total),
                'rows' => $rows,
            ],
            'autocomplete' => self::autocomplete($resource, $user, $type, $parameters),
            'problematicVariables' => self::getProblematicVariablesForFrontend(),
            // Cluster applications have no secret manager.
            'secretManager' => $resource instanceof NodeWorkload ? null : SecretManagerController::props($resource, $type, $parameters),
            'urls' => [
                'settings' => route("project.{$type}.environment-variables.settings", $parameters, absolute: false),
                'add' => route("project.{$type}.environment-variables.add", $parameters, absolute: false),
                'bulk' => route("project.{$type}.environment-variables.bulk", $parameters, absolute: false),
                'availability' => route("project.{$type}.environment-variables.availability", $parameters, absolute: false),
            ],
        ];
    }

    /**
     * Add::mount(): the application copies production values to new preview variables, so one new variable can opt
     * out (the "Preview value" field).
     */
    public static function canLeavePreviewValueEmpty(Model $resource, bool $showPreview): bool
    {
        return $showPreview
            && $resource instanceof Application
            && $resource->settings?->use_production_values_in_previews !== false;
    }

    /**
     * The row of Livewire Show: no value, the flags, and the abilities.
     *
     * @param  list<string>  $composeServiceNames  Show::composeServiceNames(): the Compose services of the resource.
     * @param  array<string, string>  $parameters
     * @return array<string, mixed>
     */
    private static function managedRow(EnvironmentVariable $variable, ?array $composeInfo, bool $sameAsProduction, array $composeServiceNames, string $resourceType, string $type, array $parameters, bool $canManage): array
    {
        $urlParameters = [...$parameters, 'environment_variable' => $variable->id];
        $url = fn (string $action): string => route("project.{$type}.environment-variables.{$action}", $urlParameters, absolute: false);
        $isRequired = (bool) ($variable->is_required ?? false);
        $isMagic = str($variable->key)->startsWith(['SERVICE_FQDN', 'SERVICE_URL', 'SERVICE_NAME']);
        // Show::syncConfigForm(): decrypts only file-required values, and only to know if one is set.
        $configForm = $variable->config_meta['form'] ?? null;
        $savedContainers = $variable->compose_services ?? [];

        return [
            'id' => $variable->id,
            'key' => $variable->key,
            'comment' => $variable->comment,
            'isPreview' => (bool) $variable->is_preview,
            'isMultiline' => (bool) $variable->is_multiline,
            'isLiteral' => (bool) $variable->is_literal,
            'isRuntime' => (bool) ($variable->is_runtime ?? true),
            'isBuildtime' => (bool) ($variable->is_buildtime ?? true),
            'isRequired' => $isRequired,
            // Show::requiredValueIsMissing(): the row omits the value, so read it again for required variables only.
            'isReallyRequired' => $isRequired && ($variable->fresh()?->is_really_required ?? true),
            'isLocked' => (bool) $variable->is_shown_once,
            'isMagic' => $isMagic,
            'isRedisCredential' => $resourceType === 'standalone-redis' && in_array($variable->key, ['REDIS_PASSWORD', 'REDIS_USERNAME'], true),
            'isValueHidden' => Gate::denies('viewSensitive', $variable),
            'canUpdate' => Gate::allows('update', $variable),
            'canDelete' => Gate::allows('delete', $variable),
            'canManageEnvironment' => $canManage,
            'composeInfo' => $composeInfo,
            'sameAsProduction' => $sameAsProduction,
            'configForm' => $configForm,
            'configValueMissing' => $configForm === 'required'
                && blank(EnvironmentVariable::query()->whereKey($variable->getKey())->first(['id', 'value'])?->value),
            // Show: the container picker of a variable of a Docker Compose resource.
            'containers' => $isMagic || $composeServiceNames === [] ? null : [
                'names' => $composeServiceNames,
                'saved' => $savedContainers,
                'stale' => array_values(array_diff($savedContainers, $composeServiceNames)),
            ],
            // Show: a cluster application can get the value as a file in /run/secrets.
            'fileSecret' => $isMagic || $variable->resourceable_type !== NodeWorkload::class ? null : [
                'enabled' => (bool) $variable->is_file_secret,
                'uid' => $variable->secret_file_uid === null ? '' : (string) $variable->secret_file_uid,
                'gid' => $variable->secret_file_gid === null ? '' : (string) $variable->secret_file_gid,
                'mode' => (string) $variable->secret_file_mode,
            ],
            'connectLink' => null,
            'urls' => [
                'values' => $url('values'),
                'copy' => $url('copy'),
                'update' => $url('update'),
                'lock' => $url('lock'),
                'delete' => $url('delete'),
                'useComposeDefault' => $url('compose-default'),
            ],
        ];
    }

    /**
     * The row of Livewire ShowHardcoded. The value is already null for users without viewSensitive.
     *
     * @param  array<string, mixed>  $variable
     * @param  array<string, string>  $parameters
     * @return array<string, mixed>
     */
    private static function hardcodedRow(array $variable, string $scope, int $index, string $type, array $parameters): array
    {
        return [
            'id' => 'hardcoded-'.$scope.'-'.$variable['key'].'-'.($variable['service_name'] ?? 'default').'-'.$index,
            'key' => $variable['key'],
            'value' => $variable['value'] ?? null,
            'isValueHidden' => (bool) ($variable['is_value_hidden'] ?? true),
            'comment' => $variable['comment'] ?? null,
            'serviceName' => $variable['service_name'] ?? null,
            'composeType' => $variable['compose_type'] ?? 'literal',
            'references' => $variable['references'] ?? [],
            'copyUrl' => route("project.{$type}.environment-variables.hardcoded-copy", [
                ...$parameters,
                'key' => $variable['key'],
                'service' => $variable['service_name'] ?? '',
                'preview' => $scope === 'preview' ? 1 : 0,
            ], absolute: false),
        ];
    }

    /**
     * HasSharedVariableAutocomplete and HasSecretManagerAutocomplete of Show/Add, and the scope URLs of EnvVarInput.
     *
     * @param  array<string, string>  $parameters
     * @return array<string, mixed>
     */
    private static function autocomplete(Model $resource, ?User $user, string $type, array $parameters): array
    {
        $environment = data_get($resource, 'environment');
        $scopes = [
            'team' => $resource->team(),
            'project' => data_get($environment, 'project'),
            'environment' => $environment,
            'server' => data_get($resource, 'destination.server'),
        ];
        $hasVaultSource = method_exists($resource, 'secretManagerLink') && $resource->secretManagerLink()->exists();

        return [
            'availableVars' => collect($scopes)
                ->map(fn (?Model $scope): array => $scope && $user?->can('viewSharedVariables', $scope)
                    ? $scope->environment_variables()->pluck('key')->all()
                    : [])
                ->all(),
            'hasVaultSource' => $hasVaultSource,
            'vaultKeysUrl' => $hasVaultSource ? route("project.{$type}.environment-variables.vault-keys", $parameters, absolute: false) : null,
            'scopeUrls' => [
                'team' => route('shared-variables.team.index', absolute: false),
                'project' => route('shared-variables.project.index', absolute: false),
                'environment' => $scopes['project'] && $environment
                    ? route('shared-variables.environment.show', ['project_uuid' => $scopes['project']->uuid, 'environment_uuid' => $environment->uuid], absolute: false)
                    : route('shared-variables.environment.index', absolute: false),
                'server' => $scopes['server']
                    ? route('shared-variables.server.show', ['server_uuid' => $scopes['server']->uuid], absolute: false)
                    : route('shared-variables.server.index', absolute: false),
                'default' => route('shared-variables.index', absolute: false),
            ],
        ];
    }
}
