<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Application\ApproveForkPreviewCommit;
use App\Actions\Application\Preview\AddApplicationPreview;
use App\Actions\Application\Preview\DeleteApplicationPreview;
use App\Actions\Application\Preview\DeployApplicationPreview;
use App\Actions\Application\Preview\PreviewDomainEditor;
use App\Actions\Application\Preview\SavePreviewDockerTag;
use App\Actions\Application\Preview\SavePreviewSettings;
use App\Actions\Application\Preview\StopApplicationPreviewDeployment;
use App\Actions\Application\Preview\UpdatePreviewUrlTemplate;
use App\Actions\Domains\Dns\ApplyDnsRecordConfigurationFinished;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Services\Dns\ManagedDnsRecordCleanup;
use App\Support\DomainPortOverrides;
use App\Support\DomainUrlParts;
use App\Support\ValidationPatterns;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Illuminate\Validation\ValidationException;

/**
 * The Preview deployments section of applications (Livewire Project\Application\Previews with Preview\Form and
 * PreviewDomains): components/resource/sections/PreviewDeployments.svelte.
 *
 * Previews are addressed by pull request id (actions) or preview id (Docker tag, domains), always within the
 * application of the route. Domain rows are addressed by their status key (sha256 of URL and service), not by position.
 */
class PreviewDeploymentsSection extends Controller implements ResourceSection, SectionRoutes
{
    public static function routeNames(): array
    {
        return ['project.application.preview-deployments'];
    }

    public static function component(): string
    {
        return 'PreviewDeployments';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var Application $resource */
        $parameters = $request->route()->parameters();
        $url = fn (string $name, array $query = []) => route("project.application.preview-deployments.{$name}", [...$parameters, ...$query], absolute: false);

        return [
            'canUpdate' => Gate::allows('update', $resource),
            'canDeploy' => Gate::allows('deploy', $resource),
            'canDelete' => Gate::allows('delete', $resource),
            'gitBased' => $resource->git_based(),
            'isGithubAppSource' => $resource->isGithubAppSource(),
            'buildPack' => $resource->build_pack,
            'isPreviewDeploymentsEnabled' => (bool) $resource->settings->is_preview_deployments_enabled,
            'isPrDeploymentsPublicEnabled' => (bool) ($resource->settings->is_pr_deployments_public_enabled ?? false),
            'isPrDeploymentsPublicApprovalRequired' => (bool) ($resource->settings->is_pr_deployments_public_approval_required ?? true),
            'useProductionValuesInPreviews' => (bool) ($resource->settings->use_production_values_in_previews ?? true),
            'previewUrlTemplate' => UpdatePreviewUrlTemplate::generatedPattern($resource),
            'previewServerName' => count($resource->additional_servers) > 0 ? $resource->destination->server->name : null,
            'forceHttps' => $resource->isForceHttpsEnabled(),
            'previews' => $resource->previews->map(fn (ApplicationPreview $preview): array => self::previewProps($preview, $parameters))->values()->all(),
            'urls' => [
                'settings' => $url('settings'),
                'forkApproval' => $url('fork-approval'),
                'approve' => $url('approve'),
                'template' => $url('template'),
                'pullRequests' => $url('pull-requests'),
                'add' => $url('add'),
                'deploy' => $url('deploy'),
                'manual' => $url('manual'),
                'stop' => $url('stop'),
                'delete' => $url('delete'),
                'dockerTag' => $url('docker-tag'),
                'domains' => $url('domains'),
            ],
        ];
    }

    /**
     * One preview of previews.blade.php with the domain rows of preview-domains.blade.php.
     *
     * @param  array<string, string>  $parameters
     * @return array<string, mixed>
     */
    private static function previewProps(ApplicationPreview $preview, array $parameters): array
    {
        $editor = new PreviewDomainEditor($preview);
        $isCompose = $editor->isCompose();
        $htmlUrl = (string) $preview->pull_request_html_url;
        $restartLimit = $preview->stoppedAfterRestartLimit()
            ? max($preview->restart_count ?? 0, $preview->restartLimitMaximum())
            : null;

        return [
            'id' => $preview->id,
            'pullRequestId' => $preview->pull_request_id,
            'status' => (string) $preview->status,
            'isStopped' => str($preview->status)->startsWith('exited'),
            'fqdn' => $preview->fqdn,
            'pullRequestHtmlUrl' => str($htmlUrl)->startsWith(['https://', 'http://']) ? $htmlUrl : null,
            'restartLimitCount' => $restartLimit,
            'dockerTag' => $preview->docker_registry_image_tag,
            'deploymentLogsUrl' => route('project.application.deployment.index', [...$parameters, 'pull_request_id' => $preview->pull_request_id], absolute: false),
            'runtimeLogsUrl' => route('project.application.logs', [...$parameters, 'pull_request_id' => $preview->pull_request_id], absolute: false),
            'isCompose' => $isCompose,
            // PreviewDomains::mount(): parsed once per page load (each parse queues a file sync job).
            'composeServices' => $isCompose ? $editor->composeServices() : [],
            'domains' => array_map(fn (array $row): array => self::rowProps($editor, $row), $editor->rows()),
            'approval' => self::approvalProps($preview),
        ];
    }

    /**
     * The approval box of a fork pull request (previews.blade.php): waiting, waited (approval turned off), or approved.
     *
     * @return array<string, mixed>|null
     */
    private static function approvalProps(ApplicationPreview $preview): ?array
    {
        if ($preview->isWaitingForApproval()) {
            return [
                'state' => 'waiting',
                'commit' => (string) $preview->pending_approval_commit,
                'commitUrl' => $preview->pendingApprovalCommitUrl(),
                'isForkPullRequest' => $preview->is_fork_pull_request,
                'canApprove' => Gate::allows('approve', $preview),
            ];
        }
        if (filled($preview->pending_approval_commit)) {
            return ['state' => 'waited', 'commit' => (string) $preview->pending_approval_commit];
        }
        if (filled($preview->approved_commit)) {
            return ['state' => 'approved', 'commit' => (string) $preview->approved_commit];
        }

        return null;
    }

    /**
     * @param  array<string, mixed>  $row
     * @return array<string, mixed>
     */
    private static function rowProps(PreviewDomainEditor $editor, array $row): array
    {
        $editParts = DomainUrlParts::split($row['url']);
        if ($row['has_port_override'] ?? false) {
            $editParts['port'] = (string) $row['internal_port'];
        }

        return [
            'key' => $editor->statusKey($row['url'], $row['service']),
            'url' => $row['url'],
            'display' => getFqdnWithoutPort($row['url']),
            'service' => $row['service'],
            'redirect' => $row['redirect'],
            'internalPort' => $row['internal_port'],
            'hasPortOverride' => (bool) $row['has_port_override'],
            'dnsStatus' => $row['dns_status'],
            'dnsMessage' => $row['dns_message'],
            'editParts' => $editParts,
        ];
    }

    public static function routes(string $type): void
    {
        if ($type !== 'application') {
            return;
        }
        Route::prefix('/preview-deployments')->name('project.application.preview-deployments.')->group(function (): void {
            Route::post('/settings', [self::class, 'settings'])->name('settings');
            Route::post('/fork-approval', [self::class, 'forkApproval'])->name('fork-approval');
            Route::post('/approve', [self::class, 'approve'])->name('approve');
            Route::post('/template', [self::class, 'template'])->name('template');
            Route::post('/pull-requests', [self::class, 'pullRequests'])->name('pull-requests');
            Route::post('/add', [self::class, 'add'])->name('add');
            Route::post('/deploy', [self::class, 'deploy'])->name('deploy');
            Route::post('/manual', [self::class, 'manual'])->name('manual');
            Route::post('/stop', [self::class, 'stop'])->name('stop');
            Route::post('/delete', [self::class, 'delete'])->name('delete');
            Route::post('/docker-tag', [self::class, 'dockerTag'])->name('docker-tag');
            Route::post('/domains', [self::class, 'domains'])->name('domains');
        });
    }

    /**
     * Previews::savePreviewSettings() and togglePreviewDeployments().
     */
    public function settings(Request $request): JsonResponse
    {
        $application = $this->application($request);
        $this->authorize('update', $application);
        $request->validate([
            'isPreviewDeploymentsEnabled' => ['required', 'boolean'],
            'isPrDeploymentsPublicEnabled' => ['required', 'boolean'],
            'useProductionValuesInPreviews' => ['required', 'boolean'],
        ]);

        SavePreviewSettings::run($application, $request->boolean('isPreviewDeploymentsEnabled'), $request->boolean('isPrDeploymentsPublicEnabled'), $request->boolean('useProductionValuesInPreviews'));

        return SectionResponse::success('Settings saved.');
    }

    /**
     * Previews::saveForkApprovalSetting(): only the fork approval policy, so that a stale value in another save cannot
     * turn approval off.
     */
    public function forkApproval(Request $request): JsonResponse
    {
        $application = $this->application($request);
        $this->authorize('update', $application);
        $request->validate(['isPrDeploymentsPublicApprovalRequired' => ['required', 'boolean']]);

        SavePreviewSettings::make()->saveForkApproval($application, $request->boolean('isPrDeploymentsPublicApprovalRequired'));

        return SectionResponse::success('Settings saved.');
    }

    /**
     * Previews::approveForkCommit(): the ModalConfirmation contract (lib/confirmation.ts). An admin approves the
     * reviewed commit of a fork pull request and deploys it.
     */
    public function approve(Request $request): JsonResponse
    {
        $application = $this->application($request);
        // The preview of this application first (404), then the approve ability, then the input.
        $preview = $application->previews()->whereKey($request->integer('previewId'))->firstOrFail();
        $this->authorize('approve', $preview);
        $request->validate(['commit' => ['required', 'string']]);

        try {
            $result = ApproveForkPreviewCommit::run($preview, $request->string('commit')->value());
        } catch (\Throwable $e) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($this->errorMessage($e))]]);
        }
        if ($result['status'] === 'queue_full') {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Deployment queue full', 'description' => e($result['message'])]]);
        }
        if ($result['status'] === 'skipped') {
            return response()->json(['toast' => ['type' => 'success', 'title' => 'Deployment skipped', 'description' => e($result['message'])]]);
        }

        return response()->json(['redirect' => route('project.application.deployment.show', [
            ...$request->route()->parameters(),
            'deployment_uuid' => $result['deployment_uuid'],
        ], absolute: false)]);
    }

    /**
     * Preview\Form::submit() and resetToDefault() (reset: true).
     */
    public function template(Request $request): JsonResponse
    {
        $application = $this->application($request);
        $this->authorize('update', $application);
        if ($request->boolean('reset')) {
            UpdatePreviewUrlTemplate::run($application, null);
        } else {
            $request->validate(['previewUrlTemplate' => ['required', 'string']]);
            UpdatePreviewUrlTemplate::run($application, (string) $request->input('previewUrlTemplate'));
        }

        return SectionResponse::toasts([['success', 'Success', 'Preview url template updated.']], ['saved' => true]);
    }

    /**
     * Previews::load_prs(): the open pull requests of the repository (GitHub App sources only).
     */
    public function pullRequests(Request $request): JsonResponse
    {
        $application = $this->application($request);
        $this->authorize('update', $application);

        try {
            if (! $application->isGithubAppSource()) {
                throw new \Exception('Loading pull requests is only supported for GitHub App sources.');
            }
            ['rate_limit_remaining' => $rateLimitRemaining, 'data' => $data] = githubApi(source: $application->source, endpoint: '/repos/'.gitRepositorySlug($application->git_repository).'/pulls');
        } catch (\Throwable $e) {
            return SectionResponse::toasts([['error', 'Error', e($e->getMessage())]], ['rateLimitRemaining' => 0]);
        }

        return response()->json([
            'rateLimitRemaining' => $rateLimitRemaining,
            'pullRequests' => collect($data)->sortBy('number')->values()->map(fn ($pullRequest): array => [
                'number' => (int) data_get($pullRequest, 'number'),
                'title' => (string) data_get($pullRequest, 'title'),
                'htmlUrl' => str(data_get($pullRequest, 'html_url'))->startsWith(['https://', 'http://']) ? data_get($pullRequest, 'html_url') : null,
                'rawHtmlUrl' => data_get($pullRequest, 'html_url'),
            ])->all(),
        ]);
    }

    /**
     * Previews::add() (Configure) and add_and_deploy() (deploy: true).
     */
    public function add(Request $request): JsonResponse
    {
        $application = $this->application($request);
        $deploy = $request->boolean('deploy');
        if ($deploy) {
            $this->authorize('deploy', $application);
        }
        $this->authorize('update', $application);
        $request->validate([
            'pullRequestId' => ['required', 'integer'],
            'htmlUrl' => ['nullable', 'string'],
            'dockerTag' => ['nullable', 'string'],
        ]);
        $pullRequestId = $request->integer('pullRequestId');
        $htmlUrl = $request->input('htmlUrl');
        $dockerTag = $request->input('dockerTag');

        $toasts = [];
        try {
            AddApplicationPreview::run($application, $pullRequestId, $htmlUrl, $dockerTag);
            if ($application->build_pack !== 'dockercompose') {
                $toasts[] = ['success', 'Success', 'Preview added.'];
            }
        } catch (\Throwable $e) {
            $toasts[] = ['error', 'Error', e($this->errorMessage($e))];
        }
        if (! $deploy) {
            return SectionResponse::toasts($toasts);
        }

        return $this->queueDeployment($request, $application, $pullRequestId, $htmlUrl, false, $dockerTag, $toasts);
    }

    /**
     * Previews::deploy() and force_deploy_without_cache() (forceRebuild: true).
     */
    public function deploy(Request $request): JsonResponse
    {
        $application = $this->application($request);
        $this->authorize('deploy', $application);
        $request->validate([
            'pullRequestId' => ['required', 'integer'],
            'forceRebuild' => ['boolean'],
        ]);
        $pullRequestId = $request->integer('pullRequestId');
        $forceRebuild = $request->boolean('forceRebuild');

        return $this->queueDeployment($request, $application, $pullRequestId, null, $forceRebuild,
            $forceRebuild ? DeployApplicationPreview::existingDockerTag($application, $pullRequestId) : null);
    }

    /**
     * Previews::addDockerImagePreview() (Manual preview of Docker Image applications).
     */
    public function manual(Request $request): JsonResponse
    {
        $application = $this->application($request);
        $this->authorize('deploy', $application);
        $request->merge([
            'manualPullRequestId' => filled($request->input('manualPullRequestId')) ? trim((string) $request->input('manualPullRequestId')) : null,
            'manualDockerTag' => filled($request->input('manualDockerTag')) ? trim((string) $request->input('manualDockerTag')) : null,
        ]);
        $request->validate([
            'manualPullRequestId' => 'integer|min:1|nullable',
            'manualDockerTag' => ValidationPatterns::dockerImageTagRules(),
        ]);

        if ($application->build_pack !== 'dockerimage') {
            return SectionResponse::error('Manual Docker Image previews are only available for Docker Image applications.');
        }
        if ($request->input('manualPullRequestId') === null || str($request->input('manualDockerTag'))->isEmpty()) {
            return SectionResponse::error('Both pull request id and docker tag are required.');
        }

        $request->merge([
            'deploy' => true,
            'pullRequestId' => (int) $request->input('manualPullRequestId'),
            'htmlUrl' => null,
            'dockerTag' => $request->input('manualDockerTag'),
        ]);

        return $this->add($request);
    }

    /**
     * Previews::stop() (confirmation dialog without a password).
     */
    public function stop(Request $request): JsonResponse
    {
        $application = $this->application($request);
        $this->authorize('deploy', $application);
        $request->validate(['pullRequestId' => ['required', 'integer']]);

        try {
            StopApplicationPreviewDeployment::run($application, $request->integer('pullRequestId'));
        } catch (\Throwable $e) {
            return $this->confirmationToast('error', e($this->errorMessage($e)));
        }

        return $this->confirmationToast('success', 'Preview Deployment stopped.');
    }

    /**
     * Previews::delete() (confirmation dialog without a password).
     */
    public function delete(Request $request): JsonResponse
    {
        $application = $this->application($request);
        $this->authorize('delete', $application);
        $request->validate(['pullRequestId' => ['required', 'integer']]);

        $preview = DeleteApplicationPreview::run($application, $request->integer('pullRequestId'));
        if (! $preview) {
            return $this->confirmationToast('error', 'Preview not found.');
        }

        return $this->confirmationToast('success', 'Preview deletion started. It may take a few moments to complete.');
    }

    /**
     * Previews::save_preview(): the Docker tag of a preview (Docker Image applications).
     */
    public function dockerTag(Request $request): JsonResponse
    {
        $application = $this->application($request);
        $this->authorize('update', $application);
        $request->validate([
            'previewId' => ['required', 'integer'],
            'dockerTag' => ValidationPatterns::dockerImageTagRules(),
        ], [], ['dockerTag' => 'docker tag']);
        $preview = $application->previews()->find($request->integer('previewId'));
        if (! $preview) {
            return SectionResponse::error('Preview not found');
        }

        SavePreviewDockerTag::run($preview, $request->input('dockerTag'));

        return SectionResponse::success('Preview saved.<br><br>Do not forget to redeploy the preview to apply the changes.');
    }

    /**
     * PreviewDomains: add, generate, update, regenerate (hostname), remove, check (one or all), poll, and dnsFinished.
     * The answer carries `rows` (the domain rows of the preview) for the last two; the others reload sectionProps.
     */
    public function domains(Request $request): JsonResponse
    {
        $application = $this->application($request);
        $request->validate([
            'previewId' => ['required', 'integer'],
            'action' => ['required', 'string', 'in:add,generate,update,regenerate,remove,check,poll,dnsFinished'],
            'key' => ['nullable', 'string', 'size:64'],
            'service' => ['nullable', 'string'],
            'force' => ['boolean'],
            'parts' => ['nullable', 'array'],
            'parts.scheme' => ['nullable', 'string', 'in:http,https'],
            'parts.host' => ['nullable', 'string', 'max:2048'],
            'parts.port' => ['nullable'],
            'parts.path' => ['nullable', 'string', 'max:2048'],
            'checking' => ['nullable', 'array'],
            'checking.*' => ['string', 'size:64'],
            'event' => ['required_if:action,dnsFinished', 'array'],
        ]);
        $action = (string) $request->input('action');
        $this->authorize($action === 'poll' ? 'view' : 'update', $application);
        $preview = $application->previews()->findOrFail($request->integer('previewId'));
        $editor = new PreviewDomainEditor($preview);

        return match ($action) {
            'add' => $this->addDomain($request, $editor),
            'generate' => $this->generateDomain($request, $editor),
            'update' => $this->updateDomain($request, $editor),
            'regenerate' => $this->regenerateHost($request, $editor),
            'remove' => $this->removeDomain($request, $editor),
            'check' => $this->checkDns($request, $editor),
            'poll' => $this->pollDns($request, $editor),
            'dnsFinished' => $this->dnsFinished($request, $editor),
        };
    }

    /**
     * PreviewDomains::addDomain().
     */
    private function addDomain(Request $request, PreviewDomainEditor $editor): JsonResponse
    {
        $composeServices = $editor->isCompose() ? $editor->composeServices() : [];
        $service = $editor->isCompose() ? $request->input('service') : null;
        if ($editor->isCompose() && ($service === null || ! in_array($service, $composeServices, true))) {
            throw ValidationException::withMessages(['service' => 'Select a valid Compose service.']);
        }
        $parts = $this->parts($request);
        [$domain, $error] = $editor->validatedDomain($parts);
        if ($domain === null) {
            throw ValidationException::withMessages(['host' => $error]);
        }
        $rows = $editor->rows();
        $canonicalDomain = DomainPortOverrides::withoutPort($domain);
        if (collect($rows)->contains(fn (array $row): bool => DomainPortOverrides::withoutPort($row['url']) === $canonicalDomain && $row['service'] === $service)) {
            throw ValidationException::withMessages(['host' => 'This domain is already configured.']);
        }
        $port = $editor->portFromParts($parts);
        if (! $request->boolean('force') && $editor->portNeedsConfirmation($port, serviceName: $service)) {
            return response()->json(['portWarning' => $port]);
        }

        $row = $editor->makeRow($domain, $service);
        $checkId = new_public_id();
        $row['dns_status'] = 'checking';
        $row['dns_message'] = 'Checking DNS...';
        $row['check_id'] = $checkId;
        $rows[] = $row;
        $index = array_key_last($rows);
        $saved = $editor->persist($rows, $index);
        if ($saved === null) {
            return SectionResponse::error('Compose configuration could not be parsed. Preview domains were not changed.');
        }
        $domain = $saved[$index]['url'] ?? DomainPortOverrides::withoutPort($domain);

        try {
            $editor->queueDnsCheck($domain, $service, $checkId);
        } catch (\Throwable) {
            $saved[$index]['dns_status'] = 'skipped';
            $saved[$index]['dns_message'] = 'DNS check could not be started.';
            $saved[$index]['check_id'] = null;
            $editor->persistDnsStatuses($saved, [$editor->statusKey($saved[$index]['url'], $saved[$index]['service'])]);

            return SectionResponse::toasts([['error', 'Error', 'Domain added, but the DNS check could not be started. Try again from the preview domains list.']], ['saved' => true]);
        }

        return SectionResponse::toasts([['success', 'Success', 'Domain added. DNS check started.']], ['saved' => true]);
    }

    /**
     * PreviewDomains::generateDomain().
     */
    private function generateDomain(Request $request, PreviewDomainEditor $editor): JsonResponse
    {
        $preview = $editor->preview;
        $preview->refresh();
        $dnsCleanup = app(ManagedDnsRecordCleanup::class);
        $previousDnsHostnames = $dnsCleanup->hostnamesOf($preview);
        if ($editor->isCompose()) {
            $rows = $editor->rows();
            $service = $request->input('service');
            if ($service === null && $rows === []) {
                $preview->generate_preview_fqdn_compose(generateWithoutApplicationDomain: true);
            } else {
                $service ??= data_get($rows, '0.service');
                foreach ($editor->generateComposeDomains((string) $service) as $domain) {
                    $alreadyExists = collect($rows)->contains(
                        fn (array $row): bool => DomainPortOverrides::withoutPort($row['url']) === DomainPortOverrides::withoutPort($domain)
                            && $row['service'] === $service
                    );
                    if (! $alreadyExists) {
                        $rows[] = $editor->makeRow($domain, $service);
                    }
                }
                if ($editor->persist($rows) === null) {
                    return SectionResponse::error('Compose configuration could not be parsed. Preview domains were not changed.');
                }
            }
        } else {
            $preview->generate_preview_fqdn(generateWithoutApplicationDomain: true);
        }
        $dnsCleanup->queueReleaseOfRemovedHostnames($preview, $previousDnsHostnames, $preview->application->team()->id);

        return SectionResponse::toasts([['success', 'Success', 'Domain generated.']], ['saved' => true]);
    }

    /**
     * PreviewDomains::updateDomain(): the row of `key` gets the new address.
     */
    private function updateDomain(Request $request, PreviewDomainEditor $editor): JsonResponse
    {
        $rows = $editor->rows();
        $index = $this->rowIndex($editor, $rows, (string) $request->input('key'));
        if ($index === null) {
            return SectionResponse::toasts([]);
        }
        $parts = $this->parts($request);
        [$domain, $error] = $editor->validatedDomain($parts);
        if ($domain === null) {
            throw ValidationException::withMessages(['host' => $error]);
        }
        $oldUrl = $rows[$index]['url'];
        $dnsRelevantChange = DomainUrlParts::hasDnsRelevantChange($oldUrl, $domain);
        if (! $request->boolean('force') && $editor->portNeedsConfirmation($editor->portFromParts($parts), $editor->currentRowPort($oldUrl), $rows[$index]['service'])) {
            return response()->json(['portWarning' => $editor->portFromParts($parts)]);
        }
        $preview = $editor->preview;
        if (blank(DomainUrlParts::split($domain)['port'] ?? null)) {
            $portOverrides = $preview->domain_port_overrides ?? [];
            unset($portOverrides[DomainPortOverrides::withoutPort($oldUrl)]);
            unset($portOverrides[DomainPortOverrides::withoutPort($domain)]);
            $preview->domain_port_overrides = $portOverrides ?: null;
        }
        $rows[$index]['url'] = $domain;
        $checkId = $dnsRelevantChange ? new_public_id() : null;
        if ($dnsRelevantChange) {
            $rows[$index]['dns_status'] = 'checking';
            $rows[$index]['dns_message'] = 'Checking DNS...';
            $rows[$index]['check_id'] = $checkId;
        }
        $saved = $editor->persist($rows, $dnsRelevantChange ? $index : null);
        if ($saved === null) {
            return SectionResponse::error('Compose configuration could not be parsed. Preview domains were not changed.');
        }
        if (! $dnsRelevantChange) {
            return SectionResponse::toasts([['success', 'Success', 'Domain updated.']], ['saved' => true]);
        }

        try {
            $editor->queueDnsCheck($saved[$index]['url'], $saved[$index]['service'], $checkId);
        } catch (\Throwable) {
            $saved[$index]['dns_status'] = 'skipped';
            $saved[$index]['dns_message'] = 'DNS check could not be started.';
            $saved[$index]['check_id'] = null;
            $editor->persistDnsStatuses($saved, [$editor->statusKey($saved[$index]['url'], $saved[$index]['service'])]);

            return SectionResponse::toasts([['error', 'Error', 'Domain updated, but the DNS check could not be started. Try again from the preview domains list.']], ['saved' => true]);
        }

        return SectionResponse::toasts([['success', 'Success', 'Domain updated. DNS check started.']], ['saved' => true]);
    }

    /**
     * PreviewDomains::regenerateEditingDomain(): a new host for the edit dialog (nothing is saved).
     */
    private function regenerateHost(Request $request, PreviewDomainEditor $editor): JsonResponse
    {
        $host = $editor->regeneratedHost((string) $request->input('parts.host', ''));
        if ($host === null) {
            return SectionResponse::error('No server found for this preview.');
        }

        return response()->json(['host' => $host === '' ? null : $host]);
    }

    /**
     * PreviewDomains::removeDomainByKey().
     */
    private function removeDomain(Request $request, PreviewDomainEditor $editor): JsonResponse
    {
        $rows = $editor->rows();
        $index = $this->rowIndex($editor, $rows, (string) $request->input('key'));
        if ($index === null) {
            return response()->json([]);
        }
        unset($rows[$index]);
        if ($editor->persist(array_values($rows)) === null) {
            return $this->confirmationToast('error', 'Compose configuration could not be parsed. Preview domains were not changed.');
        }

        return $this->confirmationToast('success', 'Domain removed.');
    }

    /**
     * PreviewDomains::checkDomainDns() (key) and checkAllDns() (no key).
     */
    private function checkDns(Request $request, PreviewDomainEditor $editor): JsonResponse
    {
        $rows = $editor->rows();
        $indexes = $request->filled('key')
            ? array_filter([$this->rowIndex($editor, $rows, (string) $request->input('key'))], fn (?int $index): bool => $index !== null)
            : array_keys($rows);
        foreach ($indexes as $index) {
            $row = $rows[$index];
            $statusKey = $editor->statusKey($row['url'], $row['service']);
            $checkId = new_public_id();
            $rows[$index]['dns_status'] = 'checking';
            $rows[$index]['dns_message'] = 'Checking DNS...';
            $rows[$index]['check_id'] = $checkId;
            $editor->persistDnsStatuses($rows, [$statusKey]);

            try {
                $editor->queueDnsCheck($row['url'], $row['service'], $checkId);
            } catch (\Throwable) {
                $rows[$index]['dns_status'] = 'skipped';
                $rows[$index]['dns_message'] = 'DNS check could not be started.';
                $rows[$index]['check_id'] = null;
                $editor->persistDnsStatuses($rows, [$statusKey]);
            }
        }

        return SectionResponse::toasts([]);
    }

    /**
     * PreviewDomains::pollDnsChecks() (wire:poll.2000ms while a check runs): the rows, and a toast for each row of
     * `checking` (status keys that the browser showed as checking) whose check finished.
     */
    private function pollDns(Request $request, PreviewDomainEditor $editor): JsonResponse
    {
        $checking = (array) $request->input('checking', []);
        $rows = array_map(fn (array $row): array => self::rowProps($editor, $row), $editor->rows());
        $toasts = [];
        foreach ($rows as $row) {
            if (! in_array($row['key'], $checking, true) || $row['dnsStatus'] === 'checking') {
                continue;
            }
            $host = parse_url($row['url'], PHP_URL_HOST) ?: $row['url'];
            $toasts[] = match ($row['dnsStatus']) {
                'ok' => ['success', 'Success', e("DNS is configured correctly for {$host}.")],
                'failed' => ['error', 'Error', e("DNS is not configured for {$host}. Review the required DNS record. If you changed it recently, DNS propagation can take some time, so please try again later.")],
                default => ['info', 'Info', e("DNS check skipped for {$host}.")],
            };
        }

        return SectionResponse::toasts($toasts, ['rows' => $rows]);
    }

    /**
     * PreviewDomains::dnsRecordConfigurationFinished(): the DnsRecordConfigurationFinished team event, passed on by the
     * browser. An event of another resource gets an empty answer.
     */
    private function dnsFinished(Request $request, PreviewDomainEditor $editor): JsonResponse
    {
        $event = ApplyDnsRecordConfigurationFinished::payload((array) $request->input('event'));
        $preview = $editor->preview;
        if (! is_string($event['hostname'] ?? null) || ! is_bool($event['successful'] ?? null) || ! is_string($event['message'] ?? null)
            || ! is_numeric($event['teamId'] ?? null) || (int) $event['teamId'] !== $preview->team()?->id
            || ($event['resourceType'] ?? null) !== $preview->getMorphClass()
            || ! is_scalar($event['resourceId'] ?? null) || (string) $event['resourceId'] !== (string) $preview->getKey()) {
            return response()->json([]);
        }

        $toast = $event['successful']
            ? ['success', 'Success', e($event['message'])]
            : ['error', 'Error', e("DNS record could not be added for {$event['hostname']}: {$event['message']}")];

        return SectionResponse::toasts([$toast], ['rows' => array_map(fn (array $row): array => self::rowProps($editor, $row), $editor->rows())]);
    }

    /**
     * @param  list<array<string, mixed>>  $rows
     */
    private function rowIndex(PreviewDomainEditor $editor, array $rows, string $key): ?int
    {
        $index = collect($rows)->search(fn (array $row): bool => hash_equals($editor->statusKey($row['url'], $row['service']), $key));

        return $index === false ? null : (int) $index;
    }

    /**
     * The domain parts of the request (components/forms/domain-input.blade.php).
     *
     * @return array{scheme: string, host: string, port: string, path: string}
     */
    private function parts(Request $request): array
    {
        return [
            'scheme' => (string) ($request->input('parts.scheme') ?: 'https'),
            'host' => (string) $request->input('parts.host', ''),
            'port' => (string) $request->input('parts.port', ''),
            'path' => (string) $request->input('parts.path', ''),
        ];
    }

    /**
     * Queues a preview deployment and answers the URL of the deployment page (Previews::deploy()).
     *
     * @param  list<array{0: string, 1: string, 2?: string}>  $toasts  Toasts of an earlier step (add_and_deploy).
     */
    private function queueDeployment(Request $request, Application $application, int $pullRequestId, ?string $htmlUrl, bool $forceRebuild, ?string $dockerTag, array $toasts = []): JsonResponse
    {
        try {
            $result = DeployApplicationPreview::run($application, $pullRequestId, $htmlUrl, $forceRebuild, $dockerTag);
        } catch (\Throwable $e) {
            return SectionResponse::toasts([...$toasts, ['error', 'Error', e($this->errorMessage($e))]]);
        }
        if ($result['status'] === 'queue_full') {
            return SectionResponse::toasts([...$toasts, ['error', 'Deployment queue full', e($result['message'] ?? '')]]);
        }
        if ($result['status'] === 'skipped') {
            return SectionResponse::toasts([...$toasts, ['success', 'Deployment skipped', e($result['message'] ?? '')]]);
        }

        return SectionResponse::toasts($toasts, [
            'redirect' => route('project.application.deployment.show', [
                ...$request->route()->parameters(),
                'deployment_uuid' => $result['deployment_uuid'],
            ], absolute: false),
        ]);
    }

    /**
     * The message of handleError(): the first validation message, or the message of the exception.
     */
    private function errorMessage(\Throwable $e): string
    {
        if ($e instanceof ValidationException) {
            return (string) collect($e->errors())->flatten()->first();
        }

        return $e->getMessage();
    }

    /**
     * The answer for lib/confirmation.ts (ModalConfirmation): {toast}.
     */
    private function confirmationToast(string $type, string $description): JsonResponse
    {
        return response()->json(['toast' => ['type' => $type, 'title' => $type === 'success' ? 'Success' : 'Error', 'description' => $description]]);
    }

    private function application(Request $request): Application
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        abort_unless($resource instanceof Application, 404);

        return $resource;
    }
}
