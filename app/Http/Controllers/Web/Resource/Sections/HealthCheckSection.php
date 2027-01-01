<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Shared\SaveResourceHealthCheck;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\NodeWorkload;
use App\Services\ProjectConfig\ManagedResources;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Illuminate\Validation\ValidationException;

/**
 * The Healthcheck section (Livewire Project\Shared\HealthChecks) of applications, cluster applications, and cluster
 * databases: components/resource/sections/HealthCheck.svelte. Databases use Livewire Project\Database\Health.
 */
class HealthCheckSection extends Controller implements ResourceSection, SectionRoutes
{
    public static function routeNames(): array
    {
        return ['project.application.healthcheck', 'project.cluster-application.healthcheck'];
    }

    public static function component(): string
    {
        return 'HealthCheck';
    }

    public static function props(Model $resource, Request $request): array
    {
        $canUpdate = Gate::allows('update', $resource);
        $type = $resource instanceof NodeWorkload ? 'cluster-application' : 'application';
        $parameters = $request->route()->parameters();

        return [
            'canUpdate' => $canUpdate,
            // health-checks.blade.php: an image of a Docker Image application, otherwise a Dockerfile, has the HEALTHCHECK.
            'healthcheckSource' => data_get($resource, 'build_pack') === 'dockerimage' ? 'image' : 'Dockerfile',
            'form' => SaveResourceHealthCheck::fields($resource, ManagedResources::canUpdateIgnoringFile($request->user(), $resource)),
            'urls' => [
                'save' => route("project.{$type}.healthcheck.save", $parameters, absolute: false),
                'toggle' => route("project.{$type}.healthcheck.toggle", $parameters, absolute: false),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        if (! in_array($type, ['application', 'cluster-application'], true)) {
            return;
        }
        Route::post('/healthcheck', [self::class, 'save'])->name("project.{$type}.healthcheck.save");
        Route::post('/healthcheck/toggle', [self::class, 'toggle'])->name("project.{$type}.healthcheck.toggle");
    }

    /**
     * Livewire HealthChecks::submit(). Like handleError(), a validation error is an error toast.
     */
    public function save(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);

        return $this->store($resource, $this->formFields($request), fn (): array => ['success', 'Success', 'Healthcheck updated.']);
    }

    /**
     * Livewire HealthChecks::toggleHealthcheck(): saves the form with the healthcheck turned on or off. Unlike
     * Livewire, which saves the typed properties as they are, the form is validated first.
     */
    public function toggle(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);

        $fields = $this->formFields($request);
        $wasEnabled = filter_var($fields['healthCheckEnabled'], FILTER_VALIDATE_BOOLEAN);
        $fields['healthCheckEnabled'] = ! $wasEnabled;

        return $this->store($resource, $fields, fn (): array => ! $wasEnabled && $resource->isRunning()
            ? ['info', 'Info', 'Healthcheck has been enabled. A restart is required to apply the new settings.']
            : ['success', 'Success', 'Healthcheck '.(! $wasEnabled ? 'enabled' : 'disabled').'.']);
    }

    /**
     * @param  array<string, mixed>  $fields
     * @param  callable(): array{0: string, 1: string, 2: string}  $toast
     */
    private function store(Model $resource, array $fields, callable $toast): JsonResponse
    {
        $rules = SaveResourceHealthCheck::validationRules();
        // The Livewire properties of these fields are typed and never null.
        foreach (['healthCheckEnabled', 'healthCheckType', 'healthCheckReturnCode', 'healthCheckInterval', 'healthCheckTimeout', 'healthCheckRetries', 'healthCheckStartPeriod', 'customHealthcheckFound'] as $field) {
            $rules[$field] = ['required', ...(is_array($rules[$field]) ? $rules[$field] : explode('|', $rules[$field]))];
        }
        $validator = validator($fields, $rules);
        if ($validator->fails()) {
            // handleError(): the message as an error toast; Livewire also shows the errors under the fields.
            return SectionResponse::toasts([['error', 'Error', e((new ValidationException($validator))->getMessage())]], [
                'fieldErrors' => array_map(fn (array $messages): string => $messages[0], $validator->errors()->toArray()),
            ]);
        }

        try {
            SaveResourceHealthCheck::run($resource, $fields);
        } catch (\Throwable $e) {
            return SectionResponse::error($e->getMessage());
        }

        return SectionResponse::toasts([$toast()]);
    }

    /**
     * @return array<string, mixed>
     */
    private function formFields(Request $request): array
    {
        $fields = [];
        foreach (array_keys(SaveResourceHealthCheck::FIELDS) as $field) {
            $fields[$field] = $request->input($field);
        }

        return $fields;
    }
}
