<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Database\ManagePostgresqlInitScripts;
use App\Actions\Database\RegenerateDatabaseSslCertificate;
use App\Actions\Database\SqliteApplicationConnections;
use App\Actions\Database\StartDatabaseProxy;
use App\Actions\Database\StopDatabaseProxy;
use App\Actions\Docker\ReadContainerLogs;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigLinkProps;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\Application;
use App\Models\EnvironmentVariable;
use App\Models\Scopes\VisibleThroughAccessGrants;
use App\Models\Server;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneInfluxdb;
use App\Models\StandaloneKeydb;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\StandaloneSqlite;
use App\Services\ProjectConfig\ManagedResources;
use App\Support\DatabaseGeneralSettings;
use App\Support\ValidationPatterns;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;

/**
 * The General section of a standalone database (the `project.database.configuration` route): Livewire
 * Project\Database\{Postgresql,Mysql,Mariadb,Mongodb,Redis,Keydb,Dragonfly,Clickhouse,Influxdb,Sqlite}\General with their
 * StatusInfo (connection URLs and SSL), InitScript (PostgreSQL), Sqlite\ConnectApplication, Shared\ResourceDetails,
 * and the proxy logs (Shared\GetLogs of the `{uuid}-proxy` container): components/resource/sections/DatabaseGeneral.svelte.
 *
 * The form uses App\Support\DatabaseGeneralSettings, like the Livewire components: the same rules, messages, and
 * columns. Like Livewire, the public access and the log drain switches save the whole form.
 */
class DatabaseGeneralSection extends Controller implements ResourceSection, SectionRoutes
{
    private const HIDDEN = 'Hidden (only admins can view)';

    public static function routeNames(): array
    {
        return ['project.database.configuration'];
    }

    public static function component(): string
    {
        return 'DatabaseGeneral';
    }

    public static function props(Model $resource, Request $request): array
    {
        $database = $resource;
        $canUpdate = Gate::allows('update', $database);
        // Like Livewire: a coolify.json lock makes the form read-only but must not hide the credentials.
        $canSeeCredentials = ManagedResources::canUpdateIgnoringFile($request->user(), $database);
        $server = data_get($database, 'destination.server');
        $parameters = $request->route()->parameters();
        $url = fn (string $name): string => route("project.database.general.{$name}", $parameters, absolute: false);
        $values = DatabaseGeneralSettings::read($database, $canSeeCredentials);
        unset($values['initScripts']);

        return [
            'kind' => str($database->type())->after('standalone-')->value(),
            'canUpdate' => $canUpdate,
            'configLink' => ConfigLinkProps::of($database),
            // Redis and KeyDB save with the `manageEnvironment` ability (Livewire submit()).
            'canSave' => Gate::allows(self::saveAbility($database), $database),
            'hidden' => ! $canSeeCredentials,
            'startedAt' => (bool) $database->started_at,
            'serverMissing' => ! $server,
            'values' => $values,
            'redis' => $database instanceof StandaloneRedis ? [
                'version6' => version_compare($database->getRedisVersion(), '6.0', '>='),
                'usernameLocked' => $database->isUsernameLocked(),
                'passwordLocked' => $database->isPasswordLocked(),
                'usernameShared' => self::isSharedVariable($database, 'REDIS_USERNAME'),
                'passwordShared' => self::isSharedVariable($database, 'REDIS_PASSWORD'),
            ] : null,
            'connection' => $database instanceof StandaloneSqlite ? null : self::connection($database, $canSeeCredentials),
            'initScripts' => $database instanceof StandalonePostgresql && $canSeeCredentials
                ? collect($database->init_scripts ?? [])->map(fn (array $script): array => [
                    'index' => (int) data_get($script, 'index'),
                    'filename' => (string) data_get($script, 'filename'),
                    'content' => (string) data_get($script, 'content'),
                ])->values()->all()
                : null,
            'anonymousDataVolume' => $database instanceof StandaloneClickhouse ? $database->anonymousDataVolume() : null,
            'sqlite' => $database instanceof StandaloneSqlite ? self::sqlite($database) : null,
            'details' => self::details($database, $server),
            'proxyLogs' => $database->is_public && $server ? [
                'container' => $database->uuid.'-proxy',
                'timezone' => getServerTimezone($server),
                'maxLines' => ReadContainerLogs::MAX_LOG_LINES,
                'canExportRawLogs' => ReadContainerLogs::canExportRaw($request->user(), $database),
                'urls' => ['logs' => $url('proxy-logs'), 'copy' => $url('proxy-logs.copy'), 'download' => $url('proxy-logs.download')],
            ] : null,
            'urls' => [
                'save' => $url('save'),
                'public' => $url('public'),
                'logDrain' => $url('log-drain'),
                'ssl' => $url('ssl'),
                'regenerateSsl' => $url('ssl.regenerate'),
                'initScriptAdd' => $url('init-scripts.add'),
                'initScriptSave' => $url('init-scripts.save'),
                'initScriptDelete' => $url('init-scripts.delete'),
                'sqliteConnect' => $url('sqlite.connect'),
                'sqliteUnlink' => $url('sqlite.unlink'),
                'keepDataVolume' => $url('keep-data-volume'),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        if ($type !== 'database') {
            return;
        }
        Route::prefix('/general')->name('project.database.general.')->controller(self::class)->group(function () {
            Route::post('/', 'save')->name('save');
            Route::post('/public', 'togglePublic')->name('public');
            Route::post('/log-drain', 'toggleLogDrain')->name('log-drain');
            Route::post('/ssl', 'saveSsl')->name('ssl');
            Route::post('/ssl/regenerate', 'regenerateSsl')->name('ssl.regenerate');
            Route::post('/init-scripts', 'addInitScript')->name('init-scripts.add');
            Route::post('/init-scripts/save', 'saveInitScript')->name('init-scripts.save');
            Route::post('/init-scripts/delete', 'deleteInitScript')->name('init-scripts.delete');
            Route::post('/sqlite/connect', 'connectSqlite')->name('sqlite.connect');
            Route::post('/sqlite/unlink', 'unlinkSqlite')->name('sqlite.unlink');
            Route::post('/keep-data-volume', 'keepDataVolume')->name('keep-data-volume');
            Route::post('/proxy-logs', 'proxyLogs')->name('proxy-logs');
            Route::post('/proxy-logs/copy', 'copyProxyLogs')->name('proxy-logs.copy');
            Route::post('/proxy-logs/download', 'downloadProxyLogs')->name('proxy-logs.download');
        });
    }

    /**
     * Livewire General::submit(): validates and saves the form. Answers the saved values (the ports mappings without
     * spaces, the normalized SQLite file names).
     */
    public function save(Request $request): JsonResponse
    {
        $database = $this->database($request);
        $this->authorize(self::saveAbility($database), $database);

        $values = $this->formValues($request, $database);
        if (filled($values['portsMappings'] ?? null)) {
            $values['portsMappings'] = str($values['portsMappings'])->replace(' ', '')->trim()->toString();
        }
        if (array_key_exists('publicPort', $values) && str($values['publicPort'])->isEmpty()) {
            $values['publicPort'] = null;
        }
        if ($database->type() === 'standalone-mongodb' && str($values['mongoConf'] ?? null)->isEmpty()) {
            $values['mongoConf'] = null;
        }
        if ($database instanceof StandaloneSqlite) {
            $values['sqliteDatabases'] = collect(explode(',', (string) ($values['sqliteDatabases'] ?? '')))
                ->map(fn (string $name) => trim($name))
                ->filter(fn (string $name) => $name !== '')
                ->implode(',');
        }

        try {
            $this->validateForm($database, $values);
            $redisVersionBeforeSave = $database instanceof StandaloneRedis ? $database->getRedisVersion() : null;
            DatabaseGeneralSettings::write($database, $values);
            if ($database instanceof StandaloneRedis) {
                DatabaseGeneralSettings::writeRedisCredentials($database, $values['redisUsername'] ?? null, $values['redisPassword'] ?? null, (string) $redisVersionBeforeSave);
            }
        } catch (ValidationException $e) {
            // Livewire submit() passes the validation error to handleError(): an error toast, no field errors.
            return SectionResponse::error(e($e->getMessage()));
        } finally {
            // Livewire: Redis refreshes its environment variables instead.
            if (! $database instanceof StandaloneRedis && is_null($database->config_hash)) {
                $database->isConfigurationChanged(true);
            }
        }

        return SectionResponse::toasts([['success', 'Success', 'Database updated.']], ['values' => $this->savedValues($database, $values)]);
    }

    /**
     * Livewire General::instantSave(): saves the form with the new access and starts or stops the TCP proxy.
     */
    public function togglePublic(Request $request): JsonResponse
    {
        $database = $this->database($request);
        $this->authorize('update', $database);
        $request->validate(['isPublic' => ['required', 'boolean']]);

        $values = [...$this->formValues($request, $database), 'isPublic' => $request->boolean('isPublic')];
        if ($values['isPublic'] && ! $values['publicPort']) {
            return SectionResponse::toasts([['error', 'Error', 'Public port is required.']], ['isPublic' => false]);
        }
        if ($values['isPublic'] && ! str($database->status)->startsWith('running')) {
            return SectionResponse::toasts([['error', 'Error', 'Database must be started to be publicly accessible.']], ['isPublic' => false]);
        }

        try {
            $this->validateForm($database, $values);
            DatabaseGeneralSettings::write($database, $values);
            if ($values['isPublic']) {
                StartDatabaseProxy::run($database);
                if (! $database->is_public) {
                    return SectionResponse::toasts([['error', 'Error', e("Public port {$values['publicPort']} is already in use on the server.")]], ['isPublic' => false]);
                }

                return SectionResponse::toasts([['success', 'Success', 'Database is now publicly accessible.']], ['isPublic' => true]);
            }
            StopDatabaseProxy::run($database);

            return SectionResponse::toasts([['success', 'Success', 'Database is no longer publicly accessible.']], ['isPublic' => false]);
        } catch (\Throwable $e) {
            // Livewire: the switch goes back and the form is saved again; a validation error stays a 422.
            $values['isPublic'] = ! $values['isPublic'];
            $this->validateForm($database, $values);
            DatabaseGeneralSettings::write($database, $values);
            if ($e instanceof ValidationException) {
                throw $e;
            }

            return SectionResponse::toasts([['error', 'Error', e($e->getMessage())]], ['isPublic' => $values['isPublic']]);
        }
    }

    /**
     * Livewire General::instantSaveAdvanced(): saves the form with the new log drain setting.
     */
    public function toggleLogDrain(Request $request): JsonResponse
    {
        $database = $this->database($request);
        $this->authorize('update', $database);
        $request->validate(['isLogDrainEnabled' => ['required', 'boolean']]);

        $server = data_get($database, 'destination.server');
        if (! $server?->isLogDrainEnabled()) {
            return SectionResponse::toasts([['error', 'Error', 'Log drain is not enabled on the server. Please enable it first.']], ['isLogDrainEnabled' => false]);
        }

        $values = [...$this->formValues($request, $database), 'isLogDrainEnabled' => $request->boolean('isLogDrainEnabled')];
        try {
            $this->validateForm($database, $values);
        } catch (ValidationException $e) {
            // Livewire instantSaveAdvanced() passes the validation error to handleError(): an error toast.
            return SectionResponse::toasts([['error', 'Error', e($e->getMessage())]], ['isLogDrainEnabled' => $values['isLogDrainEnabled']]);
        }
        DatabaseGeneralSettings::write($database, $values);

        return SectionResponse::toasts([
            ['success', 'Success', 'Database updated.'],
            ['success', 'Success', 'You need to restart the service for the changes to take effect.'],
        ], ['isLogDrainEnabled' => (bool) $database->is_log_drain_enabled]);
    }

    /**
     * HasDatabaseStatusInfo::instantSaveSSL(): SSL on or off, and the SSL mode of PostgreSQL, MySQL, and MongoDB.
     */
    public function saveSsl(Request $request): JsonResponse
    {
        $database = $this->database($request);
        $this->authorize('update', $database);
        abort_if(! self::supportsSsl($database), 404);
        $modes = DatabaseGeneralSettings::sslModeOptions($database);
        $request->validate([
            'enableSsl' => ['required', 'boolean'],
            'sslMode' => $modes ? ['nullable', 'string', 'in:'.implode(',', array_keys($modes))] : ['nullable'],
        ]);

        $database->enable_ssl = $request->boolean('enableSsl');
        if ($modes && $request->exists('sslMode')) {
            $database->ssl_mode = $request->input('sslMode');
        }
        $database->save();

        return SectionResponse::success('SSL configuration updated.');
    }

    /**
     * HasDatabaseStatusInfo::regenerateSslCertificate().
     */
    public function regenerateSsl(Request $request): JsonResponse
    {
        $database = $this->database($request);
        $this->authorize('update', $database);
        abort_if(! self::supportsSsl($database), 404);

        try {
            $error = RegenerateDatabaseSslCertificate::run($database);
        } catch (\Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }
        if ($error !== null) {
            return SectionResponse::error(e($error));
        }

        return SectionResponse::success('SSL certificates regenerated. Restart database to apply changes.');
    }

    /**
     * Livewire Postgresql\General::save_new_init_script().
     */
    public function addInitScript(Request $request): JsonResponse
    {
        $database = $this->postgresql($request);
        $request->validate([
            'new_filename' => 'required|string',
            'new_content' => 'required|string',
        ]);

        try {
            $scripts = ManagePostgresqlInitScripts::add($database->init_scripts, (string) $request->input('new_filename'), (string) $request->input('new_content'));
        } catch (\Exception $e) {
            return SectionResponse::error(e($e->getMessage()));
        }
        $database->init_scripts = $scripts;
        $database->save();

        return SectionResponse::toasts([['success', 'Success', 'Init script added.']], ['saved' => true]);
    }

    /**
     * Livewire InitScript::submit() and Postgresql\General::save_init_script().
     */
    public function saveInitScript(Request $request): JsonResponse
    {
        $database = $this->postgresql($request);
        $request->validate([
            'originalFilename' => ['required', 'string'],
            'filename' => ['nullable', 'string'],
            'content' => ['nullable', 'string'],
        ]);
        $original = collect($database->init_scripts ?? [])->firstWhere('filename', $request->input('originalFilename'));
        $script = [
            'index' => (int) data_get($original, 'index', 0),
            'filename' => $request->input('filename'),
            'content' => $request->input('content'),
        ];

        try {
            $scripts = ManagePostgresqlInitScripts::save($database, $this->server($database), $database->init_scripts, $script, (string) $request->input('originalFilename'));
        } catch (\Exception $e) {
            return SectionResponse::error(e($e->getMessage()));
        }
        $database->init_scripts = $scripts;
        $database->save();

        return SectionResponse::toasts([['success', 'Success', 'Init script saved and updated.']], ['saved' => true]);
    }

    /**
     * Livewire InitScript::delete() and Postgresql\General::delete_init_script().
     */
    public function deleteInitScript(Request $request): JsonResponse
    {
        $database = $this->postgresql($request);
        $request->validate(['filename' => ['required', 'string']]);

        try {
            $scripts = ManagePostgresqlInitScripts::delete($database, $this->server($database), $database->init_scripts, (string) $request->input('filename'));
        } catch (\Exception $e) {
            return SectionResponse::error(e($e->getMessage()));
        }
        if ($scripts === null) {
            return SectionResponse::toasts([]);
        }
        $database->init_scripts = $scripts;
        $database->save();

        return SectionResponse::success('Init script deleted from the database and the server.');
    }

    /**
     * Livewire Sqlite\ConnectApplication::connect(). Answers the compose lines for a Docker Compose application,
     * otherwise the storage page of the application to open.
     */
    public function connectSqlite(Request $request): JsonResponse
    {
        $database = $this->database($request);
        abort_unless($database instanceof StandaloneSqlite, 404);
        $this->authorize('update', $database);
        $volumeName = SqliteApplicationConnections::volumeName($database);

        Validator::make([...$request->only(['applicationUuid', 'mountPath']), 'volumeName' => $volumeName], [
            'applicationUuid' => 'required|string',
            'mountPath' => ['required', ...ValidationPatterns::volumeMountPathRules()],
            'volumeName' => ValidationPatterns::volumeNameRules(),
        ], [
            'applicationUuid.required' => 'Select an application first.',
            ...ValidationPatterns::volumeMountPathMessages('mountPath'),
            ...ValidationPatterns::volumeNameMessages('volumeName'),
        ])->validate();

        $application = SqliteApplicationConnections::connectableApplications($database)->firstWhere('uuid', (string) $request->input('applicationUuid'));
        if ($application) {
            $this->authorize('update', $application);
        }

        try {
            if (! $application instanceof Application) {
                throw new \Exception('The selected application is not available on this server.');
            }
            $result = SqliteApplicationConnections::connect($database, $application, $volumeName, (string) $request->input('mountPath'));
        } catch (\Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }
        if ($result['composeSnippet'] !== null) {
            return SectionResponse::toasts([], $result);
        }

        return SectionResponse::toasts([], [
            'redirect' => route('project.application.persistent-storage', SqliteApplicationConnections::applicationRouteParameters($application), absolute: false),
        ]);
    }

    /**
     * Livewire Sqlite\ConnectApplication::unlink().
     */
    public function unlinkSqlite(Request $request): JsonResponse
    {
        $database = $this->database($request);
        abort_unless($database instanceof StandaloneSqlite, 404);
        $this->authorize('view', $database);
        $request->validate(['id' => ['required', 'integer']]);

        // Access grants hide applications outside them. Check such an application as itself; the database
        // stands in only for an application that no longer exists.
        $volume = $database->connectedVolumes()
            ->with(['resource' => fn ($query) => $query->withoutGlobalScope(VisibleThroughAccessGrants::class)])
            ->findOrFail($request->integer('id'));
        $this->authorize('update', $volume->resource ?? $database);

        SqliteApplicationConnections::unlink($database, $volume);

        return SectionResponse::success('Application unlinked. Redeploy it to apply the change.');
    }

    /**
     * Livewire Clickhouse\General::keepCurrentDataVolume().
     */
    public function keepDataVolume(Request $request): JsonResponse
    {
        $database = $this->database($request);
        abort_unless($database instanceof StandaloneClickhouse, 404);
        $this->authorize('update', $database);

        try {
            $volumeName = $database->anonymousDataVolume();
            if ($volumeName === null) {
                return SectionResponse::toasts([['info', 'Info', 'This database already uses its data volume.']]);
            }
            $database->keepAnonymousDataVolume($volumeName);
        } catch (\Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }

        return SectionResponse::success('The current data volume is now the data volume of this database. You can restart it safely.');
    }

    /**
     * GetLogs::getLogs() of the `{uuid}-proxy` container: the timestamped output for the log viewer.
     */
    public function proxyLogs(Request $request): JsonResponse
    {
        $lines = $this->logLines($request);
        [$database, $server] = $this->proxyLogSource($request);
        if (! $server) {
            return response()->json(['logs' => $database ? '' : 'Unauthorized.', 'lines' => $lines]);
        }

        $since = $request->input('since');
        $options = is_string($since) && preg_match(ReadContainerLogs::DOCKER_TIMESTAMP_PATTERN, $since)
            ? ReadContainerLogs::sinceOptions($since)
            : '-n '.ReadContainerLogs::tail($lines).' -t';

        return response()->json([
            'logs' => ReadContainerLogs::run($server, ReadContainerLogs::command($server, $database->uuid.'-proxy', $options), ReadContainerLogs::MAX_DISPLAY_SIZE_BYTES, '5MB'),
            'lines' => $lines,
        ]);
    }

    /**
     * GetLogs::copyLogs(): the shown line count, redacted unless a team admin turns off "Hide secrets" (`hide_secrets` false).
     */
    public function copyProxyLogs(Request $request): JsonResponse
    {
        $request->validate(['hide_secrets' => ['nullable', 'boolean']]);
        [$database, $server] = $this->proxyLogSource($request);
        if (! $server) {
            return response()->json(['logs' => '']);
        }
        $timestamps = $request->boolean('timestamps', true);
        $options = '-n '.ReadContainerLogs::tail($this->logLines($request)).($timestamps ? ' -t' : '');
        $logs = ReadContainerLogs::run($server, ReadContainerLogs::command($server, $database->uuid.'-proxy', $options), ReadContainerLogs::MAX_DISPLAY_SIZE_BYTES, '5MB', $timestamps);

        return response()->json(['logs' => ReadContainerLogs::exportText($request->user(), $database, $logs, $request->boolean('hide_secrets', true), EnvironmentVariable::logRedactionSecretsFor($database, includePreview: false))]);
    }

    /**
     * GetLogs::downloadAllLogs(): every line, redacted unless a team admin turns off "Hide secrets" (`hide_secrets` false).
     */
    public function downloadProxyLogs(Request $request): JsonResponse
    {
        $request->validate(['hide_secrets' => ['nullable', 'boolean']]);
        [$database, $server] = $this->proxyLogSource($request);
        if (! $server) {
            return response()->json(['logs' => '']);
        }
        $timestamps = $request->boolean('timestamps', true);
        $logs = ReadContainerLogs::run($server, ReadContainerLogs::command($server, $database->uuid.'-proxy', $timestamps ? '-t' : ''), ReadContainerLogs::MAX_DOWNLOAD_SIZE_BYTES, '50MB', $timestamps);

        return response()->json(['logs' => ReadContainerLogs::exportText($request->user(), $database, $logs, $request->boolean('hide_secrets', true), EnvironmentVariable::logRedactionSecretsFor($database, includePreview: false))]);
    }

    private function database(Request $request): Model
    {
        $database = ConfigurationResource::fromRequest($request)->resource;
        abort_unless(DatabaseGeneralSettings::supports($database), 404);

        return $database;
    }

    private function postgresql(Request $request): StandalonePostgresql
    {
        $database = $this->database($request);
        abort_unless($database instanceof StandalonePostgresql, 404);
        $this->authorize('update', $database);

        return $database;
    }

    private function server(Model $database): Server
    {
        $server = data_get($database, 'destination.server');
        abort_unless($server instanceof Server, 404);

        return $server;
    }

    private static function saveAbility(Model $database): string
    {
        return $database instanceof StandaloneRedis || $database instanceof StandaloneKeydb ? 'manageEnvironment' : 'update';
    }

    /**
     * The submitted form fields of the database type. Fields that are not submitted keep the stored value; the
     * init scripts always keep it (they have their own endpoints).
     *
     * @return array<string, mixed>
     */
    private function formValues(Request $request, Model $database): array
    {
        $stored = DatabaseGeneralSettings::read($database, true);
        $values = [];
        foreach (array_keys($stored) as $field) {
            $values[$field] = $field !== 'initScripts' && $request->exists($field) ? $request->input($field) : $stored[$field];
        }

        return $values;
    }

    /**
     * @param  array<string, mixed>  $values
     *
     * @throws ValidationException
     */
    private function validateForm(Model $database, array $values): void
    {
        Validator::make(
            $values,
            DatabaseGeneralSettings::rules($database, $values),
            DatabaseGeneralSettings::messages($database),
            DatabaseGeneralSettings::attributes($database),
        )->validate();
    }

    /**
     * @param  array<string, mixed>  $submitted
     * @return array<string, mixed>
     */
    private function savedValues(Model $database, array $submitted): array
    {
        $values = DatabaseGeneralSettings::read($database->refresh(), true);
        unset($values['initScripts']);
        // Locked credentials are not saved (KeyDB, Dragonfly, ClickHouse after the first start; locked Redis values).
        foreach (['redisUsername', 'redisPassword'] as $field) {
            if (array_key_exists($field, $values) && $values[$field] === null && array_key_exists($field, $submitted)) {
                $values[$field] = $submitted[$field];
            }
        }

        return $values;
    }

    /**
     * HasDatabaseStatusInfo: the connection URLs and the SSL settings.
     *
     * @return array<string, mixed>
     */
    private static function connection(Model $database, bool $canUpdate): array
    {
        $urlsHidden = ! $canUpdate || databaseConnectionUrlsHiddenFromUser($database);
        $supportsSsl = self::supportsSsl($database);
        $validUntil = $supportsSsl ? $database->sslCertificates()->first()?->valid_until : null;

        return [
            'label' => match ($database->type()) {
                'standalone-postgresql' => 'Postgres',
                'standalone-mongodb' => 'Mongo',
                'standalone-mysql' => 'MySQL',
                'standalone-mariadb' => 'MariaDB',
                'standalone-redis' => 'Redis / Valkey',
                'standalone-keydb' => 'KeyDB',
                'standalone-dragonfly' => 'Dragonfly',
                'standalone-clickhouse' => 'Clickhouse',
                'standalone-influxdb' => 'InfluxDB',
                default => '',
            },
            'credentialLocked' => $canUpdate && method_exists($database, 'isCredentialLocked') && $database->isCredentialLocked(),
            'internalUrl' => $urlsHidden ? null : $database->internal_db_url,
            'publicUrl' => $urlsHidden ? null : $database->external_db_url,
            'showPublicUrlPlaceholder' => in_array($database->type(), ['standalone-clickhouse', 'standalone-influxdb', 'standalone-keydb', 'standalone-dragonfly'], true),
            'isExited' => str($database->status)->contains('exited'),
            'ssl' => $supportsSsl ? [
                'enabled' => (bool) $database->enable_ssl,
                'mode' => $database->ssl_mode ?? null,
                'modeOptions' => collect(DatabaseGeneralSettings::sslModeOptions($database) ?? [])
                    ->map(fn (array $option, string $value): array => ['value' => $value, 'label' => $option['label']])
                    ->values()->all(),
                'modeHelper' => DatabaseGeneralSettings::sslModeHelper($database),
                'validUntil' => $validUntil?->format('d.m.Y H:i:s'),
                'validUntilState' => match (true) {
                    $validUntil === null => null,
                    now()->gt($validUntil) => 'expired',
                    now()->addDays(30)->gt($validUntil) => 'expiring',
                    default => 'valid',
                },
            ] : null,
        ];
    }

    /**
     * HasDatabaseStatusInfo::supportsSsl(): SQLite, ClickHouse, and InfluxDB have no SSL settings.
     */
    private static function supportsSsl(Model $database): bool
    {
        return ! $database instanceof StandaloneSqlite && ! $database instanceof StandaloneClickhouse && ! $database instanceof StandaloneInfluxdb;
    }

    /**
     * Livewire Sqlite\ConnectApplication: the connected applications and the applications on the same server.
     *
     * @return array<string, mixed>
     */
    private static function sqlite(StandaloneSqlite $database): array
    {
        $volumeName = SqliteApplicationConnections::volumeName($database);

        return [
            'files' => str($database->sqlite_databases)->replace(',', ', ')->value(),
            'mountPath' => StandaloneSqlite::DATA_DIRECTORY,
            'applicationOptions' => SqliteApplicationConnections::applicationOptions($database),
            'connections' => $database->connectedVolumes()->with('resource')->orderBy('id')->get()
                ->map(fn ($volume): array => [
                    'id' => $volume->id,
                    'name' => (string) $volume->resource?->name,
                    'link' => $volume->resource?->link(),
                    'mountPath' => (string) $volume->mount_path,
                ])->values()->all(),
            'composeConnections' => $database->composeApplicationsUsingDataVolume($volumeName)
                ->map(fn (Application $application): array => [
                    'id' => $application->id,
                    'name' => (string) $application->name,
                    'link' => $application->link(),
                ])->values()->all(),
        ];
    }

    /**
     * Livewire Project\Shared\ResourceDetails (the Details dialog).
     *
     * @return array<string, mixed>
     */
    private static function details(Model $database, ?Server $server): array
    {
        $environment = $database->environment;
        $project = $environment?->project;

        return [
            'name' => (string) ($database->name ?? ''),
            'uuid' => (string) ($database->uuid ?? ''),
            'environment' => $environment ? ['name' => (string) $environment->name, 'uuid' => $environment->uuid] : null,
            'project' => $project ? ['name' => (string) $project->name, 'uuid' => $project->uuid] : null,
            'server' => $server ? ['name' => (string) $server->name, 'uuid' => $server->uuid] : null,
            'stackApplications' => [],
            'stackDatabases' => [],
        ];
    }

    private static function isSharedVariable(StandaloneRedis $database, string $name): bool
    {
        return $database->runtime_environment_variables()->where('key', $name)->where('is_shared', true)->exists();
    }

    /**
     * The `lines` input: -1 is all lines, an empty or non-positive count is 1000 (GetLogs::resolveLogTail()).
     */
    private function logLines(Request $request): int
    {
        $lines = filter_var($request->input('lines'), FILTER_VALIDATE_INT);
        if ($lines === -1) {
            return -1;
        }
        $tail = ReadContainerLogs::tail($lines === false ? null : $lines);

        return is_int($tail) ? $tail : -1;
    }

    /**
     * GetLogs::canReadSingleContainer(): the `update` ability on the database (logs can hold secrets) and its server
     * in the team of the database. [database, server]; the server is null when the logs cannot be read.
     *
     * @return array{0: Model|null, 1: Server|null}
     */
    private function proxyLogSource(Request $request): array
    {
        $database = $this->database($request);
        if (Gate::denies('update', $database)) {
            return [null, null];
        }
        $server = data_get($database, 'destination.server');
        $teamId = $database->team()?->id;
        if (! $server instanceof Server || $teamId === null || (int) $server->team_id !== (int) $teamId) {
            return [null, null];
        }
        if (! $server->isFunctional()) {
            return [$database, null];
        }

        return [$database, $server];
    }
}
