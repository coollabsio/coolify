<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Node\DispatchWorkloadDeployment;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\Sections\Concerns\AnswersWithMessage;
use App\Models\NodeWorkload;
use App\Support\ClusterFileMounts;
use App\Support\ClusterStorage;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;

/**
 * The Persistent Storage page of a cluster application or cluster database (cluster-application/partials/
 * storage.blade.php and Livewire Project\ClusterApplication\FileMounts): components/resource/sections/ClusterStorage.svelte.
 */
class ClusterStorageSection extends Controller implements ResourceSection, SectionRoutes
{
    use AnswersWithMessage;

    public static function routeNames(): array
    {
        return ['project.cluster-application.storage'];
    }

    public static function component(): string
    {
        return 'ClusterStorage';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var NodeWorkload $resource */
        $data = ClusterStorage::data($resource);
        $parameters = $request->route()->parameters();
        $url = fn (string $action): string => route("project.cluster-application.storage.{$action}", $parameters, absolute: false);

        return [
            ...$data,
            'retainedCopies' => array_map(fn (array $copy): array => [
                ...$copy,
                'deleteAfter' => $copy['deleteAfter'] === null ? null : [
                    'title' => $copy['deleteAfter']->toIso8601String(),
                    'text' => $copy['deleteAfter']->diffForHumans(),
                ],
            ], $data['retainedCopies']),
            'canUpdate' => Gate::allows('update', $resource),
            'isStackService' => $resource->node_stack_id !== null,
            'files' => [
                ...ClusterFileMounts::state($resource),
                'capability' => DispatchWorkloadDeployment::FILES_CAPABILITY,
                'writesCompose' => ClusterFileMounts::writesCompose($resource),
                'rows' => collect(ClusterFileMounts::rows($resource))->map(fn (array $row, string $key): array => ['key' => $key, ...$row])->values()->all(),
            ],
            'urls' => [
                'addVolume' => $url('volume.add'),
                'removeVolume' => $url('volume.remove'),
                'deleteVolumeData' => $url('volume.delete-data'),
                'deleteVolumeCopy' => $url('volume.delete-copy'),
                'addFile' => $url('file.add'),
                'saveFile' => $url('file.save'),
                'removeFile' => $url('file.remove'),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        $name = "project.{$type}.storage";
        Route::post('/storage/volume/add', [self::class, 'addVolume'])->name("{$name}.volume.add");
        Route::post('/storage/volume/remove', [self::class, 'removeVolume'])->name("{$name}.volume.remove");
        Route::post('/storage/volume/delete-data', [self::class, 'deleteVolumeData'])->name("{$name}.volume.delete-data");
        Route::post('/storage/volume/delete-copy', [self::class, 'deleteVolumeCopy'])->name("{$name}.volume.delete-copy");
        Route::post('/storage/file/add', [self::class, 'addFile'])->name("{$name}.file.add");
        Route::post('/storage/file/save', [self::class, 'saveFile'])->name("{$name}.file.save");
        Route::post('/storage/file/remove', [self::class, 'removeFile'])->name("{$name}.file.remove");
    }

    /** Show::addVolume(). */
    public function addVolume(Request $request): JsonResponse
    {
        $workload = $this->workload($request, 'update');
        $input = $request->validate(['newVolumeName' => 'nullable|string', 'newVolumeMountPath' => 'nullable|string']);

        return $this->answer(fn (): string => ClusterStorage::addVolume($workload, $input['newVolumeName'] ?? null, $input['newVolumeMountPath'] ?? null, $request->user()));
    }

    /** Show::removeVolume(). */
    public function removeVolume(Request $request): JsonResponse
    {
        $workload = $this->workload($request, 'update');
        $uuid = $request->validate(['uuid' => 'required|string'])['uuid'];

        return $this->answer(fn (): string => ClusterStorage::removeVolume($workload, $uuid, $request->user()));
    }

    /** Show::deleteVolumeData(). */
    public function deleteVolumeData(Request $request): JsonResponse
    {
        $workload = $this->workload($request, 'delete');
        $uuid = $request->validate(['uuid' => 'required|string'])['uuid'];

        return $this->answer(fn (): string => ClusterStorage::deleteVolumeData($workload, $uuid));
    }

    /** Show::deleteVolumeCopy(). */
    public function deleteVolumeCopy(Request $request): JsonResponse
    {
        $workload = $this->workload($request, 'delete');
        $uuid = $request->validate(['uuid' => 'required|string'])['uuid'];

        return $this->answer(fn (): string => ClusterStorage::deleteVolumeCopy($workload, $uuid));
    }

    /** FileMounts::addFileMount(). */
    public function addFile(Request $request): JsonResponse
    {
        $workload = $this->workload($request, 'update', 'viewSensitive');
        $input = $this->fileInput($request);

        return $this->answer(fn (): string => ClusterFileMounts::add($workload, $input['path'], $input['content'], $input['mode'], $request->user()));
    }

    /** FileMounts::saveFileMount(). */
    public function saveFile(Request $request): JsonResponse
    {
        $workload = $this->workload($request, 'update', 'viewSensitive');
        $key = $request->validate(['key' => 'required|string'])['key'];
        $input = $this->fileInput($request);

        return $this->answer(fn (): ?string => ClusterFileMounts::save($workload, $key, $input['path'], $input['content'], $input['mode'], $request->user()));
    }

    /** FileMounts::removeFileMount(). */
    public function removeFile(Request $request): JsonResponse
    {
        $workload = $this->workload($request, 'update');
        $key = $request->validate(['key' => 'required|string'])['key'];

        return $this->answer(fn (): string => ClusterFileMounts::remove($workload, $key, $request->user()));
    }

    /** @return array{path: string, content: string, mode: string} */
    private function fileInput(Request $request): array
    {
        return [
            'path' => $this->typedText($request, 'path'),
            'content' => $this->typedText($request, 'content'),
            'mode' => $this->typedText($request, 'mode'),
        ];
    }

    private function workload(Request $request, string ...$abilities): NodeWorkload
    {
        $workload = ConfigurationResource::fromRequest($request)->resource;
        foreach ($abilities as $ability) {
            $this->authorize($ability, $workload);
        }

        return $workload;
    }
}
