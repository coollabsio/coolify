<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Shared\SaveResourceMaintenancePage;
use App\Actions\Shared\ToggleResourceMaintenance;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\Server;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Illuminate\Validation\ValidationException;

/**
 * The Maintenance section (Livewire Project\Shared\Maintenance) of applications and services:
 * components/resource/sections/Maintenance.svelte.
 */
class MaintenanceSection extends Controller implements ResourceSection, SectionRoutes
{
    public static function routeNames(): array
    {
        return ['project.application.maintenance', 'project.service.maintenance'];
    }

    public static function component(): string
    {
        return 'Maintenance';
    }

    public static function props(Model $resource, Request $request): array
    {
        $type = str($request->route()->getName())->after('project.')->before('.')->value();
        $parameters = $request->route()->parameters();

        return [
            'canUpdate' => Gate::allows('update', $resource),
            'isSupported' => ToggleResourceMaintenance::isSupported($resource),
            'isMaintenanceEnabled' => (bool) $resource->is_maintenance_enabled,
            'maintenancePage' => $resource->maintenance_page,
            'maxKb' => Server::PROXY_ERROR_PAGE_MAX_BYTES / 1024,
            'urls' => [
                'toggle' => route("project.{$type}.maintenance.toggle", $parameters, absolute: false),
                'save' => route("project.{$type}.maintenance.save", $parameters, absolute: false),
                'reset' => route("project.{$type}.maintenance.reset", $parameters, absolute: false),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        if ($type === 'database') {
            return;
        }
        Route::post('/maintenance/toggle', [self::class, 'toggle'])->name("project.{$type}.maintenance.toggle");
        Route::post('/maintenance', [self::class, 'save'])->name("project.{$type}.maintenance.save");
        Route::post('/maintenance/reset', [self::class, 'reset'])->name("project.{$type}.maintenance.reset");
    }

    /**
     * Livewire Maintenance::toggleMaintenance().
     */
    public function toggle(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);

        try {
            $enabled = ToggleResourceMaintenance::run($resource);
        } catch (\Throwable $e) {
            return SectionResponse::error($e->getMessage());
        }

        return SectionResponse::success($enabled ? 'Maintenance mode enabled.' : 'Maintenance mode disabled.');
    }

    /**
     * Livewire Maintenance::submit(). Like handleError(), a validation error is an error toast.
     */
    public function save(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);
        $validator = validator(['maintenancePage' => $request->input('maintenancePage')], SaveResourceMaintenancePage::validationRules());
        if ($validator->fails()) {
            // handleError(): the message as an error toast; Livewire also shows the error under the field.
            return SectionResponse::toasts([['error', 'Error', e((new ValidationException($validator))->getMessage())]], [
                'fieldErrors' => ['maintenancePage' => $validator->errors()->first('maintenancePage')],
            ]);
        }

        try {
            SaveResourceMaintenancePage::run($resource, $request->input('maintenancePage'));
        } catch (\Throwable $e) {
            return SectionResponse::error($e->getMessage());
        }

        return SectionResponse::success('Maintenance page saved.');
    }

    /**
     * Livewire Maintenance::resetMaintenancePage().
     */
    public function reset(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);

        try {
            SaveResourceMaintenancePage::run($resource, null);
        } catch (\Throwable $e) {
            return SectionResponse::error($e->getMessage());
        }

        return SectionResponse::success('Default maintenance page restored.');
    }
}
