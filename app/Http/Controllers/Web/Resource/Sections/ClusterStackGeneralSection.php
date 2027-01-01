<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Node\FailOverNode;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\Sections\ClusterStack\RunsClusterStackActions;
use App\Models\NodeStack;
use App\Models\User;
use App\Support\ClusterGitOptions;
use App\Support\ClusterStackData;
use App\Support\ClusterStackSettings;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;

/**
 * The General page of a cluster stack (livewire/project/cluster-stack/partials/general.blade.php):
 * components/resource/sections/ClusterStackGeneral.svelte.
 */
class ClusterStackGeneralSection extends Controller implements ResourceSection, SectionRoutes
{
    use RunsClusterStackActions;

    public static function routeNames(): array
    {
        return ['project.cluster-stack.show'];
    }

    public static function component(): string
    {
        return 'ClusterStackGeneral';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var NodeStack $resource */
        $canUpdate = Gate::allows('update', $resource);
        $url = fn (string $action): string => route("project.cluster-stack.general.{$action}", $request->route()->parameters(), absolute: false);

        return [
            'pollInterval' => 10000,
            'canUpdate' => $canUpdate,
            'canDeploy' => Gate::allows('deploy', $resource),
            'name' => $resource->name,
            // The Compose file can hold secrets, like a v4 service: only users who may change the stack see it.
            'composeRaw' => $canUpdate ? (string) $resource->compose_raw : null,
            'git' => ! $resource->hasGitSource() ? null : [
                'repository' => $resource->git_repository,
                'branch' => $resource->git_branch,
                'path' => '/'.ltrim(trim((string) $resource->base_directory, '/').($resource->compose_location ?? ''), '/'),
                'commit' => filled($resource->commit_sha) ? $resource->commit_sha : null,
                'options' => ClusterGitOptions::form($resource),
            ],
            'composeChanges' => self::composeChanges($resource),
            // Null hides the setting.
            'isFailoverEnabled' => FailOverNode::ENABLED ? $resource->is_failover_enabled !== false : null,
            'services' => array_map(fn (array $service): array => [
                ...Arr::only($service, ['uuid', 'service', 'title', 'isDatabase', 'image', 'build', 'placementLabels', 'running', 'statusType', 'waitsFor', 'href', 'domainsHref', 'backupsHref']),
                'status' => ucfirst($service['status']),
                'hasDomains' => $service['domains'] !== [] || ! $service['isDatabase'],
            ], ClusterStackData::services($resource, ClusterStackData::workloads($resource))),
            'urls' => [
                'name' => $url('name'),
                'compose' => $url('compose'),
                'gitOptions' => $url('git-options'),
                'failover' => $url('failover'),
                'restartService' => $url('restart-service'),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        Route::post('/general/name', [self::class, 'saveName'])->name("project.{$type}.general.name");
        Route::post('/general/compose', [self::class, 'saveCompose'])->name("project.{$type}.general.compose");
        Route::post('/general/git-options', [self::class, 'saveGitOptions'])->name("project.{$type}.general.git-options");
        Route::post('/general/failover', [self::class, 'saveFailover'])->name("project.{$type}.general.failover");
        Route::post('/general/restart-service', [self::class, 'restartService'])->name("project.{$type}.general.restart-service");
    }

    public function saveName(Request $request): JsonResponse
    {
        return $this->runOnStack($request, fn (NodeStack $stack, User $user): ?string => ClusterStackSettings::saveName($stack, $this->text($request, 'name'), $user));
    }

    public function saveCompose(Request $request): JsonResponse
    {
        return $this->runOnStack(
            $request,
            fn (NodeStack $stack, User $user): string => ClusterStackSettings::saveCompose($stack, $this->text($request, 'composeRaw'), $user),
            fn (NodeStack $stack): array => ['composeRaw' => (string) $stack->compose_raw],
        );
    }

    public function saveGitOptions(Request $request): JsonResponse
    {
        $options = ClusterGitOptions::fromRequest($request);

        return $this->runOnStack(
            $request,
            fn (NodeStack $stack, User $user): string => ClusterStackSettings::saveGitOptions($stack, $options, $user),
            errorsAsToast: true,
        );
    }

    public function saveFailover(Request $request): JsonResponse
    {
        $enabled = (bool) $request->validate(['isFailoverEnabled' => ['required', 'boolean']])['isFailoverEnabled'];

        return $this->runOnStack($request, fn (NodeStack $stack, User $user): string => ClusterStackSettings::saveFailover($stack, $enabled, $user), errorsAsToast: true);
    }

    public function restartService(Request $request): JsonResponse
    {
        $workloadUuid = $request->validate(['service' => ['required', 'string']])['service'];

        return $this->runOnStack($request, fn (NodeStack $stack, User $user): string => ClusterStackSettings::restartService($stack, $workloadUuid, $user));
    }

    /**
     * @return array{commit: ?string, summary: string, keptVolumes: string}|null
     */
    private static function composeChanges(NodeStack $stack): ?array
    {
        $changes = ClusterStackData::composeChanges($stack);

        return $changes === null ? null : [
            'commit' => $changes['commit_sha'] === '' ? null : substr($changes['commit_sha'], 0, 7),
            'summary' => collect($changes['parts'])->map(fn (array $part): string => $part['label'].' '.implode(', ', $part['services']))->implode('; '),
            'keptVolumes' => implode(', ', $changes['kept_volumes']),
        ];
    }
}
