<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Application\SaveApplicationSwarmSettings;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\Application;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Illuminate\Validation\ValidationException;

/**
 * The Swarm section (Livewire Project\Application\Swarm) of applications on a Swarm server:
 * components/resource/sections/Swarm.svelte.
 */
class SwarmSection extends Controller implements ResourceSection, SectionRoutes
{
    public static function routeNames(): array
    {
        return ['project.application.swarm'];
    }

    public static function component(): string
    {
        return 'Swarm';
    }

    public static function props(Model $resource, Request $request): array
    {
        return [
            'canUpdate' => Gate::allows('update', $resource),
            'deprecation' => (string) config('deprecations.swarm'),
            'form' => SaveApplicationSwarmSettings::fields($resource),
            'url' => route('project.application.swarm.save', $request->route()->parameters(), absolute: false),
        ];
    }

    public static function routes(string $type): void
    {
        if ($type !== 'application') {
            return;
        }
        Route::post('/swarm', [self::class, 'save'])->name('project.application.swarm.save');
    }

    /**
     * Livewire Swarm::submit() and instantSave() (the same code). Like handleError(), a validation error is an
     * error toast.
     */
    public function save(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        abort_unless($resource instanceof Application && $resource->destination?->server?->isSwarm(), 404);
        $this->authorize('update', $resource);

        $validator = validator($request->only(array_keys(SaveApplicationSwarmSettings::RULES)), [
            ...SaveApplicationSwarmSettings::RULES,
            // The Livewire properties are typed.
            'swarmReplicas' => ['required', 'integer'],
            'swarmPlacementConstraints' => ['nullable', 'string'],
            'isSwarmOnlyWorkerNodes' => ['required', 'boolean'],
        ]);
        if ($validator->fails()) {
            return SectionResponse::error(e((new ValidationException($validator))->getMessage()));
        }

        try {
            SaveApplicationSwarmSettings::run(
                $resource,
                $request->integer('swarmReplicas'),
                $request->input('swarmPlacementConstraints') ?: null,
                $request->boolean('isSwarmOnlyWorkerNodes'),
            );
        } catch (\Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }

        return SectionResponse::success('Swarm settings updated.');
    }
}
