<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Http\Controllers\Web\Resource\FileBrowserController;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;

/**
 * Files of a cluster application or cluster database (Livewire Project\Shared\FileBrowser):
 * components/resource/sections/ClusterFiles.svelte. The endpoints are those of FileBrowserController.
 */
class ClusterFilesSection implements ResourceSection, SectionRoutes
{
    public static function routeNames(): array
    {
        return ['project.cluster-application.files'];
    }

    public static function component(): string
    {
        return 'ClusterFiles';
    }

    /**
     * FileBrowser::mount() refuses the page itself, so the props do too.
     */
    public static function props(Model $resource, Request $request): array
    {
        abort_unless(nodesEnabled(), 404);
        Gate::authorize('canAccessTerminal');
        Gate::authorize('update', $resource);

        return ['files' => FileBrowserController::filesProp($resource, 'cluster-application', $request->route()->parameters())];
    }

    public static function routes(string $type): void
    {
        FileBrowserController::routes('cluster-application');
    }
}
