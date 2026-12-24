<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Http\Controllers\Web\Resource\EnvironmentVariables\EnvironmentVariableController;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Support\ClusterStackData;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\Request;

/**
 * The Environment Variables page of a cluster application or cluster database (cluster-application/partials/
 * environment-variables.blade.php) and of a cluster stack, with one block for each service (cluster-stack/partials/
 * environment-variables.blade.php): components/resource/sections/ClusterEnvironmentVariables.svelte. A block has the
 * props of EnvironmentVariablesSection, and its endpoints belong to the application of the service.
 */
class ClusterEnvironmentVariablesSection implements ResourceSection, SectionRoutes
{
    public static function routeNames(): array
    {
        return ['project.cluster-application.environment-variables', 'project.cluster-stack.environment-variables'];
    }

    public static function component(): string
    {
        return 'ClusterEnvironmentVariables';
    }

    public static function props(Model $resource, Request $request): array
    {
        if ($resource instanceof NodeStack) {
            $parameters = $request->route()->parameters();

            return [
                'kind' => 'stack',
                'services' => ClusterStackData::workloads($resource)->map(fn (NodeWorkload $workload): array => [
                    'id' => "environment-variables-{$workload->stack_service}",
                    'title' => str($workload->stack_service)->headline()->toString(),
                    'panel' => EnvironmentVariablesSection::panel($workload, $request, 'cluster-application', [
                        'project_uuid' => $parameters['project_uuid'],
                        'environment_uuid' => $parameters['environment_uuid'],
                        'workload_uuid' => $workload->uuid,
                    ], "env{$workload->id}_"),
                ])->values()->all(),
            ];
        }

        /** @var NodeWorkload $resource */
        if ($resource->isPreview()) {
            return [
                'kind' => 'preview',
                'variables' => $resource->environment_variables()->orderBy('key')->get(['key', 'is_buildtime', 'is_runtime'])
                    ->map(fn ($variable): array => [
                        'key' => $variable->key,
                        'isBuildtime' => (bool) $variable->is_buildtime,
                        'isRuntime' => (bool) $variable->is_runtime,
                    ])->all(),
            ];
        }

        return [
            'kind' => 'workload',
            'panel' => EnvironmentVariablesSection::panel($resource, $request, 'cluster-application', $request->route()->parameters()),
        ];
    }

    public static function routes(string $type): void
    {
        // The services of a stack use the routes of their own application.
        if ($type === 'cluster-application') {
            EnvironmentVariableController::routes($type);
        }
    }
}
