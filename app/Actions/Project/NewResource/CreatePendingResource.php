<?php

namespace App\Actions\Project\NewResource;

use App\Models\Environment;
use App\Models\Project;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use App\Services\Dns\ResourceDnsRecords;
use App\Services\TemplateFingerprint;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Creates the database or one-click service that the "New resource" page shows for confirmation, and returns the URL of
 * its page (the dashboard for an unknown service template). Livewire\Project\Resource\Create::createResource() and its
 * Svelte version (Web\Project\ResourceCreateController::store()) use this action.
 */
class CreatePendingResource
{
    use AsAction;

    /**
     * The type that the confirmation creates (Create::mount()): a database or a one-click service with a Compose file.
     * False for PostgreSQL and Redis without an image (the picker asks for it), null for any other type.
     */
    public static function pendingType(string $type, ?string $databaseImage): string|false|null
    {
        $isDatabase = in_array($type, DATABASE_TYPES);
        if ($isDatabase && in_array($type, ['postgresql', 'redis'], true) && ! $databaseImage) {
            return false;
        }
        $isOneClickService = false;
        if (! $isDatabase && str($type)->startsWith('one-click-service-')) {
            $services = get_service_templates();
            $oneClickServiceName = resolve_service_template_key(str($type)->after('one-click-service-')->value(), $services);
            $isOneClickService = filled(data_get($services, "$oneClickServiceName.compose"));
        }

        return $isDatabase || $isOneClickService ? $type : null;
    }

    /** A picker or palette POST has confirmed the choice. Only open setup if more input is needed. */
    public static function fromSelection(string $type, Project $project, Environment $environment, StandaloneDocker|SwarmDocker $destination, ?string $image = null): string
    {
        $pending = self::pendingType($type, $image);
        if (is_string($pending)) {
            return self::run($pending, $project, $environment, $destination, $image);
        }

        abort_if(str_starts_with($type, 'one-click-service-'), 404);

        return route('project.resource.create', [
            'project_uuid' => $project->uuid,
            'environment_uuid' => $environment->uuid,
            'type' => $type,
            'destination' => $destination->uuid,
            'server_id' => $destination->server_id,
        ], absolute: false);
    }

    public function handle(string $pendingType, Project $project, Environment $environment, StandaloneDocker|SwarmDocker $destination, ?string $databaseImage): string
    {
        $this->authorizeCreation($project, $environment, $destination);

        return $this->create($pendingType, $project, $environment, $destination, $databaseImage);
    }

    public function authorizeCreation(Project $project, Environment $environment, StandaloneDocker|SwarmDocker $destination): void
    {
        Gate::authorize('createAnyResource', [$environment]);
        abort_unless((int) $environment->project_id === (int) $project->id, 403);
        abort_unless((int) $destination->server->team_id === (int) $project->team_id, 403);
        abort_unless($destination->server->canHostResources(), 403);
        Gate::authorize('placeResource', $destination->server);
    }

    /**
     * Creates the resource. The caller has run authorizeCreation().
     */
    public function create(string $pendingType, Project $project, Environment $environment, StandaloneDocker|SwarmDocker $destination, ?string $databaseImage): string
    {
        $type = str($pendingType);

        if (in_array($type, DATABASE_TYPES)) {
            if ($type->value() === 'postgresql') {
                $database = create_standalone_postgresql(
                    environmentId: $environment->id,
                    destination: $destination,
                    databaseImage: $databaseImage
                );
            } elseif ($type->value() === 'redis') {
                $database = create_standalone_redis($environment->id, $destination, ['image' => $databaseImage]);
            } elseif ($type->value() === 'mongodb') {
                $database = create_standalone_mongodb($environment->id, $destination);
            } elseif ($type->value() === 'mysql') {
                $database = create_standalone_mysql($environment->id, $destination);
            } elseif ($type->value() === 'mariadb') {
                $database = create_standalone_mariadb($environment->id, $destination);
            } elseif ($type->value() === 'keydb') {
                $database = create_standalone_keydb($environment->id, $destination);
            } elseif ($type->value() === 'dragonfly') {
                $database = create_standalone_dragonfly($environment->id, $destination);
            } elseif ($type->value() === 'clickhouse') {
                $database = create_standalone_clickhouse($environment->id, $destination);
            } elseif ($type->value() === 'influxdb') {
                $database = create_standalone_influxdb($environment->id, $destination);
            } elseif ($type->value() === 'sqlite') {
                $database = create_standalone_sqlite($environment->id, $destination);
            }

            return route('project.database.configuration', [
                'project_uuid' => $project->uuid,
                'environment_uuid' => $environment->uuid,
                'database_uuid' => $database->uuid,
            ]);
        }

        $services = get_service_templates();
        $oneClickServiceName = resolve_service_template_key($type->after('one-click-service-')->value(), $services);
        $oneClickService = data_get($services, "$oneClickServiceName.compose");
        $oneClickDotEnvs = data_get($services, "$oneClickServiceName.envs", null);
        if ($oneClickDotEnvs) {
            $oneClickDotEnvs = str(base64_decode($oneClickDotEnvs))->split('/\r\n|\r|\n/')->filter(function ($value) {
                return ! empty($value);
            });
        }
        if (! $oneClickService) {
            return route('dashboard');
        }
        $service_payload = [
            'docker_compose_raw' => base64_decode($oneClickService),
            'environment_id' => $environment->id,
            'service_type' => $oneClickServiceName,
            'template_reference_hash' => TemplateFingerprint::forTemplate(data_get($services, $oneClickServiceName, [])),
            'server_id' => $destination->server_id,
            'destination_id' => $destination->id,
            'destination_type' => $destination->getMorphClass(),
        ];
        if (in_array($oneClickServiceName, NEEDS_TO_CONNECT_TO_PREDEFINED_NETWORK)) {
            data_set($service_payload, 'connect_to_docker_network', true);
        }
        $service = new Service($service_payload);
        $service->save();
        $service->name = "$oneClickServiceName-".$service->uuid;
        $service->save();
        if ($oneClickDotEnvs?->count() > 0) {
            $oneClickDotEnvs->each(function ($value) use ($service) {
                $key = str()->before($value, '=');
                $value = str(str()->after($value, '='));
                if ($value) {
                    $service->environment_variables()->updateOrCreate(['key' => $key], [
                        'value' => $value,
                        'resourceable_id' => $service->id,
                        'resourceable_type' => $service->getMorphClass(),
                        'is_preview' => false,
                    ]);
                }
            });
        }
        $service->parse(isNew: true);
        app(ResourceDnsRecords::class)->queueAutomaticRecords($service, []);

        // Apply service-specific application prerequisites
        applyServiceApplicationPrerequisites($service);

        return route('project.service.configuration', [
            'service_uuid' => $service->uuid,
            'environment_uuid' => $environment->uuid,
            'project_uuid' => $project->uuid,
        ]);
    }

    /**
     * The name and the logo of the confirmation screen (Livewire\Project\Resource\Create::pendingResource()).
     *
     * @return array{pendingName: ?string, pendingLogo: ?string, pendingLogoDark: ?string}
     */
    public static function describe(?string $pendingType): array
    {
        if (! $pendingType) {
            return ['pendingName' => null, 'pendingLogo' => null, 'pendingLogoDark' => null];
        }
        $type = str($pendingType);
        if (in_array($type->value(), DATABASE_TYPES, true)) {
            return ['pendingName' => $type->headline()->value(), 'pendingLogo' => null, 'pendingLogoDark' => null];
        }
        $services = get_service_templates();
        $key = resolve_service_template_key($type->after('one-click-service-')->value(), $services);
        $logo = service_logo_urls(data_get($services, "$key.logo"));

        return [
            'pendingName' => str($key)->headline()->value(),
            'pendingLogo' => $logo['logo'],
            'pendingLogoDark' => $logo['logo_dark'],
        ];
    }

    public const CHOSEN_CREATION_SESSION_KEY = 'resource_creation_chosen';

    /**
     * Remember the resource that the user chose on the select page or in the global search.
     *
     * @param  array<string, mixed>  $parameters  The route parameters and the query of the create page.
     */
    public static function rememberChosenCreation(array $parameters): void
    {
        session([self::CHOSEN_CREATION_SESSION_KEY => self::creationKey($parameters)]);
    }

    /**
     * @param  array<string, mixed>  $parameters
     * @return array<string, string>
     */
    public static function creationKey(array $parameters): array
    {
        return collect(['project_uuid', 'environment_uuid', 'type', 'destination', 'database_image'])
            ->mapWithKeys(fn (string $key): array => [$key => (string) data_get($parameters, $key)])
            ->all();
    }
}
