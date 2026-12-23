<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Database\SaveDatabaseHealthCheck;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Illuminate\Validation\ValidationException;

/**
 * The Healthcheck section (Livewire Project\Database\Health) of standalone databases:
 * components/resource/sections/DatabaseHealthCheck.svelte.
 */
class DatabaseHealthCheckSection extends Controller implements ResourceSection, SectionRoutes
{
    public static function routeNames(): array
    {
        return ['project.database.healthcheck'];
    }

    public static function component(): string
    {
        return 'DatabaseHealthCheck';
    }

    public static function props(Model $resource, Request $request): array
    {
        $parameters = $request->route()->parameters();

        return [
            'canUpdate' => Gate::allows('update', $resource),
            'form' => SaveDatabaseHealthCheck::fields($resource),
            'urls' => [
                'save' => route('project.database.healthcheck.save', $parameters, absolute: false),
                'toggle' => route('project.database.healthcheck.toggle', $parameters, absolute: false),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        if ($type !== 'database') {
            return;
        }
        Route::post('/healthcheck', [self::class, 'save'])->name('project.database.healthcheck.save');
        Route::post('/healthcheck/toggle', [self::class, 'toggle'])->name('project.database.healthcheck.toggle');
    }

    /**
     * Livewire Health::submit().
     */
    public function save(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);

        return $this->store($resource, $this->formFields($request), 'Healthcheck updated. Restart the database to apply the changes.');
    }

    /**
     * Livewire Health::toggleHealthcheck(): saves the form with the healthcheck turned on or off.
     */
    public function toggle(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);
        $fields = $this->formFields($request);
        $fields['healthCheckEnabled'] = ! filter_var($fields['healthCheckEnabled'], FILTER_VALIDATE_BOOLEAN);

        return $this->store($resource, $fields, 'Healthcheck '.($fields['healthCheckEnabled'] ? 'enabled' : 'disabled').'. Restart the database to apply the changes.');
    }

    /**
     * @param  array<string, mixed>  $fields
     */
    private function store(Model $resource, array $fields, string $message): JsonResponse
    {
        // The Livewire properties are typed and never null.
        $rules = array_map(fn (array $rules): array => ['required', ...$rules], SaveDatabaseHealthCheck::RULES);
        $validator = validator($fields, $rules);
        if ($validator->fails()) {
            // handleError(): the message as an error toast; Livewire also shows the errors under the fields.
            return SectionResponse::toasts([['error', 'Error', e((new ValidationException($validator))->getMessage())]], [
                'fieldErrors' => array_map(fn (array $messages): string => $messages[0], $validator->errors()->toArray()),
            ]);
        }

        try {
            SaveDatabaseHealthCheck::run($resource, $fields);
        } catch (\Throwable $e) {
            return SectionResponse::error($e->getMessage());
        }

        return SectionResponse::success($message);
    }

    /**
     * @return array<string, mixed>
     */
    private function formFields(Request $request): array
    {
        $fields = [];
        foreach (array_keys(SaveDatabaseHealthCheck::RULES) as $field) {
            $fields[$field] = $request->input($field);
        }

        return $fields;
    }
}
