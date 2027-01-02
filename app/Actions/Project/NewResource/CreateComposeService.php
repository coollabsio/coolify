<?php

namespace App\Actions\Project\NewResource;

use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use App\Services\Dns\ResourceDnsRecords;
use Illuminate\Support\Facades\DB;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The "Docker Compose" (empty) form of the "New resource" page. Livewire\Project\New\DockerCompose and its Svelte version
 * (Web\Project\ResourceCreateController) use this action.
 */
class CreateComposeService
{
    use AsAction;

    /**
     * Checks the Compose file before the caller authorizes and saves it.
     *
     * @throws \Exception
     */
    public static function validateCompose(string $dockerComposeRaw): void
    {
        $services = data_get(parseDockerComposeYaml($dockerComposeRaw), 'services');
        if (! is_array($services) || $services === [] || array_is_list($services)) {
            throw new \Exception('The Docker Compose file must define at least one service under "services".');
        }

        // Validate for command injection BEFORE saving to database
        validateDockerComposeForInjection($dockerComposeRaw);
    }

    public function handle(string $dockerComposeRaw, string $envFile, Environment $environment, StandaloneDocker|SwarmDocker $destination): Service
    {
        return DB::transaction(function () use ($dockerComposeRaw, $envFile, $environment, $destination) {
            $service = new Service([
                'docker_compose_raw' => $dockerComposeRaw,
                'environment_id' => $environment->id,
                'server_id' => $destination->server_id,
                'destination_id' => $destination->id,
                'destination_type' => $destination->getMorphClass(),
            ]);
            $service->save();

            $variables = parseEnvFormatToArray($envFile);
            foreach ($variables as $key => $data) {
                // Extract value and comment from parsed data
                // Handle both array format ['value' => ..., 'comment' => ...] and plain string values
                $value = is_array($data) ? ($data['value'] ?? '') : $data;
                $comment = is_array($data) ? ($data['comment'] ?? null) : null;

                EnvironmentVariable::create([
                    'key' => $key,
                    'value' => $value,
                    'comment' => $comment,
                    'is_preview' => false,
                    'resourceable_id' => $service->id,
                    'resourceable_type' => $service->getMorphClass(),
                ]);
            }
            $service->parse(isNew: true);
            $service->ensureDockerComposeAccepted();
            app(ResourceDnsRecords::class)->queueAutomaticRecords($service, []);

            // Apply service-specific application prerequisites
            applyServiceApplicationPrerequisites($service);

            return $service;
        });
    }
}
