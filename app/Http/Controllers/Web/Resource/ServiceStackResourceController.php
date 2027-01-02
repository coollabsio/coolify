<?php

namespace App\Http\Controllers\Web\Resource;

use App\Actions\Database\StartDatabaseProxy;
use App\Actions\Database\StopDatabaseProxy;
use App\Actions\Docker\ReadContainerLogs;
use App\Actions\Service\ConvertServiceSubResource;
use App\Actions\Service\DeleteServiceSubResource;
use App\Actions\Service\SaveServiceSubResource;
use App\Actions\Service\UpdateServiceDatabasePublicAccess;
use App\Enums\ProxyTypes;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\Sections\ServiceConfigurationSection;
use App\Models\EnvironmentVariable;
use App\Models\Server;
use App\Models\ServerSetting;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Services\Dns\ManagedDnsRecordCleanup;
use App\Services\Dns\ResourceDnsRecords;
use App\Support\ValidationPatterns;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;

/**
 * The compose applications and databases of a service in the Svelte UI: the list of the General section
 * (Livewire Project\Service\ResourceCard) and their settings dialog (Livewire Project\Service\Index, embedded),
 * and the routes project.service.index(.advanced), which Livewire answers with a redirect to the General section.
 * The endpoints mirror the Livewire methods: same abilities, validation, order, toasts, and audit logs (the actions
 * in app/Actions/Service, which Livewire calls too).
 */
class ServiceStackResourceController extends Controller
{
    /**
     * The state of Livewire Index: the defaults of its properties and the values of syncApplicationData(false) /
     * syncDatabaseData(false). Every rule of Index::$rules reads one of these keys.
     */
    private const FORM_KEYS = [
        'humanName', 'description', 'image', 'excludeFromStatus', 'publicPort', 'publicPortTimeout', 'isPublic',
        'isLogDrainEnabled', 'maxRestartCount', 'fqdn', 'isGzipEnabled', 'isStripprefixEnabled',
        'certificateResolverMode', 'certificateResolverName',
    ];

    /**
     * Registered by ServiceConfigurationSection::routes() inside the service route group (POST only, so
     * SwitchToResourceTeam does not switch teams).
     */
    public static function routes(): void
    {
        Route::post('/configuration/stack/{stack_service_uuid}', [self::class, 'save'])->name('project.service.stack.save');
        Route::post('/configuration/stack/{stack_service_uuid}/restart', [self::class, 'restart'])->name('project.service.stack.restart');
        Route::post('/configuration/stack/{stack_service_uuid}/public-access', [self::class, 'publicAccess'])->name('project.service.stack.public-access');
        Route::post('/configuration/stack/{stack_service_uuid}/delete', [self::class, 'delete'])->name('project.service.stack.delete');
        Route::post('/configuration/stack/{stack_service_uuid}/convert', [self::class, 'convert'])->name('project.service.stack.convert');
        Route::post('/configuration/stack/{stack_service_uuid}/proxy-logs', [self::class, 'proxyLogs'])->name('project.service.stack.proxy-logs');
        Route::post('/configuration/stack/{stack_service_uuid}/proxy-logs/copy', [self::class, 'copyProxyLogs'])->name('project.service.stack.proxy-logs.copy');
        Route::post('/configuration/stack/{stack_service_uuid}/proxy-logs/download', [self::class, 'downloadProxyLogs'])->name('project.service.stack.proxy-logs.download');
    }

    /**
     * Livewire Index::mount() on the routes project.service.index and project.service.index.advanced: the service of
     * the current team, `view`, then a redirect to the General section, where the settings open in a dialog.
     */
    public function show(Request $request): RedirectResponse
    {
        $service = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('view', $service);

        $parameters = collect($request->route()->parameters())->only(['project_uuid', 'environment_uuid', 'service_uuid'])->all();
        // A full page load with ?ui=svelte stays in the Svelte version (an Inertia visit does anyway).
        if ($request->query('ui') === 'svelte') {
            $parameters['ui'] = 'svelte';
        }

        return redirect()->route('project.service.configuration', $parameters);
    }

    /**
     * The compose resources of the General section, applications first (Livewire Configuration::$applications and
     * $databases, each sorted), with the state of their settings dialog.
     *
     * @param  array<string, string>  $parameters
     * @return list<array<string, mixed>>
     */
    public static function resourcesProps(Service $service, array $parameters): array
    {
        $canUpdateService = Gate::allows('update', $service);
        $server = $service->destination?->server;
        $showCertificateResolver = $server?->proxyType() === ProxyTypes::TRAEFIK->value;
        $serverCertificateResolver = $server?->traefikCertificateResolver() ?? ServerSetting::TRAEFIK_CERTIFICATE_RESOLVER_NONE;

        return $service->applications->sort()->concat($service->databases->sort())
            ->map(function (ServiceApplication|ServiceDatabase $resource) use ($service, $parameters, $canUpdateService, $showCertificateResolver, $serverCertificateResolver): array {
                $isApplication = $resource instanceof ServiceApplication;
                $status = (string) $resource->status;
                $statusType = match (true) {
                    str($status)->contains('running') && ! str($status)->contains(['starting', 'unhealthy']) => 'success',
                    str($status)->contains(['running', 'starting', 'restarting', 'degraded']) => 'warning',
                    default => 'error',
                };
                $restartLimit = null;
                // Databases have no restart limit (only ServiceApplication uses HasRestartLimit).
                if ($isApplication && $resource->stoppedAfterRestartLimit()) {
                    $restartLimit = max($resource->restart_count ?? 0, $resource->restartLimitMaximum());
                }
                $stackParameters = [...$parameters, 'stack_service_uuid' => $resource->uuid];

                return [
                    'id' => $resource->id,
                    'uuid' => $resource->uuid,
                    'type' => $isApplication ? 'application' : 'database',
                    'name' => $resource->human_name ? Str::headline($resource->human_name) : Str::headline($resource->name),
                    'confirmationName' => Str::headline($resource->name),
                    'image' => $resource->image,
                    'status' => formatContainerStatus($status),
                    'statusType' => $statusType,
                    'isRunning' => str($status)->contains('running'),
                    'isRemovedFromCompose' => (bool) $resource->is_removed_from_compose,
                    'configurationRequired' => (bool) $resource->configuration_required,
                    'description' => $resource->description,
                    'restartLimit' => $restartLimit,
                    'backupsUrl' => ! $isApplication && ($resource->isBackupSolutionAvailable() || $resource->is_migrated)
                        ? route('project.service.volume-backups.index', $parameters, absolute: false)
                        : null,
                    'domainsUrl' => $isApplication && $resource->fqdn && $canUpdateService
                        ? route('project.service.domains', $parameters, absolute: false)
                        : null,
                    'canRestart' => Gate::allows('deploy', $service),
                    'settings' => self::settingsProps($service, $resource, $parameters, $showCertificateResolver, $serverCertificateResolver),
                    'urls' => [
                        'save' => route('project.service.stack.save', $stackParameters, absolute: false),
                        'restart' => route('project.service.stack.restart', $stackParameters, absolute: false),
                        'publicAccess' => route('project.service.stack.public-access', $stackParameters, absolute: false),
                        'delete' => route('project.service.stack.delete', $stackParameters, absolute: false),
                        'convert' => route('project.service.stack.convert', $stackParameters, absolute: false),
                    ],
                ];
            })
            ->values()
            ->all();
    }

    /**
     * Livewire ResourceCard::restart().
     */
    public function restart(Request $request): JsonResponse
    {
        [$service, $resource] = $this->resolve($request);
        $this->authorize('deploy', $service);

        try {
            $resource->restart();

            return SectionResponse::success($resource instanceof ServiceApplication
                ? 'Service application restarted successfully.'
                : 'Service database restarted successfully.');
        } catch (\Throwable $e) {
            return SectionResponse::error(ServiceConfigurationSection::errorMessage($e));
        }
    }

    /**
     * Livewire Index::submitApplication() (with confirmDomainUsage() / confirmRemovePort() as `forceSaveDomains` /
     * `forceRemovePort`) and Index::submitDatabase(). Validation errors are error toasts, like handleError().
     */
    public function save(Request $request): JsonResponse
    {
        [$service, $resource] = $this->resolve($request);

        return $resource instanceof ServiceApplication
            ? $this->saveApplication($request, $service, $resource)
            : $this->saveDatabase($request, $service, $resource);
    }

    /**
     * Livewire Index::enablePublicAccess() / disablePublicAccess() (instantSave()).
     */
    public function publicAccess(Request $request): JsonResponse
    {
        [, $database] = $this->resolve($request);
        if (! $database instanceof ServiceDatabase) {
            abort(404);
        }
        $this->authorize('update', $database);
        $request->validate(['isPublic' => ['required', 'boolean'], 'publicPort' => ['nullable'], 'publicPortTimeout' => ['nullable']]);

        $isPublic = $request->boolean('isPublic');
        $publicPort = $request->input('publicPort');
        $publicPortTimeout = $database->public_port_timeout;
        try {
            if ($isPublic) {
                if (! $publicPort) {
                    return SectionResponse::error('Public port is required.');
                }
                if (! str($database->status)->startsWith('running')) {
                    return SectionResponse::error('Database must be started to be publicly accessible.');
                }
                UpdateServiceDatabasePublicAccess::run($database, true, $publicPort, $publicPortTimeout);
                StartDatabaseProxy::run($database);
                if (! $database->is_public) {
                    return SectionResponse::error(e("Public port {$publicPort} is already in use on the server."));
                }

                return SectionResponse::success('Database is now publicly accessible.');
            }
            UpdateServiceDatabasePublicAccess::run($database, false, $publicPort, $publicPortTimeout);
            StopDatabaseProxy::run($database);

            return SectionResponse::success('Database is no longer publicly accessible.');
        } catch (\Throwable $e) {
            UpdateServiceDatabasePublicAccess::run($database, ! $isPublic, $publicPort, $publicPortTimeout);

            return SectionResponse::error(ServiceConfigurationSection::errorMessage($e));
        }
    }

    /**
     * Livewire Index::deleteApplication() / deleteDatabase(): ModalConfirmation with the password step.
     */
    public function delete(Request $request): JsonResponse
    {
        [, $resource] = $this->resolve($request);
        $this->authorize('delete', $resource);
        ensurePasswordConfirmation($request->input('password'));

        try {
            $containerRemoved = DeleteServiceSubResource::run($resource);
        } catch (\Throwable $e) {
            return response()->json(['message' => $e->getMessage()], 500);
        }
        $label = $resource instanceof ServiceApplication ? 'Application' : 'Database';

        return response()->json([
            'toast' => $containerRemoved
                ? ['type' => 'success', 'title' => 'Success', 'description' => "{$label} deleted."]
                : ['type' => 'warning', 'title' => 'Warning', 'description' => "{$label} deleted from Coolify. The server does not respond, so its container is removed when the service starts again."],
            'redirect' => $this->configurationUrl($request),
        ]);
    }

    /**
     * Livewire Index::convertToDatabase() / convertToApplication().
     */
    public function convert(Request $request): JsonResponse
    {
        [, $resource] = $this->resolve($request);
        $this->authorize('update', $resource);

        try {
            ConvertServiceSubResource::run($resource);
        } catch (\Throwable $e) {
            return response()->json(['message' => $e->getMessage()], 422);
        }

        return response()->json(['redirect' => $this->configurationUrl($request)]);
    }

    private function saveApplication(Request $request, Service $service, ServiceApplication $application): JsonResponse
    {
        $data = $this->formData($request, $service, $application);
        $toasts = [];
        try {
            $persistedApplication = $application->fresh();
            $previousDnsHostnames = app(ManagedDnsRecordCleanup::class)->hostnamesOf($persistedApplication);
            $previousServiceDnsHostnames = array_keys(app(ResourceDnsRecords::class)->hostnameUsers($service));
            $previousFqdn = $persistedApplication->fqdn;
            $previousPortOverrides = $persistedApplication->domain_port_overrides;
            $this->authorize('update', $application);
            $this->validateData($data, ['fqdn' => ValidationPatterns::applicationDomainRules()]);
            $this->validateData($data, [
                'certificateResolverMode' => $this->rules()['certificateResolverMode'],
                'certificateResolverName' => $this->rules()['certificateResolverName'],
            ]);

            $data['fqdn'] = ValidationPatterns::normalizeApplicationDomains($data['fqdn']);
            $warning = sslipDomainWarning($data['fqdn']);
            if ($warning) {
                $toasts[] = ['warning', 'Warning', __('warning.sslipdomain')];
            }

            $application->human_name = $data['humanName'];
            $application->description = $data['description'];
            $application->setEditableUrls($data['fqdn']);
            $application->image = $data['image'];
            $application->exclude_from_status = $data['excludeFromStatus'];
            $application->is_log_drain_enabled = $data['isLogDrainEnabled'];
            $application->is_gzip_enabled = $data['isGzipEnabled'];
            $application->is_stripprefix_enabled = $data['isStripprefixEnabled'];
            $application->traefik_certificate_resolver = match ($data['certificateResolverMode']) {
                'none' => ServerSetting::TRAEFIK_CERTIFICATE_RESOLVER_NONE,
                'custom' => $data['certificateResolverName'],
                default => null,
            };
            if ($application->max_restart_count !== (int) $data['maxRestartCount']) {
                $application->restart_limit_reached = false;
            }
            $application->max_restart_count = $data['maxRestartCount'];

            if (! $request->boolean('forceSaveDomains')) {
                $result = checkDomainUsage(resource: $application);
                if ($result['hasConflicts']) {
                    return SectionResponse::toasts($toasts, ['domainConflicts' => $result['conflicts']]);
                }
            }

            if (! $request->boolean('forceRemovePort')) {
                $requiredPort = $application->getRequiredPort();
                if ($requiredPort !== null) {
                    foreach (str($data['fqdn'])->trim()->explode(',') as $fqdn) {
                        $fqdn = trim((string) $fqdn);
                        if ($fqdn === '') {
                            continue;
                        }
                        if ($application->portRequiresConfirmation($fqdn, $requiredPort)) {
                            return SectionResponse::toasts($toasts, ['portWarning' => [
                                'requiredPort' => $requiredPort,
                                'requestedPort' => ServiceApplication::extractPortFromUrl($fqdn),
                            ]]);
                        }
                    }
                }
            }

            $this->validateData($data, $this->rulesFor($persistedApplication));
            SaveServiceSubResource::run($application, $previousDnsHostnames, $previousServiceDnsHostnames);
            if (str($application->fqdn)->contains(',')) {
                $toasts[] = ['warning', 'Warning', 'Some services do not support multiple domains, which can lead to problems and is NOT RECOMMENDED.<br><br>Only use multiple domains if you know what you are doing.'];
            } elseif (! $warning) {
                $toasts[] = ['success', 'Success', 'Service saved.'];
            }
            $this->generateDockerCompose($service, $toasts);

            return SectionResponse::toasts($toasts, ['saved' => true]);
        } catch (\Throwable $e) {
            $toasts[] = ['error', 'Error', ServiceConfigurationSection::errorMessage($e)];

            return SectionResponse::toasts($toasts);
        }
    }

    private function saveDatabase(Request $request, Service $service, ServiceDatabase $database): JsonResponse
    {
        $data = $this->formData($request, $service, $database);
        $toasts = [];
        try {
            $this->authorize('update', $database);
            $this->validateData($data, $this->rulesFor($database));
            $database->human_name = $data['humanName'];
            $database->description = $data['description'];
            $database->image = $data['image'];
            $database->exclude_from_status = $data['excludeFromStatus'];
            $database->public_port = $data['publicPort'] ?: null;
            $database->public_port_timeout = $data['publicPortTimeout'] ?: null;
            $database->is_public = $data['isPublic'];
            $database->is_log_drain_enabled = $data['isLogDrainEnabled'];
            SaveServiceSubResource::run($database);
            $toasts[] = ['success', 'Success', 'Database saved.'];
        } catch (\Throwable $e) {
            $toasts[] = ['error', 'Error', ServiceConfigurationSection::errorMessage($e)];
        } finally {
            $this->generateDockerCompose($service, $toasts);
        }

        return SectionResponse::toasts($toasts, ['saved' => true]);
    }

    /**
     * Index::generateDockerCompose(), which the `generateDockerCompose` event runs after a save.
     *
     * @param  list<array{0: string, 1: string, 2?: string}>  $toasts
     */
    private function generateDockerCompose(Service $service, array &$toasts): void
    {
        try {
            $this->authorize('update', $service);
            $service->parse();
        } catch (\Throwable $e) {
            $toasts[] = ['error', 'Error', ServiceConfigurationSection::errorMessage($e)];
        }
    }

    /**
     * The submitted form on top of the state that Livewire Index starts with. `fqdn` is not a field of the dialog
     * (Manage domains is its own page), so it is always the saved value.
     *
     * @return array<string, mixed>
     */
    private function formData(Request $request, Service $service, ServiceApplication|ServiceDatabase $resource): array
    {
        $state = self::formState($resource);
        $submitted = collect($request->only(self::FORM_KEYS))->except('fqdn')->all();

        return [...$state, ...$submitted];
    }

    /**
     * @return array<string, mixed>
     */
    private static function formState(ServiceApplication|ServiceDatabase $resource): array
    {
        $defaults = [
            'humanName' => $resource->human_name,
            'description' => $resource->description,
            'image' => $resource->image,
            'excludeFromStatus' => (bool) ($resource->exclude_from_status ?? false),
            'publicPort' => null,
            'publicPortTimeout' => 3600,
            'isPublic' => false,
            'isLogDrainEnabled' => (bool) ($resource->is_log_drain_enabled ?? false),
            'maxRestartCount' => 0,
            'fqdn' => null,
            'isGzipEnabled' => false,
            'isStripprefixEnabled' => false,
            'certificateResolverMode' => 'server',
            'certificateResolverName' => null,
        ];

        if ($resource instanceof ServiceDatabase) {
            return [
                ...$defaults,
                'publicPort' => $resource->public_port,
                'publicPortTimeout' => $resource->public_port_timeout,
                'isPublic' => (bool) ($resource->is_public ?? false),
            ];
        }

        $resolver = $resource->traefik_certificate_resolver;
        $mode = match (true) {
            blank($resolver) => 'server',
            $resolver === ServerSetting::TRAEFIK_CERTIFICATE_RESOLVER_NONE => 'none',
            default => 'custom',
        };

        return [
            ...$defaults,
            'fqdn' => $resource->url,
            'excludeFromStatus' => (bool) data_get($resource, 'exclude_from_status', false),
            'isLogDrainEnabled' => (bool) data_get($resource, 'is_log_drain_enabled', false),
            'isGzipEnabled' => (bool) data_get($resource, 'is_gzip_enabled', true),
            'isStripprefixEnabled' => (bool) data_get($resource, 'is_stripprefix_enabled', true),
            'certificateResolverMode' => $mode,
            'certificateResolverName' => $mode === 'custom' ? $resolver : null,
            'maxRestartCount' => $resource->max_restart_count ?? 0,
        ];
    }

    /**
     * The settings dialog of one compose resource (livewire/project/service/index.blade.php, embedded).
     *
     * @param  array<string, string>  $parameters
     * @return array<string, mixed>
     */
    private static function settingsProps(Service $service, ServiceApplication|ServiceDatabase $resource, array $parameters, bool $showCertificateResolver, string $serverCertificateResolver): array
    {
        $state = self::formState($resource);
        $isApplication = $resource instanceof ServiceApplication;
        $stackParameters = [...$parameters, 'stack_service_uuid' => $resource->uuid];

        return [
            'form' => collect($state)->except($isApplication ? ['fqdn', 'publicPort', 'publicPortTimeout', 'isPublic'] : ['fqdn'])->all(),
            'canUpdate' => Gate::allows('update', $resource),
            'canDelete' => Gate::allows('delete', $resource),
            'imageRequired' => filled($resource->image),
            // Application: the domain summary, unless the image is one of the SPECIFIC_SERVICES.
            'showDomainSummary' => $isApplication && ! $resource->hasLegacyServiceSpecificRouting(),
            'domainCount' => $isApplication ? countDomains($state['fqdn']) : 0,
            // Livewire Index builds it from its parameters, which include stack_service_uuid (a query parameter here).
            'domainsUrl' => route('project.service.domains', $stackParameters, absolute: false),
            'gzipLocked' => $isApplication && str($resource->image)->contains('pocketbase'),
            'showCertificateResolver' => $isApplication && $showCertificateResolver,
            'serverCertificateResolver' => $serverCertificateResolver,
            // Database: the public URL (IP:PORT) while it is public, like Index::$db_url_public.
            'publicUrl' => ! $isApplication && $resource->is_public ? $resource->getServiceDatabaseUrl() : null,
            // Database: the "Proxy Logs" dialog of the {uuid}-proxy container while it is public (GetLogs with
            // servicesubtype in livewire/project/service/index.blade.php).
            'proxyLogs' => ! $isApplication && $resource->is_public && $service->server ? [
                'container' => $resource->uuid.'-proxy',
                'timezone' => getServerTimezone($service->server),
                'maxLines' => ReadContainerLogs::MAX_LOG_LINES,
                // GetLogs::canExportRawLogs() with servicesubtype: the team admins of the service.
                'canExportRawLogs' => ReadContainerLogs::canExportRaw(auth()->user(), $service),
                'urls' => [
                    'logs' => route('project.service.stack.proxy-logs', $stackParameters, absolute: false),
                    'copy' => route('project.service.stack.proxy-logs.copy', $stackParameters, absolute: false),
                    'download' => route('project.service.stack.proxy-logs.download', $stackParameters, absolute: false),
                ],
            ] : null,
        ];
    }

    /**
     * GetLogs::getLogs() of the proxy container of a public service database.
     */
    public function proxyLogs(Request $request): JsonResponse
    {
        $lines = $this->logLines($request);
        [$database, $server] = $this->proxyLogSource($request);
        if (! $server) {
            return response()->json(['logs' => '', 'lines' => $lines]);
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
     * GetLogs::copyLogs(): the shown line count, redacted with the secrets of the service unless a team admin turns off "Hide secrets" (`hide_secrets` false).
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

        return response()->json(['logs' => ReadContainerLogs::exportText($request->user(), $database->service, $logs, $request->boolean('hide_secrets', true), EnvironmentVariable::logRedactionSecretsFor($database->service, includePreview: false))]);
    }

    /**
     * GetLogs::downloadAllLogs(): every line, redacted with the secrets of the service unless a team admin turns off "Hide secrets" (`hide_secrets` false).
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

        return response()->json(['logs' => ReadContainerLogs::exportText($request->user(), $database->service, $logs, $request->boolean('hide_secrets', true), EnvironmentVariable::logRedactionSecretsFor($database->service, includePreview: false))]);
    }

    /**
     * GetLogs::canReadSingleContainer() for a service database: `update` on the service (GetLogs::canReadLogs() with
     * the service as resource, else 403), and the server of the service in the team of the service. A non-functional
     * server answers empty logs.
     *
     * @return array{0: ServiceDatabase, 1: Server|null}
     */
    private function proxyLogSource(Request $request): array
    {
        [$service, $database] = $this->resolve($request);
        if (! $database instanceof ServiceDatabase) {
            abort(404);
        }
        $this->authorize('update', $service);
        $server = $service->server;
        abort_unless($server instanceof Server && (int) $server->team_id === (int) $service->team()?->id, 404);
        if (! $server->isFunctional()) {
            return [$database, null];
        }

        return [$database, $server];
    }

    /**
     * The requested line count (-1: all), capped like GetLogs::resolveLogTail().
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
     * Index::$rules.
     *
     * @return array<string, mixed>
     */
    private function rules(): array
    {
        return [
            'humanName' => 'nullable',
            'description' => 'nullable',
            'excludeFromStatus' => 'required|boolean',
            'publicPort' => 'nullable|required_if:isPublic,true|integer|min:1|max:65535',
            'publicPortTimeout' => 'nullable|integer|min:1',
            'isPublic' => 'required|boolean',
            'isLogDrainEnabled' => 'required|boolean',
            'maxRestartCount' => 'integer|min:0',
            'fqdn' => 'nullable',
            'isGzipEnabled' => 'nullable|boolean',
            'isStripprefixEnabled' => 'nullable|boolean',
            'certificateResolverMode' => 'required|in:server,none,custom',
            'certificateResolverName' => ['exclude_unless:certificateResolverMode,custom', 'required', 'string', 'max:255', 'regex:'.ServerSetting::TRAEFIK_CERTIFICATE_RESOLVER_PATTERN, 'not_in:'.ServerSetting::TRAEFIK_CERTIFICATE_RESOLVER_NONE],
        ];
    }

    /**
     * Index::rulesFor(): a compose service that has only a `build` key has no image, so its image stays optional.
     *
     * @return array<string, mixed>
     */
    private function rulesFor(ServiceApplication|ServiceDatabase $persistedPart): array
    {
        return [...$this->rules(), 'image' => filled($persistedPart->image) ? 'required' : 'nullable'];
    }

    /**
     * @param  array<string, mixed>  $data
     * @param  array<string, mixed>  $rules
     *
     * @throws ValidationException
     */
    private function validateData(array $data, array $rules): void
    {
        Validator::make($data, $rules, [
            'publicPort.required_if' => 'The Public Port is required when the database is public.',
        ], [
            'certificateResolverMode' => 'certificate resolver',
            'certificateResolverName' => 'certificate resolver name',
        ])->validate();
    }

    /**
     * The service of the route (team-scoped like the configuration page) and its compose application or database.
     *
     * @return array{0: Service, 1: ServiceApplication|ServiceDatabase}
     */
    private function resolve(Request $request): array
    {
        /** @var Service $service */
        $service = ConfigurationResource::fromRequest($request)->resource;
        $uuid = (string) $request->route('stack_service_uuid');
        $resource = $service->applications()->where('uuid', $uuid)->first()
            ?? $service->databases()->where('uuid', $uuid)->firstOrFail();
        $resource->setRelation('service', $service);

        return [$service, $resource];
    }

    private function configurationUrl(Request $request): string
    {
        return route('project.service.configuration', collect($request->route()->parameters())->only(['project_uuid', 'environment_uuid', 'service_uuid'])->all(), absolute: false);
    }
}
