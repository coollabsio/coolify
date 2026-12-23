<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Shared\SaveResourceLimits;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;

/**
 * The Resource limits section (Livewire Project\Shared\ResourceLimits) of applications and databases:
 * components/resource/sections/ResourceLimits.svelte.
 */
class ResourceLimitsSection extends Controller implements ResourceSection, SectionRoutes
{
    public static function routeNames(): array
    {
        return ['project.application.resource-limits', 'project.database.resource-limits'];
    }

    public static function component(): string
    {
        return 'ResourceLimits';
    }

    public static function props(Model $resource, Request $request): array
    {
        $type = str($request->route()->getName())->after('project.')->before('.')->value();

        return [
            'canUpdate' => Gate::allows('update', $resource),
            'form' => SaveResourceLimits::fields($resource),
            'url' => route("project.{$type}.resource-limits.save", $request->route()->parameters(), absolute: false),
        ];
    }

    public static function routes(string $type): void
    {
        if ($type === 'service') {
            return;
        }
        Route::post('/resource-limits', [self::class, 'save'])->name("project.{$type}.resource-limits.save");
    }

    /**
     * Livewire ResourceLimits::submit(): empty fields get their defaults, and each validation error is an error toast.
     */
    public function save(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);

        $fields = SaveResourceLimits::withDefaults([
            ...array_fill_keys(array_keys(SaveResourceLimits::RULES), null),
            ...$request->only(array_keys(SaveResourceLimits::RULES)),
        ]);
        $validator = validator($fields, SaveResourceLimits::RULES, SaveResourceLimits::MESSAGES, SaveResourceLimits::ATTRIBUTES);
        if ($validator->fails()) {
            return SectionResponse::toasts(array_map(fn (string $message): array => ['error', 'Error', e($message)], $validator->errors()->all()), ['form' => $fields]);
        }

        try {
            SaveResourceLimits::run($resource, $fields);
        } catch (\Throwable $e) {
            return SectionResponse::error($e->getMessage());
        }

        return SectionResponse::success('Resource limits updated.');
    }
}
