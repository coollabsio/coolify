<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Database\FlushDatabase;
use App\Actions\Shared\DeleteResource;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Server\Concerns\ToastsHandledErrors;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneRedis;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;

/**
 * The Danger zone section (Livewire Project\Shared\Danger) of applications, databases, and services:
 * components/resource/sections/Danger.svelte. Delete (all types) and flush (Redis, KeyDB, Dragonfly), both through
 * ModalConfirmation (lib/confirmation.ts submitConfirmation()).
 */
class DangerSection extends Controller implements ResourceSection, SectionRoutes
{
    use ToastsHandledErrors;

    public static function routeNames(): array
    {
        return ['project.application.danger', 'project.database.danger', 'project.service.danger'];
    }

    public static function component(): string
    {
        return 'Danger';
    }

    public static function props(Model $resource, Request $request): array
    {
        $parameters = $request->route()->parameters();
        $type = str($request->route()->getName())->after('project.')->before('.')->value();
        $kind = $resource->type();

        return [
            // The $resourceLabel of danger.blade.php.
            'label' => match ($kind) {
                'application' => 'application',
                'service' => 'service',
                default => 'resource',
            },
            // Livewire Danger::mount() $resourceName.
            'name' => $resource->name ?? match (true) {
                $kind === 'application' => 'Application',
                $kind === 'service' => 'Service',
                default => 'Database',
            },
            'serverUnreachable' => ! data_get($resource, 'destination.server')?->isFunctional(),
            'flushable' => in_array($kind, ['standalone-redis', 'standalone-keydb', 'standalone-dragonfly'], true),
            'canManage' => Gate::allows('manage', $resource),
            'canDelete' => Gate::allows('delete', $resource),
            // Danger::render() $checkboxes; checked = the initial value of the Livewire property.
            'checkboxes' => [
                ['id' => 'delete_volumes', 'label' => __('resource.delete_volumes'), 'checked' => true],
                ['id' => 'delete_connected_networks', 'label' => __('resource.delete_connected_networks'), 'checked' => true],
                ['id' => 'delete_configurations', 'label' => __('resource.delete_configurations'), 'checked' => true],
                ['id' => 'docker_cleanup', 'label' => __('resource.docker_cleanup'), 'checked' => true],
                ['id' => 'delete_backups', 'label' => __('resource.delete_backups'), 'checked' => false, 'defaultWarning' => __('resource.keep_backups')],
            ],
            'urls' => [
                'delete' => route("project.{$type}.danger.delete", $parameters, absolute: false),
                'flush' => route("project.{$type}.danger.flush", $parameters, absolute: false),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        Route::post('/danger/delete', [self::class, 'delete'])->name("project.{$type}.danger.delete");
        Route::post('/danger/flush', [self::class, 'flush'])->name("project.{$type}.danger.flush");
    }

    /**
     * Livewire Danger::delete(). modal-confirmation.blade.php sets the property of every checkbox to its state before
     * the call, so each option is whether its id is in `selectedActions`.
     */
    public function delete(Request $request): JsonResponse
    {
        $resolved = ConfigurationResource::fromRequest($request);
        $resource = $resolved->resource;
        $this->authorize('delete', $resource);
        $input = $request->validate([
            'selectedActions' => ['present', 'array'],
            'selectedActions.*' => ['string'],
        ]);
        ensurePasswordConfirmation($request->input('password'));

        if ($blocker = DeleteResource::blocker($resource)) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($blocker)]]);
        }

        $selected = $input['selectedActions'];
        $option = fn (string $id): bool => in_array($id, $selected, true);
        DeleteResource::run(
            $resource,
            $option('delete_volumes'),
            $option('delete_connected_networks'),
            $option('delete_configurations'),
            $option('docker_cleanup'),
            $option('delete_backups'),
        );

        return response()->json(['redirect' => route('project.resource.index', [
            'project_uuid' => $resolved->project->uuid,
            'environment_uuid' => $resolved->environment->uuid,
        ], absolute: false)]);
    }

    /**
     * Livewire Danger::flush().
     */
    public function flush(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        abort_unless($resource instanceof StandaloneRedis || $resource instanceof StandaloneKeydb || $resource instanceof StandaloneDragonfly, 404);
        $this->authorize('manage', $resource);
        ensurePasswordConfirmation($request->input('password'));

        try {
            FlushDatabase::run($resource);
        } catch (\Throwable $e) {
            // handleError(): an error toast; the dialog closes (Livewire flush() returns false).
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => $this->handledErrorMessage($e)]]);
        }
        auditLog('ui.database.flushed', [
            'team_id' => $resource->team()?->id,
            'database_uuid' => $resource->uuid,
            'database_name' => $resource->name,
        ]);

        return response()->json(['toast' => ['type' => 'success', 'title' => 'Success', 'description' => 'Database flushed.']]);
    }
}
