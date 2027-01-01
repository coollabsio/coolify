<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Node\UpdateNodeWorkloadSettings;
use App\Enums\NodeWorkloadSourceType;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\Sections\ClusterGeneral\SavesClusterGeneral;
use App\Models\NodeWorkload;
use App\Support\ClusterGeneral;
use App\Support\ClusterRuntimeOptions;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;

/**
 * The General page of a cluster application (cluster-application/partials/general.blade.php with
 * livewire:project.cluster-application.runtime-options): components/resource/sections/ClusterGeneral.svelte.
 */
class ClusterGeneralSection extends Controller implements ResourceSection, SectionRoutes
{
    use SavesClusterGeneral;

    public static function routeNames(): array
    {
        return ['project.cluster-application.show'];
    }

    public static function component(): string
    {
        return 'ClusterGeneral';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var NodeWorkload $resource */
        $user = $request->user();
        $parameters = $request->route()->parameters();
        $url = fn (string $name): string => route("project.cluster-application.general.{$name}", $parameters, absolute: false);
        $domains = $resource->domains ?? [];

        return [
            'pollInterval' => 10000,
            'canUpdate' => Gate::allows('update', $resource),
            'details' => self::details($resource),
            'domains' => [
                'primary' => $domains[0] ?? null,
                'additional' => max(0, count($domains) - 1),
                'href' => route('project.cluster-application.domains', $parameters, absolute: false),
            ],
            'internalHostname' => ClusterGeneral::internalHostname($resource),
            'source' => match (true) {
                $resource->buildsFromGit() => 'git',
                $resource->buildsFromSource() => 'dockerfile',
                default => 'image',
            },
            'hasWatchPaths' => $resource->canHavePreviews(),
            'configuration' => ClusterGeneral::configuration($resource, $user),
            'buildPackOptions' => NodeWorkloadSourceType::gitBuildPackOptions(),
            'registryCredentialOptions' => ClusterGeneral::registryCredentialOptions($resource),
            // A service of a stack takes its container options from the Compose file.
            'runtimeOptions' => $resource->node_stack_id !== null ? null : [
                'values' => ClusterRuntimeOptions::values($resource, $user),
                ...ClusterRuntimeOptions::viewData($resource),
            ],
            'urls' => [
                'details' => $url('details'),
                'configuration' => $url('configuration'),
                'runtimeOptions' => $url('runtime-options'),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        Route::prefix('/general')->name("project.{$type}.general.")->controller(self::class)->group(function () {
            Route::post('/details', 'saveDetails')->name('details');
            Route::post('/configuration', 'saveConfiguration')->name('configuration');
            Route::post('/runtime-options', 'saveRuntimeOptions')->name('runtime-options');
        });
    }

    /** Livewire Show::saveDetails(). */
    public function saveDetails(Request $request): JsonResponse
    {
        $input = $this->texts($request, ['name', 'description']);

        return $this->saveWorkload($request, function (NodeWorkload $workload) use ($input): string {
            UpdateNodeWorkloadSettings::make()->details($workload, $input['name'], $input['description']);

            return 'Application updated.';
        }, self::details(...));
    }

    /** Livewire Show::saveConfiguration(). */
    public function saveConfiguration(Request $request): JsonResponse
    {
        $input = $this->texts($request, ClusterGeneral::CONFIGURATION_FIELDS);

        return $this->saveWorkload(
            $request,
            function (NodeWorkload $workload) use ($input, $request): string {
                abort_if($workload->isDatabase(), 404);

                return ClusterGeneral::saveConfiguration($workload, $input, $request->user());
            },
            fn (NodeWorkload $workload): array => ClusterGeneral::configuration($workload, $request->user()),
        );
    }

    /** Livewire RuntimeOptions::save(). */
    public function saveRuntimeOptions(Request $request): JsonResponse
    {
        $input = [
            ...$this->texts($request, ['customDockerRunOptions', 'customLabels', 'gpuCount', 'gpuDeviceIds', 'preDeploymentCommand', 'postDeploymentCommand']),
            // UpdateNodeWorkloadRuntimeOptions validates the types.
            'gpuEnabled' => $request->input('gpuEnabled'),
            'deploymentCommandTimeout' => $request->input('deploymentCommandTimeout'),
        ];

        return $this->saveWorkload($request, function (NodeWorkload $workload) use ($input, $request): string {
            ClusterRuntimeOptions::save($workload, $input, $request->user());

            return ClusterRuntimeOptions::SAVED;
        }, fn (NodeWorkload $workload): array => ClusterRuntimeOptions::values($workload, $request->user()));
    }

    /**
     * @return array{name: string, description: string}
     */
    private static function details(NodeWorkload $workload): array
    {
        return ['name' => (string) $workload->name, 'description' => (string) $workload->description];
    }
}
