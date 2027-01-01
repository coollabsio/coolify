<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\Sections\ClusterStack\RunsClusterStackActions;
use App\Models\NodeStack;
use App\Support\ClusterStackData;
use App\Support\ClusterStackSettings;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Symfony\Component\HttpKernel\Exception\HttpExceptionInterface;
use Throwable;

/**
 * The Persistent Storage page of a cluster stack (livewire/project/cluster-stack/partials/storages.blade.php):
 * components/resource/sections/ClusterStackStorages.svelte.
 */
class ClusterStackStoragesSection extends Controller implements ResourceSection, SectionRoutes
{
    use RunsClusterStackActions;

    public static function routeNames(): array
    {
        return ['project.cluster-stack.storages'];
    }

    public static function component(): string
    {
        return 'ClusterStackStorages';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var NodeStack $resource */
        $workloads = ClusterStackData::workloads($resource);

        return [
            'pollInterval' => 10000,
            'canUpdate' => Gate::allows('update', $resource),
            'hasGitSource' => $resource->hasGitSource(),
            'services' => collect(ClusterStackData::services($resource, $workloads))
                ->map(fn (array $service, int $index): array => [
                    ...Arr::only($service, ['uuid', 'title', 'storageHref']),
                    'mounts' => ClusterStackData::mounts($workloads[$index]),
                ])
                ->all(),
            'volumes' => ClusterStackData::volumes($resource),
            'urls' => ['deleteVolume' => route('project.cluster-stack.storages.delete-volume', $request->route()->parameters(), absolute: false)],
        ];
    }

    public static function routes(string $type): void
    {
        Route::post('/storages/delete-volume', [self::class, 'deleteVolume'])->name("project.{$type}.storages.delete-volume");
    }

    /**
     * For lib/confirmation.ts submitConfirmation(). The dialog asks for the volume name, not for a password.
     */
    public function deleteVolume(Request $request): JsonResponse
    {
        /** @var NodeStack $stack */
        $stack = ConfigurationResource::fromRequest($request)->resource;
        $volumeUuid = $request->validate(['volume' => ['required', 'string']])['volume'];
        try {
            $toast = ['success', 'Success', ClusterStackSettings::deleteVolume($stack, $volumeUuid, $request->user())];
        } catch (AuthorizationException|HttpExceptionInterface $exception) {
            throw $exception;
        } catch (Throwable $exception) {
            $toast = ['error', 'Error', $this->handledErrorMessage($exception)];
        }

        return response()->json(['toast' => array_combine(['type', 'title', 'description'], $toast)]);
    }
}
