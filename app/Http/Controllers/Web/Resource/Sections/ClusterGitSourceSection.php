<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Enums\NodeGitSourceKind;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\NodeWorkload;
use App\Support\ClusterGitSource;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;

/**
 * The Git Source page of a Git cluster application (Livewire Project\ClusterApplication\GitSource):
 * components/resource/sections/ClusterGitSource.svelte. A preview and a stack service show the source of their parent.
 */
class ClusterGitSourceSection extends Controller implements ResourceSection, SectionRoutes
{
    public static function routeNames(): array
    {
        return ['project.cluster-application.git-source'];
    }

    public static function component(): string
    {
        return 'ClusterGitSource';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var NodeWorkload $resource */
        if (! $resource->canHavePreviews()) {
            return [
                'parent' => [
                    'isPreview' => $resource->isPreview(),
                    'repository' => $resource->git_repository,
                    'ref' => $resource->isPreview() && filled($resource->pull_request_ref) ? $resource->pull_request_ref : $resource->git_branch,
                ],
            ];
        }
        $sourceOptions = ClusterGitSource::sourceOptions($resource);

        return [
            'parent' => null,
            'canUpdate' => Gate::allows('update', $resource),
            'form' => ClusterGitSource::form($resource),
            'links' => ['repository' => $resource->gitBranchUrl(), 'commits' => $resource->gitCommitsUrl()],
            'kinds' => array_map(fn (NodeGitSourceKind $kind): array => [
                'value' => $kind->value,
                'label' => ucfirst($kind->label()),
                'description' => $kind->description(),
                'field' => ClusterGitSource::SOURCE_ID_FIELDS[$kind->value],
                'options' => $sourceOptions[$kind->value],
                'emptyText' => $kind === NodeGitSourceKind::DEPLOY_KEY ? 'No private key. Add one in Keys & Tokens.' : 'No connected '.$kind->label().'. Add one in Sources.',
            ], NodeGitSourceKind::cases()),
            'url' => route('project.cluster-application.git-source.save', $request->route()->parameters(), absolute: false),
        ];
    }

    public static function routes(string $type): void
    {
        Route::post('/git-source', [self::class, 'save'])->name("project.{$type}.git-source.save");
    }

    /**
     * Livewire GitSource::submit().
     */
    public function save(Request $request): JsonResponse
    {
        /** @var NodeWorkload $workload */
        $workload = ConfigurationResource::fromRequest($request)->resource;
        abort_unless($workload->buildsFromGit(), 404);
        $this->authorize('update', $workload);
        $form = $request->validate([
            'gitRepository' => 'nullable|string',
            'gitBranch' => 'nullable|string',
            'gitCommitSha' => 'nullable|string',
            'sourceKind' => 'required|string',
            ...array_fill_keys(array_values(ClusterGitSource::SOURCE_ID_FIELDS), 'nullable|integer'),
        ]);
        ClusterGitSource::save($workload, $form, $request->user());

        return SectionResponse::success(ClusterGitSource::SAVED_MESSAGE);
    }
}
