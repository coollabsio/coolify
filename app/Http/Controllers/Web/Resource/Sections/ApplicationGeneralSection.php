<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Application\ApplyApplicationRecommendation;
use App\Actions\Application\GenerateApplicationLabels;
use App\Actions\Application\ReadApplicationGeneralSettings;
use App\Actions\Application\SaveApplicationGeneralSettings;
use App\Enums\ApplicationRecommendation;
use App\Enums\HttpBasicAuthHashAlgorithm;
use App\Enums\ProxyTypes;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Http\Controllers\Web\Resource\StaticArchiveVersionController;
use App\Models\Application;
use App\Models\Server;
use App\Services\ProjectConfig\EnvironmentConfigurationPage;
use App\Services\ProjectConfig\ManagedResources;
use App\Services\ProjectConfig\UnlinkedConfigFileHint;
use App\Services\UploadStorageService;
use App\Support\DockerBuildOptions;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Illuminate\Validation\Rule;
use Throwable;

/**
 * The General section of an application (Livewire Project\Application\General with its child
 * Project\Application\InternalAccess): components/resource/sections/ApplicationGeneral.svelte.
 *
 * The form sends its editable fields; the fields that the form cannot change (domains, git source, redirect, and the
 * Compose file) come from the database. The save flows are SaveApplicationGeneralSettings, which mirrors the Livewire
 * methods with the same validation, fill, and label actions.
 */
class ApplicationGeneralSection extends Controller implements ResourceSection, SectionRoutes
{
    /** The editable fields of the form and their types. */
    private const STRING_FIELDS = [
        'name', 'description', 'installCommand', 'buildCommand', 'startCommand', 'buildPack', 'staticImage',
        'baseDirectory', 'publishDirectory', 'portsExposes', 'portsMappings', 'customNetworkAliases', 'dockerfile',
        'dockerfileLocation', 'dockerfileTargetBuild', 'dockerRegistryImageName', 'dockerRegistryImageTag',
        'dockerComposeLocation', 'dockerComposeCustomStartCommand', 'dockerComposeCustomBuildCommand', 'customLabels',
        'customDockerRunOptions', 'customDockerBuildOptions', 'preDeploymentCommand', 'preDeploymentCommandContainer', 'postDeploymentCommand',
        'postDeploymentCommandContainer', 'customNginxConfiguration', 'httpBasicAuthUsername', 'httpBasicAuthPassword',
        'httpBasicAuthHashAlgorithm', 'ipAllowlist', 'watchPaths',
    ];

    private const BOOLEAN_FIELDS = [
        'isHttpBasicAuthEnabled', 'isStatic', 'isSpa', 'isBuildServerEnabled', 'isPreserveRepositoryEnabled',
        'isContainerLabelEscapeEnabled', 'isContainerLabelReadonlyEnabled',
    ];

    private const INTEGER_FIELDS = ['httpBasicAuthBcryptCost', 'httpBasicAuthArgon2idMemoryCost', 'httpBasicAuthArgon2idTimeCost'];

    public static function routeNames(): array
    {
        return ['project.application.configuration'];
    }

    public static function component(): string
    {
        return 'ApplicationGeneral';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var Application $application */
        $application = $resource;
        $user = $request->user();
        $canUpdate = Gate::allows('update', $application);
        $isCompose = $application->build_pack === 'dockercompose';

        // General::mount(): the parse error toast (on the page load, not on each reload of the props) and the
        // saved labels when Coolify manages them and none are saved yet.
        $mountToasts = [];
        try {
            $parsedServices = $application->parse();
            if (is_null($parsedServices) || empty($parsedServices)) {
                $mountToasts[] = ['type' => 'error', 'title' => 'Error', 'description' => 'Failed to parse your docker-compose file. Please check the syntax and try again.'];
            }
        } catch (Throwable $e) {
            $mountToasts[] = ['type' => 'error', 'title' => 'Error', 'description' => $e->getMessage()];
        }
        if ($request->hasHeader('X-Inertia-Partial-Data')) {
            $mountToasts = [];
        }
        if ($isCompose && $canUpdate) {
            $application->settings->save();
        }
        $server = $application->destination->server;
        if ($canUpdate && ! $application->parseContainerLabels() && $server->proxyType() !== 'NONE' && $application->settings->is_container_label_readonly_enabled === true) {
            GenerateApplicationLabels::run($application);
        }

        $form = ReadApplicationGeneralSettings::run($application, $user);
        if ($isCompose && $canUpdate) {
            // mount() clears the domain of a Compose application in the form: Compose domains are per service.
            $form['fqdn'] = null;
        }

        $parameters = $request->route()->parameters();
        $url = fn (string $name): string => route("project.application.general.{$name}", $parameters, absolute: false);
        $usesArgon2id = $form['httpBasicAuthHashAlgorithm'] === HttpBasicAuthHashAlgorithm::ARGON2ID->value;
        $supportsArgon2id = $server->caddySupportsArgon2idBasicAuth();

        return [
            'canUpdate' => $canUpdate,
            'mountToasts' => $mountToasts,
            'form' => self::clientFields($form) + ['siteType' => $form['siteType'], 'dockerComposeRaw' => $form['dockerComposeRaw'], 'dockerCompose' => $form['dockerCompose']],
            'application' => [
                'id' => $application->id,
                'fqdn' => $application->fqdn,
                'buildPack' => $application->build_pack,
                'hasDockerfile' => filled($application->dockerfile),
                'couldSetBuildCommands' => $application->could_set_build_commands(),
                'isStatic' => (bool) $application->settings->is_static,
                'isSpa' => (bool) $application->settings->is_spa,
                'isContainerLabelReadonlyEnabled' => (bool) $application->settings->is_container_label_readonly_enabled,
                'isBuildServerEnabled' => (bool) $application->settings->is_build_server_enabled,
                'isRawComposeDeploymentEnabled' => (bool) $application->settings->is_raw_compose_deployment_enabled,
                'composeParsingVersion3' => (int) $application->compose_parsing_version >= 3,
                'supportsWatchPaths' => $application->supportsWatchPaths(),
                'hasAdditionalServers' => $application->additional_servers->count() > 0,
                'network' => $application->destination->network,
                'isArchiveSource' => (bool) $application->is_archive_source,
                // The version of an archive site: the sha1 of its archive (Livewire shows the first 7 characters).
                'archiveVersion' => preg_match('/^[0-9a-f]{40}$/', (string) $application->git_commit_sha) ? substr((string) $application->git_commit_sha, 0, 7) : null,
            ],
            'configFile' => self::configFile($application),
            // The "Site archive" upload (x-static-archive-dropzone): only for users who can update and deploy.
            'archiveUpload' => $application->is_archive_source && $canUpdate && Gate::allows('deploy', $application) ? [
                'applicationUuid' => $application->uuid,
                'toS3' => UploadStorageService::configuredStorage() !== null,
                'uploadUrl' => route('upload.static-archive', absolute: false),
                'prepareS3Url' => $url('archive.prepare-s3'),
                'deployUrl' => $url('archive.deploy'),
            ] : null,
            'recommendations' => self::recommendations($application),
            'dockerBuildOptions' => [
                'options' => implode(', ', array_keys(DockerBuildOptions::OPTIONS)),
                'placeholders' => DockerBuildOptions::placeholderList(),
            ],
            'server' => [
                'isSwarm' => (bool) $server->isSwarm(),
                'canBuildApplications' => $server->canBuildApplications(),
                'supportsArgon2id' => $supportsArgon2id,
                'argon2idDescription' => match (true) {
                    $supportsArgon2id => 'Memory-hard, more resistant to cracking',
                    $server->proxyType() === ProxyTypes::CADDY->value => 'Needs Caddy 2.11 or newer on this server',
                    default => 'Only supported by the Caddy proxy',
                },
            ],
            'usesArgon2id' => $usesArgon2id,
            'hasBuildServers' => Server::buildServers($application->team()?->id)->exists(),
            'buildServerFallbackPolicy' => $application->environment->project->team->is_build_server_fallback_enabled
                ? 'If no usable build server is available, Coolify builds on the deployment server.'
                : 'If no usable build server is available, the deployment fails.',
            'publicAccess' => self::publicAccess($application, $form['fqdn'], $isCompose),
            'detectedPortInfo' => ReadApplicationGeneralSettings::detectedPortInfo($application),
            'composeBuildCommandPreview' => $canUpdate ? ReadApplicationGeneralSettings::composeBuildCommandPreview($application, $form['dockerComposeCustomBuildCommand'], $form['baseDirectory'], $form['dockerComposeLocation']) : '',
            'composeStartCommandPreview' => $canUpdate ? ReadApplicationGeneralSettings::composeStartCommandPreview($form['dockerComposeCustomStartCommand'], $form['baseDirectory'], $form['dockerComposeLocation']) : '',
            'urls' => [
                'domains' => route('project.application.domains', $parameters, absolute: false),
                'save' => $url('save'),
                'instantSave' => $url('instant-save'),
                'buildPack' => $url('build-pack'),
                'nginx' => $url('nginx'),
                'resetLabels' => $url('reset-labels'),
                'loadCompose' => $url('load-compose'),
                'internalHostname' => $url('internal-hostname'),
                'recommendationApply' => $url('recommendations.apply'),
                'recommendationDismiss' => $url('recommendations.dismiss'),
                'recommendationRestore' => $url('recommendations.restore'),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        if ($type !== 'application') {
            return;
        }
        Route::post('/general', [self::class, 'save'])->name('project.application.general.save');
        Route::post('/general/instant-save', [self::class, 'instantSave'])->name('project.application.general.instant-save');
        Route::post('/general/build-pack', [self::class, 'buildPack'])->name('project.application.general.build-pack');
        Route::post('/general/nginx', [self::class, 'nginx'])->name('project.application.general.nginx');
        Route::post('/general/reset-labels', [self::class, 'resetLabels'])->name('project.application.general.reset-labels');
        Route::post('/general/load-compose', [self::class, 'loadCompose'])->name('project.application.general.load-compose');
        Route::post('/general/internal-hostname', [self::class, 'internalHostname'])->name('project.application.general.internal-hostname');
        Route::post('/general/recommendations/apply', [self::class, 'applyRecommendation'])->name('project.application.general.recommendations.apply');
        Route::post('/general/recommendations/dismiss', [self::class, 'dismissRecommendation'])->name('project.application.general.recommendations.dismiss');
        Route::post('/general/recommendations/restore', [self::class, 'restoreRecommendation'])->name('project.application.general.recommendations.restore');
        StaticArchiveVersionController::routes();
    }

    /**
     * General::submit() (Save, the unsaved bar, the Networking dialog) and confirmDomainUsage() (forceSaveDomains).
     */
    public function save(Request $request): JsonResponse
    {
        $form = $this->form($request);
        $form->submit($request->boolean('forceSaveDomains'));

        return $this->answer($form);
    }

    /**
     * General::instantSave() (the listboxes and checkboxes that save at once), setSiteType() (the client sends
     * isStatic and isSpa of the site type), and confirmManagedLabels() (confirmManagedLabels).
     */
    public function instantSave(Request $request): JsonResponse
    {
        $form = $this->form($request);
        $form->instantSave($request->boolean('confirmManagedLabels'));

        return $this->answer($form);
    }

    /**
     * General::updatedBuildPack(): the Build strategy listbox.
     */
    public function buildPack(Request $request): JsonResponse
    {
        $form = $this->form($request);
        $form->changeBuildPack();

        return $this->answer($form);
    }

    /**
     * General::generateNginxConfiguration() (Generate default, a confirmation dialog with the password step).
     */
    public function nginx(Request $request): JsonResponse
    {
        $form = $this->form($request);
        $request->validate(['type' => ['required', 'string', Rule::in(['static', 'spa'])]]);
        ensurePasswordConfirmation($request->input('password'));
        $form->generateNginxConfiguration($request->string('type')->value());

        return $this->answer($form);
    }

    /**
     * General::resetDefaultLabels(true) (Reset to defaults).
     */
    public function resetLabels(Request $request): JsonResponse
    {
        $form = $this->form($request);
        $form->resetDefaultLabels(manualReset: true);

        return $this->answer($form);
    }

    /**
     * General::loadComposeFile(false) (Reload compose).
     */
    public function loadCompose(Request $request): JsonResponse
    {
        $form = $this->form($request);
        $form->loadComposeFile();

        return $this->answer($form);
    }

    /**
     * InternalAccess::loadCurrentInternalHostname(): the name of the running (or the first) container.
     */
    public function internalHostname(Request $request): JsonResponse
    {
        $application = $this->application($request);
        $this->authorize('view', $application);

        try {
            $containers = getCurrentApplicationContainerStatus($application->destination->server, $application, 0);
            $currentContainer = $containers->first(fn ($container) => data_get($container, 'State') === 'running') ?? $containers->first();
            $hostname = data_get($currentContainer, 'Names');
        } catch (Throwable) {
            $hostname = null;
        }

        return response()->json(['hostname' => is_string($hostname) ? $hostname : null]);
    }

    /**
     * Recommendations::applyFix(): the client reloads the page, so the form gets the changed values (build pack).
     */
    public function applyRecommendation(Request $request): JsonResponse
    {
        [$application, $recommendation] = $this->recommendation($request);
        try {
            ApplyApplicationRecommendation::run($application, $recommendation);
        } catch (Throwable $e) {
            return SectionResponse::error($e->getMessage());
        }

        return SectionResponse::success('Settings saved. Redeploy the application to apply them.');
    }

    /**
     * Recommendations::dismiss().
     */
    public function dismissRecommendation(Request $request): JsonResponse
    {
        [$application, $recommendation] = $this->recommendation($request);
        ApplyApplicationRecommendation::make()->setDismissed($application, $recommendation, true);

        return SectionResponse::toasts([]);
    }

    /**
     * Recommendations::restore().
     */
    public function restoreRecommendation(Request $request): JsonResponse
    {
        [$application, $recommendation] = $this->recommendation($request);
        ApplyApplicationRecommendation::make()->setDismissed($application, $recommendation, false);

        return SectionResponse::toasts([]);
    }

    /**
     * @return array{0: Application, 1: ApplicationRecommendation}
     */
    private function recommendation(Request $request): array
    {
        $application = $this->application($request);
        $this->authorize('update', $application);
        $request->validate(['recommendation' => ['required', 'string', Rule::enum(ApplicationRecommendation::class)]]);

        return [$application, ApplicationRecommendation::from($request->string('recommendation')->value())];
    }

    /**
     * livewire/project/application/recommendations.blade.php: the open and the dismissed recommendations.
     *
     * @return array{open: list<array{value: string, title: string, why: string, severity: string, fixLabel: string, fixNeedsConfirmation: bool}>, dismissed: list<array{value: string, title: string}>}
     */
    private static function recommendations(Application $application): array
    {
        return [
            'open' => ApplicationRecommendation::openFor($application)->map(fn (ApplicationRecommendation $recommendation): array => [
                'value' => $recommendation->value,
                'title' => $recommendation->title(),
                'why' => $recommendation->why($application),
                'severity' => $recommendation->severity($application),
                'fixLabel' => $recommendation->fixLabel(),
                'fixNeedsConfirmation' => $recommendation->fixNeedsConfirmation(),
            ])->values()->all(),
            'dismissed' => ApplicationRecommendation::dismissedFor($application)->map(fn (ApplicationRecommendation $recommendation): array => [
                'value' => $recommendation->value,
                'title' => $recommendation->title(),
            ])->values()->all(),
        ];
    }

    /**
     * components/project-config/readonly-notice.blade.php and the coolify.json hint of general.blade.php.
     *
     * @return array{readonlyBranch: string|null, readonly: bool, configUrl: string|null, unlinkedHint: bool}
     */
    private static function configFile(Application $application): array
    {
        $link = ManagedResources::link($application);
        $configUrl = $link ? EnvironmentConfigurationPage::url($link->environment, absolute: false) : null;

        return [
            'readonly' => $link !== null,
            'readonlyBranch' => $configUrl !== null && $link->isGit() ? $link->branch : null,
            'configUrl' => $configUrl,
            'unlinkedHint' => app(UnlinkedConfigFileHint::class)->shows($application),
        ];
    }

    private function application(Request $request): Application
    {
        $application = ConfigurationResource::fromRequest($request)->resource;
        abort_unless($application instanceof Application, 404);

        return $application;
    }

    /**
     * The authorized application and the form of the request: the editable fields from the request (with their
     * types), the others from the database.
     */
    private function form(Request $request): SaveApplicationGeneralSettings
    {
        $application = $this->application($request);
        $this->authorize('update', $application);

        $rules = [];
        foreach (self::STRING_FIELDS as $field) {
            $rules[$field] = ['present', 'nullable', 'string'];
        }
        foreach (self::BOOLEAN_FIELDS as $field) {
            $rules[$field] = ['required', 'boolean'];
        }
        foreach (self::INTEGER_FIELDS as $field) {
            $rules[$field] = ['required', 'integer'];
        }
        $input = $request->validate(['form' => ['required', 'array'], ...collect($rules)->mapWithKeys(fn (array $rule, string $field) => ["form.{$field}" => $rule])->all()])['form'];

        $data = [
            ...ReadApplicationGeneralSettings::run($application, $request->user()),
            // Not in this form: the git source, the redirect, and the Compose file come from the database.
            'gitRepository' => $application->git_repository,
            'dockerComposeRaw' => $application->docker_compose_raw,
            'fqdn' => $application->build_pack === 'dockercompose' ? null : $application->fqdn,
        ];
        foreach (self::STRING_FIELDS as $field) {
            $data[$field] = $input[$field] ?? null;
        }
        foreach (self::BOOLEAN_FIELDS as $field) {
            $data[$field] = filter_var($input[$field], FILTER_VALIDATE_BOOLEAN);
        }
        foreach (self::INTEGER_FIELDS as $field) {
            $data[$field] = (int) $input[$field];
        }

        return new SaveApplicationGeneralSettings($application, $request->user(), $data);
    }

    private function answer(SaveApplicationGeneralSettings $form): JsonResponse
    {
        return SectionResponse::toasts($form->toasts, [
            'form' => self::clientFields($form->data) + ['siteType' => $form->data['siteType'] ?? null, 'dockerComposeRaw' => $form->data['dockerComposeRaw'] ?? null],
            'fieldErrors' => (object) $form->fieldErrors,
            'domainConflicts' => $form->domainConflicts,
            'labelHostsLostOnManagedLabels' => $form->labelHostsLostOnManagedLabels,
            'networkingSaved' => $form->networkingSaved,
        ]);
    }

    /**
     * @param  array<string, mixed>  $data
     * @return array<string, mixed>
     */
    private static function clientFields(array $data): array
    {
        return collect($data)->only([...self::STRING_FIELDS, ...self::BOOLEAN_FIELDS, ...self::INTEGER_FIELDS])->all();
    }

    /**
     * The Public access card: the first domain and the count of the others.
     *
     * @return array{primaryDomain: string|null, domainCount: int}
     */
    private static function publicAccess(Application $application, ?string $fqdn, bool $isCompose): array
    {
        $domainCount = 0;
        $primaryDomain = null;
        if ($isCompose) {
            $composeDomains = $application->docker_compose_domains ? json_decode($application->docker_compose_domains, true) : null;
            if (is_array($composeDomains)) {
                foreach ($composeDomains as $serviceDomain) {
                    $domainString = data_get($serviceDomain, 'domain');
                    if (filled($domainString)) {
                        $domainCount += countDomains($domainString);
                        $primaryDomain ??= collect(explode(',', $domainString))->map(fn ($domain) => trim($domain))->first(fn ($domain) => filled($domain));
                    }
                }
            }
        } elseif (filled($fqdn)) {
            $domainCount = countDomains($fqdn);
            $primaryDomain = collect(explode(',', $fqdn))->map(fn ($domain) => trim($domain))->first(fn ($domain) => filled($domain));
        }

        return ['primaryDomain' => $primaryDomain, 'domainCount' => $domainCount];
    }
}
