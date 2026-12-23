<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Application\GetRollbackImages;
use App\Actions\Application\QueueApplicationRollback;
use App\Actions\Application\UpdateApplicationImageRetention;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\Application;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;

/**
 * The Rollback section of applications (Livewire Project\Application\Rollback): components/resource/sections/Rollback.svelte.
 * The images load after the page renders (x-init="$wire.loadImages"), because listing them runs `docker images` on the server.
 */
class RollbackSection extends Controller implements ResourceSection, SectionRoutes
{
    public static function routeNames(): array
    {
        return ['project.application.rollback'];
    }

    public static function component(): string
    {
        return 'Rollback';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var Application $resource */
        $parameters = $request->route()->parameters();

        return [
            'canView' => Gate::allows('view', $resource),
            'canUpdate' => Gate::allows('update', $resource),
            'canDeploy' => Gate::allows('deploy', $resource),
            'dockerImagesToKeep' => $resource->settings->docker_images_to_keep ?? 2,
            'serverRetentionDisabled' => (bool) ($resource->destination->server->settings->disable_application_image_retention ?? false),
            'urls' => [
                'images' => route('project.application.rollback.images', $parameters, absolute: false),
                'settings' => route('project.application.rollback.settings', $parameters, absolute: false),
                'rollback' => route('project.application.rollback.deploy', $parameters, absolute: false),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        if ($type !== 'application') {
            return;
        }
        Route::post('/rollback/images', [self::class, 'images'])->name('project.application.rollback.images');
        Route::post('/rollback/settings', [self::class, 'settings'])->name('project.application.rollback.settings');
        Route::post('/rollback/deploy', [self::class, 'rollback'])->name('project.application.rollback.deploy');
    }

    /**
     * Rollback::loadImages(): the images with the flags of rollback.blade.php.
     */
    public function images(Request $request): JsonResponse
    {
        $application = $this->application($request);
        $this->authorize('view', $application);
        $request->validate(['showToast' => ['boolean']]);

        try {
            ['images' => $images] = GetRollbackImages::run($application);
        } catch (\Throwable $e) {
            return SectionResponse::toasts([['error', 'Error', e($e->getMessage())]], ['images' => []]);
        }

        $rows = collect($images)->map(function (array $image): array {
            $tag = (string) data_get($image, 'tag');
            $date = data_get($image, 'created_at');

            return [
                'tag' => $tag,
                'date' => $date,
                'ago' => Carbon::parse($date)->diffForHumans(),
                'isCurrent' => (bool) data_get($image, 'is_current'),
                'isRollbackable' => preg_match('/^[0-9a-f]{7,128}$/i', $tag) === 1 || preg_match('/^pr-\d+$/', $tag) === 1,
                'isRegistry' => data_get($image, 'source') === 'registry',
            ];
        })->values()->all();

        return SectionResponse::toasts($request->boolean('showToast') ? [['success', 'Success', 'Images loaded.']] : [], ['images' => $rows]);
    }

    /**
     * Rollback::saveSettings().
     */
    public function settings(Request $request): JsonResponse
    {
        $application = $this->application($request);
        $this->authorize('update', $application);
        $request->validate(['dockerImagesToKeep' => ['required', 'integer', 'min:0', 'max:100']]);

        UpdateApplicationImageRetention::run($application, $request->integer('dockerImagesToKeep'));

        return SectionResponse::toasts([['success', 'Success', 'Settings saved.']], ['saved' => true]);
    }

    /**
     * Rollback::rollbackImage(): answers the URL of the deployment page.
     */
    public function rollback(Request $request): JsonResponse
    {
        $application = $this->application($request);
        $this->authorize('deploy', $application);
        $request->validate(['commit' => ['required', 'string']]);

        try {
            $result = QueueApplicationRollback::run($application, (string) $request->input('commit'));
        } catch (\Exception $e) {
            // validateGitRef(): an invalid tag.
            return SectionResponse::error(e($e->getMessage()));
        }
        if ($result['status'] === 'rejected') {
            return SectionResponse::toasts([['error', 'Rollback did not start.', 'The commit is not a rollback image or a successful deployment of this application.']]);
        }
        if ($result['status'] === 'queue_full') {
            return SectionResponse::toasts([['error', 'Deployment queue full', e($result['message'] ?? '')]]);
        }

        return response()->json([
            'redirect' => route('project.application.deployment.show', [
                ...$request->route()->parameters(),
                'deployment_uuid' => $result['deployment_uuid'],
            ], absolute: false),
        ]);
    }

    private function application(Request $request): Application
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        abort_unless($resource instanceof Application, 404);

        return $resource;
    }
}
