<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Node\DispatchWorkloadDeployment;
use App\Actions\Node\RenameNodeWorkloadDnsName;
use App\Enums\NodeDatabaseType;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\Sections\ClusterGeneral\SavesClusterGeneral;
use App\Models\NodeWorkload;
use App\Models\User;
use App\Support\ClusterDatabaseFiles;
use App\Support\ClusterDatabaseSsl;
use App\Support\ClusterGeneral;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use RuntimeException;

/**
 * The General page of a cluster database (cluster-application/partials/database-general.blade.php with
 * livewire:project.cluster-application.{database-ssl,database-configuration}):
 * components/resource/sections/ClusterDatabaseGeneral.svelte.
 */
class ClusterDatabaseGeneralSection extends Controller implements ResourceSection, SectionRoutes
{
    use SavesClusterGeneral;

    public static function routeNames(): array
    {
        return ['project.cluster-application.show@database'];
    }

    public static function component(): string
    {
        return 'ClusterDatabaseGeneral';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var NodeWorkload $resource */
        $user = $request->user();
        $parameters = $request->route()->parameters();
        $url = fn (string $name): string => route("project.cluster-application.general.{$name}", $parameters, absolute: false);
        $type = $resource->database_type;
        $stack = $resource->stack;
        $canViewSecrets = Gate::allows('viewSensitive', $resource);
        $database = ClusterGeneral::database($resource, $user);

        return [
            'pollInterval' => 10000,
            'canUpdate' => Gate::allows('update', $resource),
            // Without the Read secrets level, no credential, URL, configuration, or init script is in the props.
            'canViewSecrets' => $canViewSecrets,
            'typeLabel' => $type->label(),
            'port' => $type->port(),
            'wasDeployed' => ClusterGeneral::wasDeployed($resource),
            'details' => self::details($resource, $database),
            'credentials' => array_map(fn (array $credential): array => [
                'key' => $credential['key'],
                'label' => $credential['label'],
                'isSecret' => $credential['default'] === null,
                'isFile' => (bool) $credential['file'],
            ], $type->credentials()),
            'lockedCredentials' => $canViewSecrets ? $database['locked'] : [],
            'internalHostname' => ClusterGeneral::internalHostname($resource),
            'databaseUrl' => ClusterGeneral::databaseUrl($resource, $user),
            'dns' => [
                'kind' => $resource->kindLabel(),
                'name' => (string) $resource->internal_dns_name,
                'suffix' => RenameNodeWorkloadDnsName::SUFFIX,
                'stackAddress' => $stack !== null && filled($resource->stack_service)
                    ? strtolower((string) $resource->stack_service).'.'.$stack->searchDomain()
                    : null,
            ],
            'ssl' => self::ssl($resource, $user),
            'files' => self::files($resource, $user),
            'urls' => [
                'save' => $url('database'),
                'dns' => $url('internal-dns-name'),
                'ssl' => $url('ssl'),
                'sslHostNames' => $url('ssl.host-names'),
                'regenerateSsl' => $url('ssl.regenerate'),
                'regenerateCa' => $url('ssl.regenerate-ca'),
                'config' => $url('config'),
                'initScriptAdd' => $url('init-scripts.add'),
                'initScriptSave' => $url('init-scripts.save'),
                'initScriptDelete' => $url('init-scripts.delete'),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        Route::prefix('/general')->name("project.{$type}.general.")->controller(self::class)->group(function () {
            Route::post('/database', 'saveDatabase')->name('database');
            Route::post('/internal-dns-name', 'saveInternalDnsName')->name('internal-dns-name');
            Route::post('/ssl', 'saveSsl')->name('ssl');
            Route::post('/ssl/host-names', 'saveSslHostNames')->name('ssl.host-names');
            Route::post('/ssl/regenerate', 'regenerateSsl')->name('ssl.regenerate');
            Route::post('/ssl/regenerate-ca', 'regenerateCa')->name('ssl.regenerate-ca');
            Route::post('/config', 'saveConfig')->name('config');
            Route::post('/init-scripts', 'addInitScript')->name('init-scripts.add');
            Route::post('/init-scripts/save', 'saveInitScript')->name('init-scripts.save');
            Route::post('/init-scripts/delete', 'deleteInitScript')->name('init-scripts.delete');
        });
    }

    /** Livewire Show::saveDatabase(). */
    public function saveDatabase(Request $request): JsonResponse
    {
        $input = $this->texts($request, ['name', 'description', 'databaseImage']);

        return $this->saveWorkload($request, function (NodeWorkload $workload) use ($input, $request): string {
            $prefix = 'databaseCredentials.';
            $credentials = $this->texts($request, array_map(fn (array $credential): string => $prefix.$credential['key'], $workload->database_type?->credentials() ?? []));

            return ClusterGeneral::saveDatabase(
                $workload,
                $input['name'],
                $input['description'],
                $input['databaseImage'],
                collect($credentials)->mapWithKeys(fn (string $value, string $field): array => [Str::after($field, $prefix) => $value])->all(),
            );
        }, fn (NodeWorkload $workload): array => self::details($workload, ClusterGeneral::database($workload, $request->user())));
    }

    /** Livewire Show::saveInternalDnsName(). */
    public function saveInternalDnsName(Request $request): JsonResponse
    {
        ['internalDnsName' => $name] = $this->texts($request, ['internalDnsName']);

        return $this->saveWorkload(
            $request,
            fn (NodeWorkload $workload): string => ClusterGeneral::saveInternalDnsName($workload, $name, $request->user()),
            fn (NodeWorkload $workload): array => ['internalDnsName' => (string) $workload->internal_dns_name],
        );
    }

    /** Livewire DatabaseSsl::instantSaveSSL(). */
    public function saveSsl(Request $request): JsonResponse
    {
        return $this->saveWorkload($request, function (NodeWorkload $workload) use ($request): string {
            self::ensureDatabase($workload);
            ClusterDatabaseSsl::saveMode($workload, $request->input('enableSsl'), $request->input('sslMode'));

            return ClusterDatabaseSsl::SAVED;
        });
    }

    /** Livewire DatabaseSsl::saveSslHostNames(). */
    public function saveSslHostNames(Request $request): JsonResponse
    {
        ['sslHostNames' => $names] = $this->texts($request, ['sslHostNames']);

        return $this->saveWorkload($request, function (NodeWorkload $workload) use ($names): string {
            self::ensureDatabase($workload);
            ClusterDatabaseSsl::save($workload, ['ssl_host_names' => $names]);

            return ClusterDatabaseSsl::SAVED;
        }, fn (NodeWorkload $workload): array => ['sslHostNames' => ClusterDatabaseSsl::values($workload)['sslHostNames']]);
    }

    /** Livewire DatabaseSsl::regenerateSslCertificate(). */
    public function regenerateSsl(Request $request): JsonResponse
    {
        return $this->saveWorkload($request, function (NodeWorkload $workload): string {
            self::ensureDatabase($workload);

            return ClusterDatabaseSsl::regenerate($workload);
        });
    }

    /** Livewire DatabaseSsl::regenerateCaCertificate(), which also needs `update` on the cluster. */
    public function regenerateCa(Request $request): JsonResponse
    {
        return $this->saveWorkload($request, function (NodeWorkload $workload) use ($request): string {
            self::ensureDatabase($workload);

            return ClusterDatabaseSsl::regenerateCa($workload, $request->user());
        });
    }

    /** Livewire DatabaseConfiguration::saveConfig(). */
    public function saveConfig(Request $request): JsonResponse
    {
        ['databaseConfig' => $config] = $this->texts($request, ['databaseConfig']);

        return $this->saveWorkload($request, function (NodeWorkload $workload) use ($config, $request): string {
            self::ensureDatabase($workload);

            return ClusterDatabaseFiles::saveConfig($workload, $config, $request->user());
        }, fn (NodeWorkload $workload): array => ['databaseConfig' => ClusterDatabaseFiles::values($workload, $request->user())['databaseConfig']]);
    }

    /** Livewire DatabaseConfiguration::addInitScript(). */
    public function addInitScript(Request $request): JsonResponse
    {
        $input = $this->texts($request, ['newScriptFilename', 'newScriptContent']);

        return $this->saveWorkload($request, fn (NodeWorkload $workload): string => ClusterDatabaseFiles::addInitScript($workload, $input['newScriptFilename'], $input['newScriptContent'], $request->user()));
    }

    /** Livewire DatabaseConfiguration::saveInitScript(). */
    public function saveInitScript(Request $request): JsonResponse
    {
        $input = $this->texts($request, ['key', 'filename', 'content']);

        return $this->saveWorkload($request, fn (NodeWorkload $workload): string => ClusterDatabaseFiles::saveInitScript($workload, $input['key'], $input['filename'], $input['content'], $request->user()));
    }

    /** Livewire DatabaseConfiguration::removeInitScript(). */
    public function deleteInitScript(Request $request): JsonResponse
    {
        ['key' => $key] = $this->texts($request, ['key']);

        return $this->saveWorkload($request, function (NodeWorkload $workload) use ($key, $request): string {
            try {
                return ClusterDatabaseFiles::removeInitScript($workload, $key, $request->user());
            } catch (ValidationException $exception) {
                // The confirmation has no field for the message.
                throw new RuntimeException($exception->validator->errors()->first());
            }
        });
    }

    private static function ensureDatabase(NodeWorkload $workload): void
    {
        abort_unless($workload->isDatabase(), 404);
    }

    /**
     * @param  array{image: string, credentials: array<string, string>}  $database  ClusterGeneral::database().
     * @return array<string, string> The form of the first card, with the credentials as `databaseCredentials.<key>`.
     */
    private static function details(NodeWorkload $workload, array $database): array
    {
        return [
            'name' => (string) $workload->name,
            'description' => (string) $workload->description,
            'databaseImage' => $database['image'],
            ...collect($database['credentials'])->mapWithKeys(fn (string $value, string $key): array => ["databaseCredentials.{$key}" => $value])->all(),
        ];
    }

    /**
     * @return array<string, mixed>
     */
    private static function ssl(NodeWorkload $workload, ?User $user): array
    {
        $type = $workload->database_type;
        $data = ClusterDatabaseSsl::viewData($workload, $user);
        $validUntil = $data['certificateValidUntil'];

        return [
            ...ClusterDatabaseSsl::values($workload),
            'modeOptions' => collect($type->sslModes())->map(fn (array $option, string $value): array => ['value' => $value, 'label' => $option['label']])->values()->all(),
            'validUntil' => $validUntil?->format('d.m.Y H:i:s'),
            'validUntilState' => match (true) {
                $validUntil === null => null,
                now()->gt($validUntil) => 'expired',
                now()->addDays(30)->gt($validUntil) => 'expiring',
                default => 'valid',
            },
            'certificateNames' => array_map(fn (string $name): string => Str::after($name, ':'), $data['certificateNames']),
            'hasCa' => $data['caCertificate'],
            'caValidUntil' => $data['caValidUntil']?->format('d.m.Y H:i:s'),
            'canRegenerateCa' => $data['canRegenerateCa'],
            'tlsPort' => $type->sslPort() === $type->port() ? null : $type->sslPort(),
            'httpsPort' => $type === NodeDatabaseType::CLICKHOUSE ? NodeDatabaseType::CLICKHOUSE_HTTPS_PORT : null,
        ];
    }

    /**
     * The custom configuration and the init scripts, or null for an engine without both.
     *
     * @return array<string, mixed>|null
     */
    private static function files(NodeWorkload $workload, ?User $user): ?array
    {
        $type = $workload->database_type;
        if ($type->configPath() === null && ! $type->supportsInitScripts()) {
            return null;
        }
        $data = ClusterDatabaseFiles::viewData($workload, $user);
        $values = ClusterDatabaseFiles::values($workload, $user);

        return [
            'hasConfig' => $data['configPath'] !== null,
            'hasInitScripts' => $type->supportsInitScripts(),
            'configHelper' => $data['configHelper'],
            'supported' => $data['supported'],
            'capability' => DispatchWorkloadDeployment::FILES_CAPABILITY,
            'initScriptsPath' => NodeWorkload::INIT_SCRIPTS_PATH,
            'databaseConfig' => $values['databaseConfig'],
            'initScripts' => collect($values['initScripts'])->map(fn (array $script, string $key): array => ['key' => $key, 'filename' => $script['filename'], 'content' => $script['content']])->values()->all(),
        ];
    }
}
