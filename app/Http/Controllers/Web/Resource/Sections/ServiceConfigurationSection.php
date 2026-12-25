<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Service\SaveServiceStack;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigLinkProps;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Http\Controllers\Web\Resource\ServiceStackResourceController;
use App\Models\Service;
use App\Services\ProjectConfig\ManagedResources;
use App\Support\ValidationPatterns;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Illuminate\Support\Facades\Validator;

/**
 * The General section of a service (`project.service.configuration`): Livewire Project\Service\StackForm (name,
 * description, network, template fields), Project\Service\EditCompose (the "Edit Compose file" dialog),
 * Project\Shared\ResourceDetails, and the compose resources list (Project\Service\ResourceCard with the settings dialog
 * of Project\Service\Index; endpoints in ServiceStackResourceController).
 * Svelte: components/resource/sections/ServiceConfiguration.svelte.
 */
class ServiceConfigurationSection extends Controller implements ResourceSection, SectionRoutes
{
    public static function routeNames(): array
    {
        return ['project.service.configuration'];
    }

    public static function component(): string
    {
        return 'ServiceConfiguration';
    }

    /**
     * @param  Service  $resource
     */
    public static function props(Model $resource, Request $request): array
    {
        $parameters = $request->route()->parameters();
        $canUpdate = Gate::allows('update', $resource);
        // StackForm::mount(): members without manageEnvironment do not see the values of the template fields.
        $isPasswordHiddenForMember = ! Gate::allows('manageEnvironment', $resource);
        $fields = SaveServiceStack::fields($resource)->map(fn (array $field): array => [
            'key' => $field['key'],
            'serviceName' => (string) $field['serviceName'],
            'name' => (string) $field['name'],
            'value' => ($field['isLocked'] || $isPasswordHiddenForMember) ? null : $field['value'],
            'isPassword' => (bool) $field['isPassword'],
            'required' => str((string) (is_array($field['rules']) ? implode('|', $field['rules']) : $field['rules']))->contains('required'),
            'customHelper' => filled($field['customHelper']) ? (string) $field['customHelper'] : null,
            'isLocked' => $field['isLocked'],
        ])->values()->all();

        return [
            'canUpdate' => $canUpdate,
            'configLink' => ConfigLinkProps::of($resource),
            'isPasswordHiddenForMember' => $isPasswordHiddenForMember,
            'parserVersion' => isDev() ? (string) $resource->compose_parsing_version : null,
            'form' => [
                'name' => (string) $resource->name,
                'description' => $resource->description,
                'connectToDockerNetwork' => (bool) $resource->connect_to_docker_network,
            ],
            'fields' => $fields,
            // EditCompose: only users who may update (also when coolify.json manages the service) get the Compose
            // file, with the locked values redacted. The page shows the dialog only with `update`, as StackForm does.
            'compose' => ManagedResources::canUpdateIgnoringFile($request->user(), $resource) ? [
                'raw' => $resource->docker_compose_raw,
                'generated' => redactLockedValuesInGeneratedCompose($resource->docker_compose, $resource),
                'isContainerLabelEscapeEnabled' => (bool) ($resource->is_container_label_escape_enabled ?? false),
                'canValidate' => blank($resource->service_type),
            ] : null,
            'details' => self::details($resource),
            'documentationUrl' => $resource->documentation(),
            'resources' => ServiceStackResourceController::resourcesProps($resource, $parameters),
            'urls' => [
                'save' => route('project.service.configuration.save', $parameters, absolute: false),
                'network' => route('project.service.configuration.network', $parameters, absolute: false),
                'validateCompose' => route('project.service.configuration.compose.validate', $parameters, absolute: false),
                'labelEscape' => route('project.service.configuration.label-escape', $parameters, absolute: false),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        if ($type !== 'service') {
            return;
        }
        Route::post('/configuration', [self::class, 'save'])->name('project.service.configuration.save');
        Route::post('/configuration/network', [self::class, 'network'])->name('project.service.configuration.network');
        Route::post('/configuration/compose/validate', [self::class, 'validateCompose'])->name('project.service.configuration.compose.validate');
        Route::post('/configuration/label-escape', [self::class, 'labelEscape'])->name('project.service.configuration.label-escape');
        ServiceStackResourceController::routes();
    }

    /**
     * StackForm::submit() (Save, the unsaved bar) and StackForm::saveCompose() (Save changes in the Compose dialog:
     * the form with the edited Compose file).
     */
    public function save(Request $request): JsonResponse
    {
        /** @var Service $service */
        $service = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $service);

        $serviceFields = SaveServiceStack::fields($service);
        $submitted = $request->input('fields');
        $submitted = is_array($submitted) ? $submitted : [];
        $data = [
            'name' => $request->input('name'),
            'description' => $request->input('description'),
            'dockerComposeRaw' => $request->input('dockerComposeRaw'),
            'connectToDockerNetwork' => $request->input('connectToDockerNetwork'),
            'fields' => collect($submitted)->map(fn ($value) => ['value' => $value])->all(),
        ];

        $rules = [
            'dockerComposeRaw' => 'required',
            'name' => ValidationPatterns::nameRules(),
            'description' => ValidationPatterns::descriptionRules(),
            'connectToDockerNetwork' => 'nullable',
        ];
        $attributes = [];
        foreach ($serviceFields as $key => $field) {
            $attributes["fields.$key.value"] = $field['name'];
            if ($field['isLocked']) {
                continue;
            }
            // StackForm: a template field that the form has is validated with the rules of the template.
            $rules["fields.$key.value"] = $field['rules'];
        }
        $messages = array_merge(ValidationPatterns::combinedMessages(), [
            'name.required' => 'The Name field is required.',
            'dockerComposeRaw.required' => 'The Docker Compose Raw field is required.',
            'dockerCompose.required' => 'The Docker Compose field is required.',
        ]);

        try {
            // Livewire validates inside the try block: handleError() shows the first message as an error toast.
            Validator::make($data, $rules, $messages, $attributes)->validate();
            $service->name = (string) $data['name'];
            $service->description = $data['description'];
            $service->docker_compose_raw = (string) $data['dockerComposeRaw'];
            $service->connect_to_docker_network = filter_var($data['connectToDockerNetwork'], FILTER_VALIDATE_BOOLEAN, FILTER_NULL_ON_FAILURE);

            // StackForm::submittedFields(): the editable fields that the form has, with the submitted values.
            $submittedFields = $serviceFields
                ->reject(fn (array $field, string $key) => $field['isLocked'] || ! array_key_exists($key, $submitted))
                ->map(function (array $field, string $key) use ($submitted) {
                    $value = $submitted[$key];
                    $field['value'] = is_scalar($value) ? (string) $value : null;

                    return $field;
                });

            SaveServiceStack::run($service, $request->user()->can('manageEnvironment', $service), $submittedFields);

            return SectionResponse::success('Service saved.');
        } catch (\Throwable $e) {
            // The hash below saves the model, and must not save the refused form with it.
            $service->refresh();

            return SectionResponse::error(self::errorMessage($e));
        } finally {
            if (is_null($service->config_hash)) {
                $service->isConfigurationChanged(true);
            }
        }
    }

    /**
     * StackForm::instantSave(): the Predefined network listbox.
     */
    public function network(Request $request): JsonResponse
    {
        /** @var Service $service */
        $service = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $service);
        $request->validate(['connectToDockerNetwork' => ['required', 'boolean']]);

        $service->refresh()->update([
            'connect_to_docker_network' => $request->boolean('connectToDockerNetwork'),
        ]);

        return SectionResponse::success('Service settings saved.');
    }

    /**
     * EditCompose::validateCompose(): checks the Compose file with docker compose on the server of the service.
     */
    public function validateCompose(Request $request): JsonResponse
    {
        /** @var Service $service */
        $service = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $service);
        $request->validate(['dockerComposeRaw' => ['nullable', 'string']]);

        try {
            $isValid = validateComposeFile((string) $request->input('dockerComposeRaw'), $service->server, $service->workdir());
            if ($isValid !== 'OK') {
                return SectionResponse::error("Invalid docker-compose file.\n".e($isValid));
            }

            return SectionResponse::success('Docker compose is valid.');
        } catch (\Throwable $e) {
            return SectionResponse::error(self::errorMessage($e));
        }
    }

    /**
     * EditCompose::instantSave(): "Escape special characters in labels".
     */
    public function labelEscape(Request $request): JsonResponse
    {
        /** @var Service $service */
        $service = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $service);
        $request->validate(['isContainerLabelEscapeEnabled' => ['required', 'boolean']]);

        $service->refresh()->update([
            'is_container_label_escape_enabled' => $request->boolean('isContainerLabelEscapeEnabled'),
        ]);

        return SectionResponse::success('Service updated successfully');
    }

    /**
     * The message of handleError() for a JSON answer (escaped: toast descriptions are HTML).
     */
    public static function errorMessage(\Throwable $e): string
    {
        return e($e->getMessage());
    }

    /**
     * Livewire Project\Shared\ResourceDetails of a service (the Details dialog).
     *
     * @return array{name: string, uuid: string, environment: array{name: string, uuid: string}|null, project: array{name: string, uuid: string}|null, server: array{name: string, uuid: string}|null, stackApplications: list<array{name: string, uuid: string}>, stackDatabases: list<array{name: string, uuid: string}>}
     */
    private static function details(Service $service): array
    {
        $environment = $service->environment;
        $project = $environment?->project;
        $server = $service->destination?->server ?? $service->server;
        $sub = fn (Collection $items): array => $items
            ->map(fn ($item): array => ['name' => (string) ($item->human_name ?: $item->name), 'uuid' => $item->uuid])
            ->values()
            ->all();

        return [
            'name' => (string) ($service->name ?? ''),
            'uuid' => (string) ($service->uuid ?? ''),
            'environment' => $environment ? ['name' => (string) $environment->name, 'uuid' => $environment->uuid] : null,
            'project' => $project ? ['name' => (string) $project->name, 'uuid' => $project->uuid] : null,
            'server' => $server ? ['name' => (string) $server->name, 'uuid' => $server->uuid] : null,
            'stackApplications' => $sub($service->applications),
            'stackDatabases' => $sub($service->databases),
        ];
    }
}
