<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Enums\NodeWorkloadAction;
use App\Enums\NodeWorkloadState;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Http\Controllers\Web\Resource\Sections\Concerns\AnswersWithMessage;
use App\Models\NodeWorkload;
use App\Support\ClusterPreviews;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Illuminate\Validation\ValidationException;
use RuntimeException;

/**
 * The Previews page of a Git cluster application (Livewire Project\ClusterApplication\Previews):
 * components/resource/sections/ClusterPreviews.svelte.
 */
class ClusterPreviewsSection extends Controller implements ResourceSection, SectionRoutes
{
    use AnswersWithMessage;

    public const POLL_INTERVAL_MS = 10000;

    /** How long a user can deploy from a loaded pull request list. */
    private const PULL_REQUESTS_TTL_SECONDS = 3600;

    public static function routeNames(): array
    {
        return ['project.cluster-application.previews'];
    }

    public static function component(): string
    {
        return 'ClusterPreviews';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var NodeWorkload $resource */
        abort_unless($resource->canHavePreviews(), 404);
        $parameters = $request->route()->parameters();
        $url = fn (string $action): string => route("project.cluster-application.previews.{$action}", $parameters, absolute: false);

        return [
            'pollInterval' => self::POLL_INTERVAL_MS,
            'name' => $resource->name,
            'canUpdate' => Gate::allows('update', $resource),
            'canDeploy' => Gate::allows('deploy', $resource),
            'pullRequestHost' => ClusterPreviews::pullRequestHost($resource),
            'settings' => ClusterPreviews::settings($resource),
            'previews' => array_map(function (array $card) use ($parameters): array {
                $previewParameters = [...$parameters, 'workload_uuid' => $card['uuid']];
                $page = fn (string $name, array $extra = []): string => route("project.cluster-application.{$name}", [...$previewParameters, ...$extra], absolute: false);

                return [
                    'uuid' => $card['uuid'],
                    'number' => $card['number'],
                    'status' => $card['removing'] ? 'Deleting' : $card['status'],
                    'statusType' => $card['removing'] ? 'warning' : $card['statusType'],
                    'removing' => $card['removing'],
                    'fromFork' => $card['fromFork'],
                    'isStopped' => $card['state'] !== NodeWorkloadState::RUNNING,
                    'containerPresent' => $card['containerPresent'],
                    'domains' => $card['domains'],
                    'previewUrl' => $card['firstDomain'],
                    'pullRequestUrl' => $card['url'],
                    'url' => $page('show'),
                    'deploymentLogsUrl' => $card['latestBuildUuid'] !== null ? $page('build.show', ['build_uuid' => $card['latestBuildUuid']]) : $page('deployments'),
                    'runtimeLogsUrl' => $page('logs'),
                ];
            }, ClusterPreviews::cards($resource)),
            'urls' => [
                'settings' => $url('settings'),
                'template' => $url('template'),
                'deploy' => $url('deploy'),
                'pullRequests' => $url('pull-requests'),
                'deployPullRequest' => $url('pull-requests.deploy'),
                'redeploy' => $url('redeploy'),
                'stop' => $url('stop'),
                'start' => $url('start'),
                'delete' => $url('delete'),
                'domains' => $url('domains'),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        Route::prefix('/previews')->name("project.{$type}.previews.")->controller(self::class)->group(function () {
            Route::post('/settings', 'saveSettings')->name('settings');
            Route::post('/template', 'saveTemplate')->name('template');
            Route::post('/deploy', 'deploy')->name('deploy');
            Route::post('/pull-requests', 'loadPullRequests')->name('pull-requests');
            Route::post('/pull-requests/deploy', 'deployPullRequest')->name('pull-requests.deploy');
            Route::post('/redeploy', 'redeploy')->name('redeploy');
            Route::post('/stop', 'stop')->name('stop');
            Route::post('/start', 'start')->name('start');
            Route::post('/delete', 'delete')->name('delete');
            Route::post('/domains', 'saveDomains')->name('domains');
        });
    }

    /** Previews::savePreviewSettings() and togglePreviewDeployments(). Only the sent settings change. */
    public function saveSettings(Request $request): JsonResponse
    {
        $workload = $this->workload($request, 'update');
        $input = $request->validate([
            'isPreviewDeploymentsEnabled' => 'sometimes|boolean',
            'isPrDeploymentsPublicEnabled' => 'sometimes|boolean',
            'previewUsesProductionValues' => 'sometimes|boolean',
        ]);
        $columns = [
            'isPreviewDeploymentsEnabled' => 'preview_deployments_enabled',
            'isPrDeploymentsPublicEnabled' => 'fork_preview_deployments_enabled',
            'previewUsesProductionValues' => 'preview_uses_production_values',
        ];

        return $this->answer(function () use ($workload, $input, $columns, $request): string {
            $workload->update(collect($input)->mapWithKeys(fn (mixed $value, string $field): array => [$columns[$field] => $request->boolean($field)])->all());

            return ClusterPreviews::SETTINGS_SAVED;
        });
    }

    /** Previews::saveUrlTemplate() and resetUrlTemplate(). */
    public function saveTemplate(Request $request): JsonResponse
    {
        $workload = $this->workload($request, 'update');
        $template = $request->boolean('reset') ? NodeWorkload::DEFAULT_PREVIEW_URL_TEMPLATE : $this->typedText($request, 'previewUrlTemplate');

        return $this->answer(function () use ($workload, $template): string {
            try {
                ClusterPreviews::saveUrlTemplate($workload, $template);
            } catch (ValidationException $exception) {
                // The Livewire page shows this message as a toast, not under the field.
                throw new RuntimeException($exception->getMessage());
            }

            return ClusterPreviews::TEMPLATE_SAVED;
        });
    }

    /** Previews::deployPullRequest(). */
    public function deploy(Request $request): JsonResponse
    {
        $workload = $this->workload($request, 'update');
        $number = (int) $request->validate(['pullRequestNumber' => ['required', 'integer', 'min:1', 'max:2147483647']])['pullRequestNumber'];

        return $this->answerDeploy($workload, $number, null, $request);
    }

    /** Previews::loadPullRequests(). The list also stays in the cache, because a deploy takes the link of the pull request from there. */
    public function loadPullRequests(Request $request): JsonResponse
    {
        $workload = $this->workload($request, 'update');
        $loaded = null;
        $response = $this->answer(function () use ($workload, &$loaded): null {
            $loaded = ClusterPreviews::openPullRequests($workload);

            return null;
        });
        if ($loaded === null) {
            return $response;
        }
        Cache::put(self::pullRequestsKey($workload, $request), $loaded['pullRequests'], self::PULL_REQUESTS_TTL_SECONDS);

        return SectionResponse::toasts([], $loaded);
    }

    /** Previews::deployLoadedPullRequest(). */
    public function deployPullRequest(Request $request): JsonResponse
    {
        $workload = $this->workload($request, 'update');
        $number = (int) $request->validate(['number' => 'required|integer'])['number'];
        $pullRequest = collect(Cache::get(self::pullRequestsKey($workload, $request), []))->firstWhere('number', $number);
        if ($pullRequest === null) {
            return SectionResponse::error("Pull request #{$number} is not in the loaded list. Load the pull requests again.");
        }

        return $this->answerDeploy($workload, $number, $pullRequest['html_url'], $request);
    }

    /** Previews::redeploy(). */
    public function redeploy(Request $request): JsonResponse
    {
        $workload = $this->workload($request, 'deploy');
        $preview = $this->preview($workload, $request, 'deploy');

        return $this->answer(fn (): string => ClusterPreviews::redeploy($workload, $preview, $request->user()));
    }

    /** Previews::stop(). */
    public function stop(Request $request): JsonResponse
    {
        return $this->queueLifecycle($request, NodeWorkloadAction::STOP);
    }

    /** Previews::start(). */
    public function start(Request $request): JsonResponse
    {
        return $this->queueLifecycle($request, NodeWorkloadAction::START);
    }

    /** Previews::delete(). */
    public function delete(Request $request): JsonResponse
    {
        $preview = $this->preview($this->workload($request, 'delete'), $request, 'delete');

        return $this->answer(fn (): string => ClusterPreviews::delete($preview, $request->user()));
    }

    /** Previews::saveDomains(). */
    public function saveDomains(Request $request): JsonResponse
    {
        $workload = $this->workload($request, 'update');
        $preview = $this->preview($workload, $request, 'update');
        $domains = $this->typedText($request, 'domains');
        try {
            $saved = ClusterPreviews::saveDomains($workload, $preview, $domains, $request->user());
        } catch (ValidationException $exception) {
            throw ValidationException::withMessages(['domains' => collect($exception->errors())->flatten()->first()]);
        }

        return SectionResponse::toasts([['success', 'Success', ClusterPreviews::DOMAINS_SAVED]], ['saved' => true, 'values' => ['domains' => $saved]]);
    }

    private function answerDeploy(NodeWorkload $workload, int $number, ?string $url, Request $request): JsonResponse
    {
        $domainError = null;
        $response = $this->answer(function () use ($workload, $number, $url, $request, &$domainError): string {
            ['message' => $message, 'domainError' => $domainError] = ClusterPreviews::deploy($workload, $number, $url, $request->user());

            return $message;
        });

        return $response->setData([...$response->getData(true), 'domainError' => $domainError]);
    }

    private function queueLifecycle(Request $request, NodeWorkloadAction $action): JsonResponse
    {
        $preview = $this->preview($this->workload($request, 'deploy'), $request, 'deploy');
        $message = '';
        $response = $this->answer(function () use ($preview, $action, $request, &$message): null {
            $message = ClusterPreviews::queueLifecycle($preview, $action, $request->user());

            return null;
        });

        return $message === '' ? $response : SectionResponse::toasts([['info', 'Info', $message]]);
    }

    private function preview(NodeWorkload $workload, Request $request, string $ability): NodeWorkload
    {
        return ClusterPreviews::preview($workload, $request->validate(['uuid' => 'required|string'])['uuid'], $ability, $request->user());
    }

    private function workload(Request $request, string $ability): NodeWorkload
    {
        $workload = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize($ability, $workload);
        abort_unless($workload->canHavePreviews(), 404);

        return $workload;
    }

    private static function pullRequestsKey(NodeWorkload $workload, Request $request): string
    {
        return "cluster-preview-pull-requests:{$request->user()->id}:{$workload->id}";
    }
}
