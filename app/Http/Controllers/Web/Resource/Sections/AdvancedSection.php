<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Application\RefreshApplicationGpus;
use App\Actions\Application\SaveApplicationAdvancedSettings;
use App\Actions\Application\SaveApplicationCertificateResolver;
use App\Enums\ProxyTypes;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\Application;
use App\Models\ApplicationSetting;
use App\Models\Server;
use App\Models\ServerSetting;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;

/**
 * The Advanced section (Livewire Project\Application\Advanced) of applications:
 * components/resource/sections/Advanced.svelte. One endpoint runs the Livewire method named by `action`.
 */
class AdvancedSection extends Controller implements ResourceSection, SectionRoutes
{
    /**
     * The Livewire methods that the endpoint runs.
     */
    private const ACTIONS = [
        'instantSave',
        'submit',
        'saveCustomName',
        'saveCustomNamePrefix',
        'saveCertificateResolver',
        'saveStopGracePeriod',
        'saveRollingUpdateDrainSeconds',
        'saveMaxRestartCount',
        'refreshGpus',
    ];

    public static function routeNames(): array
    {
        return ['project.application.advanced'];
    }

    public static function component(): string
    {
        return 'Advanced';
    }

    /**
     * @param  Application  $resource
     */
    public static function props(Model $resource, Request $request): array
    {
        $server = $resource->destination?->server;
        $gpuServers = $resource->maintenanceServers();

        return [
            'canUpdate' => Gate::allows('update', $resource),
            'uuid' => $resource->uuid,
            'isGitBased' => $resource->git_based(),
            'isArchiveSource' => (bool) $resource->is_archive_source,
            'isCompose' => $resource->build_pack === 'dockercompose',
            'labelsManagedByCoolify' => (bool) $resource->settings->is_container_label_readonly_enabled,
            'isTraefikProxy' => $server?->proxyType() === ProxyTypes::TRAEFIK->value,
            'serverCertificateResolver' => $server?->traefikCertificateResolver() ?? ServerSetting::TRAEFIK_CERTIFICATE_RESOLVER_NONE,
            'maxContainerNamePrefixLength' => ApplicationSetting::MAX_CONTAINER_NAME_PREFIX_LENGTH,
            'stopGracePeriod' => ['default' => DEFAULT_STOP_GRACE_PERIOD_SECONDS, 'min' => MIN_STOP_GRACE_PERIOD_SECONDS, 'max' => MAX_STOP_GRACE_PERIOD_SECONDS],
            'rollingUpdateDrain' => ['default' => DEFAULT_ROLLING_UPDATE_DRAIN_SECONDS, 'max' => MAX_ROLLING_UPDATE_DRAIN_SECONDS],
            'gpu' => [
                'canRefresh' => $gpuServers->contains(fn (Server $gpuServer): bool => $gpuServer->isFunctional()),
                // Blade canGate="update" :canResource="$gpuServers->first()".
                'canUpdateServer' => $gpuServers->first() ? Gate::allows('update', $gpuServers->first()) : false,
                'servers' => $gpuServers->map(fn (Server $gpuServer): array => self::gpuServer($gpuServer))->values()->all(),
            ],
            'form' => SaveApplicationAdvancedSettings::fields($resource),
            'generalUrl' => route('project.application.configuration', $request->route()->parameters(), absolute: false).'#container-labels-section',
            'url' => route('project.application.advanced.save', $request->route()->parameters(), absolute: false),
        ];
    }

    /**
     * One server of the Detected GPUs callout (components/server/gpu-list.blade.php).
     *
     * @return array<string, mixed>
     */
    private static function gpuServer(Server $server): array
    {
        $gpus = $server->detectedGpus();
        $collectedAt = data_get($server->server_metadata, 'collected_at');

        return [
            'id' => $server->id,
            'name' => $server->name,
            'url' => route('server.show', ['server_uuid' => $server->uuid], absolute: false),
            'checked' => $collectedAt ? Carbon::parse($collectedAt)->diffForHumans() : null,
            // null = not checked yet, [] = no GPU found.
            'gpus' => $gpus === null ? null : array_values(array_map(fn (array $gpu): array => [
                'index' => $gpu['index'] ?? null,
                'name' => $gpu['name'] ?? '',
                'memoryGb' => round(($gpu['memory_mb'] ?? 0) / 1024, 1),
                'uuid' => $gpu['uuid'] ?? '',
            ], $gpus)),
            'toolkit' => (bool) data_get($server->server_metadata, 'nvidia_container_toolkit'),
        ];
    }

    public static function routes(string $type): void
    {
        if ($type !== 'application') {
            return;
        }
        Route::post('/advanced', [self::class, 'save'])->name('project.application.advanced.save');
    }

    public function save(Request $request): JsonResponse
    {
        /** @var Application $application */
        $application = ConfigurationResource::fromRequest($request)->resource;
        $request->validate(['action' => ['required', 'string', Rule::in(self::ACTIONS)]]);

        // Livewire refreshGpus() authorizes `update` on each server (in the action), not on the application.
        if ($request->input('action') !== 'refreshGpus') {
            $this->authorize('update', $application);
        }

        try {
            if ($request->input('action') === 'refreshGpus') {
                [$type, $message] = RefreshApplicationGpus::run($application);

                return SectionResponse::toasts([[$type, $type === 'success' ? 'Success' : 'Error', e($message)]]);
            }

            return match ($request->input('action')) {
                'instantSave' => $this->instantSave($application, $request),
                'submit' => $this->submit($application, $request),
                'saveCustomName' => $this->saveCustomName($application, $request),
                'saveCustomNamePrefix' => $this->saveCustomNamePrefix($application, $request),
                'saveCertificateResolver' => $this->saveCertificateResolver($application, $request),
                'saveStopGracePeriod' => $this->saveStopGracePeriod($application, $request),
                'saveRollingUpdateDrainSeconds' => $this->saveRollingUpdateDrainSeconds($application, $request),
                'saveMaxRestartCount' => $this->saveMaxRestartCount($application, $request),
            };
        } catch (ValidationException $e) {
            // The methods that rethrow it in Livewire show the errors under the field; handleError() shows a toast.
            if ($e->errorBag === 'fields') {
                throw $e;
            }

            return SectionResponse::error(e($e->getMessage()));
        } catch (AuthorizationException|ModelNotFoundException $e) {
            throw $e;
        } catch (\Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }
    }

    /**
     * Livewire instantSave(). Unlike Livewire, which parses the compose file before it validates, the form is
     * validated first.
     */
    private function instantSave(Application $application, Request $request): JsonResponse
    {
        $values = $this->form($request);
        if ($values['isLogDrainEnabled'] && ! $application->destination->server->isLogDrainEnabled()) {
            $values['isLogDrainEnabled'] = false;
            SaveApplicationAdvancedSettings::run($application, $values);

            return SectionResponse::error('Log drain is not enabled on this server.');
        }
        $rawComposeError = SaveApplicationAdvancedSettings::rawComposeError($application, $values['isRawComposeDeploymentEnabled']);
        if ($rawComposeError !== null) {
            return SectionResponse::error($rawComposeError);
        }
        $reset = $application->isForceHttpsEnabled() !== $values['isForceHttpsEnabled']
            || $application->isGzipEnabled() !== $values['isGzipEnabled']
            || $application->isStripprefixEnabled() !== $values['isStripprefixEnabled'];

        if ($application->settings->is_raw_compose_deployment_enabled) {
            $application->oldRawParser();
        } else {
            $application->parse();
        }
        SaveApplicationAdvancedSettings::run($application, $values);

        if ($reset) {
            SaveApplicationAdvancedSettings::resetDefaultLabels($application);
        }

        return SectionResponse::success('Settings saved.');
    }

    /**
     * Livewire submit(): the GPU form.
     */
    private function submit(Application $application, Request $request): JsonResponse
    {
        $values = $this->form($request, validate: false);
        $gpuError = SaveApplicationAdvancedSettings::gpuError($application, $values);
        if ($gpuError !== null) {
            return SectionResponse::error(e($gpuError));
        }
        SaveApplicationAdvancedSettings::run($application, $this->form($request));

        return SectionResponse::success('Settings saved.');
    }

    /**
     * Livewire saveCustomName(): the name is saved as a slug.
     */
    private function saveCustomName(Application $application, Request $request): JsonResponse
    {
        $values = $this->form($request, validate: false);
        $name = str($values['customInternalName'] ?? '')->isNotEmpty() ? str($values['customInternalName'])->slug()->value() : null;
        if ($name !== null && ApplicationSetting::isContainerNamePrefixInUse($name, $application->destination->server, $application->id)) {
            return SectionResponse::error('This custom container name is already in use by another application on this server.');
        }
        SaveApplicationAdvancedSettings::run($application, $this->form($request, ['customInternalName' => $name]));

        return SectionResponse::success('Custom name saved.');
    }

    /**
     * Livewire saveCustomNamePrefix(): the prefix is saved as a slug.
     */
    private function saveCustomNamePrefix(Application $application, Request $request): JsonResponse
    {
        $values = $this->form($request, validate: false);
        $prefix = str($values['customContainerNamePrefix'] ?? '')->slug()->value() ?: null;
        if ($prefix && ApplicationSetting::isContainerNamePrefixInUse($prefix, $application->destination->server, $application->id)) {
            return SectionResponse::error('This container name prefix is already in use by another application on this Coolify instance.');
        }
        SaveApplicationAdvancedSettings::run($application, $this->form($request, ['customContainerNamePrefix' => $prefix]));

        return SectionResponse::success('Container name prefix saved.');
    }

    /**
     * Livewire saveCertificateResolverMode() and saveCertificateResolver(). Validation errors show under the field.
     */
    private function saveCertificateResolver(Application $application, Request $request): JsonResponse
    {
        $data = [
            'certificateResolverMode' => (string) $request->input('certificateResolverMode', ''),
            'certificateResolverName' => $request->input('certificateResolverName'),
        ];
        $validator = validator($data, SaveApplicationCertificateResolver::rules(), SaveApplicationCertificateResolver::messages(), SaveApplicationCertificateResolver::attributes());
        if ($validator->fails()) {
            throw (new ValidationException($validator))->errorBag('fields');
        }
        SaveApplicationCertificateResolver::run($application, $data['certificateResolverMode'], $data['certificateResolverName']);

        return SectionResponse::success('Certificate resolver saved.');
    }

    /**
     * Livewire saveStopGracePeriod(). Validation errors show under the field.
     */
    private function saveStopGracePeriod(Application $application, Request $request): JsonResponse
    {
        $value = $request->input('stopGracePeriod');
        $validator = validator(
            ['stopGracePeriod' => $value === '' ? null : $value],
            ['stopGracePeriod' => ['nullable', 'integer', 'min:'.MIN_STOP_GRACE_PERIOD_SECONDS, 'max:'.MAX_STOP_GRACE_PERIOD_SECONDS]],
            [],
            ['stopGracePeriod' => 'stop grace period'],
        );
        if ($validator->fails()) {
            throw (new ValidationException($validator))->errorBag('fields');
        }
        $validated = $validator->validated();
        SaveApplicationAdvancedSettings::saveSetting($application, 'stop_grace_period', $validated['stopGracePeriod'] === null ? null : (int) $validated['stopGracePeriod']);

        return SectionResponse::success('Stop grace period updated.');
    }

    /**
     * Livewire saveRollingUpdateDrainSeconds(). Validation errors show under the field.
     */
    private function saveRollingUpdateDrainSeconds(Application $application, Request $request): JsonResponse
    {
        $validator = validator(
            ['rollingUpdateDrainSeconds' => $request->input('rollingUpdateDrainSeconds')],
            ['rollingUpdateDrainSeconds' => ['required', 'integer', 'min:0', 'max:'.MAX_ROLLING_UPDATE_DRAIN_SECONDS]],
            [],
            ['rollingUpdateDrainSeconds' => 'rolling update drain time'],
        );
        if ($validator->fails()) {
            throw (new ValidationException($validator))->errorBag('fields');
        }
        SaveApplicationAdvancedSettings::saveSetting($application, 'rolling_update_drain_seconds', (int) $validator->validated()['rollingUpdateDrainSeconds']);

        return SectionResponse::success('Rolling update drain time updated.');
    }

    /**
     * Livewire saveMaxRestartCount(). Like handleError(), a validation error is an error toast.
     */
    private function saveMaxRestartCount(Application $application, Request $request): JsonResponse
    {
        $validated = validator(['maxRestartCount' => $request->input('maxRestartCount')], ['maxRestartCount' => ['required', 'integer', 'min:0']])->validate();
        $application->max_restart_count = (int) $validated['maxRestartCount'];
        $application->save();

        return SectionResponse::success('Max restart count saved.');
    }

    /**
     * The settings fields of the request, validated like the Livewire properties (syncData(true) calls validate()).
     *
     * @param  array<string, mixed>  $overrides
     * @return array<string, mixed>
     *
     * @throws ValidationException
     */
    private function form(Request $request, array $overrides = [], bool $validate = true): array
    {
        $data = [];
        foreach (array_keys(SaveApplicationAdvancedSettings::rules()) as $field) {
            $value = $request->input($field);
            // Number inputs send numbers; the Livewire properties of these fields are strings.
            $data[$field] = is_int($value) && in_array($field, ['gpuCount', 'stopGracePeriod'], true) ? (string) $value : $value;
        }
        $data['gpuDriver'] ??= '';
        $data = [...$data, ...$overrides];
        if ($validate) {
            $data = [...$data, ...validator($data, SaveApplicationAdvancedSettings::rules())->validate()];
        }
        foreach (SaveApplicationAdvancedSettings::rules() as $field => $rules) {
            if ($rules === ['required', 'boolean'] && $data[$field] !== null) {
                $data[$field] = filter_var($data[$field], FILTER_VALIDATE_BOOLEAN);
            }
        }

        return $data;
    }
}
