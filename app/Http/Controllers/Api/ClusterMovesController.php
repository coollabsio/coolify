<?php

namespace App\Http\Controllers\Api;

use App\Actions\Node\MoveV4ResourceToCluster;
use App\Http\Controllers\Api\Concerns\HandlesClusterResourcesApi;
use App\Http\Controllers\Controller;
use App\Models\Application;
use App\Models\ClusterMove;
use App\Models\Environment;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\Service;
use App\Services\ClusterMove\ClusterMoveMapper;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use OpenApi\Attributes as OA;

/**
 * Moves a v4 application or database to a cluster, and back (decision 0041). The same action as the
 * Move to cluster section of the resource.
 */
class ClusterMovesController extends Controller
{
    use HandlesClusterResourcesApi;

    #[OA\Post(
        summary: 'Move to Cluster',
        description: 'Move a v4 application to a cluster. Coolify creates the cluster application, copies the volumes, stops the v4 application, deploys the cluster application, and moves the domains. The v4 application stays stopped for 7 days, then Coolify deletes it. Docker image, Dockerfile, Railpack, static, and Docker Compose applications can move. A Docker Compose application becomes a cluster stack on one server.',
        path: '/applications/{uuid}/move-to-cluster',
        operationId: 'move-application-to-cluster',
        security: [['bearerAuth' => []]],
        tags: ['Applications'],
        parameters: [new OA\Parameter(name: 'uuid', in: 'path', description: 'UUID of the application.', required: true, schema: new OA\Schema(type: 'string'))],
        requestBody: new OA\RequestBody(required: true, content: new OA\JsonContent(type: 'object', required: ['cluster_uuid'], properties: [
            new OA\Property(property: 'cluster_uuid', type: 'string', description: 'UUID of the target cluster.'),
            new OA\Property(property: 'server_uuid', type: 'string', description: 'UUID of a server of the cluster. Default: Coolify selects one.'),
            new OA\Property(property: 'project_uuid', type: 'string', description: 'Target project, with environment_uuid. Default: the project of the resource.'),
            new OA\Property(property: 'environment_uuid', type: 'string', description: 'Target environment, with project_uuid. Default: the environment of the resource.'),
            new OA\Property(property: 'check_only', type: 'boolean', description: 'Only run the checks and list the reasons and the lost settings. Nothing changes.'),
        ])),
        responses: [
            new OA\Response(response: 200, description: 'The move started, or the result of `check_only`.', content: new OA\JsonContent(type: 'object')),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ]
    )]
    public function application(Request $request): JsonResponse
    {
        $application = Application::ownedByCurrentTeamAPI((int) getTeamIdFromToken())->where('uuid', (string) $request->route('uuid'))->first();
        if ($application === null) {
            return response()->json(['message' => 'Application not found.'], 404);
        }

        return $this->move($request, $application);
    }

    #[OA\Post(
        summary: 'Move to Cluster',
        description: 'Move a v4 service to a cluster as a cluster stack on one server. Coolify copies the volumes while the service runs, stops it, copies them again, deploys the stack with the same variables, and moves the domains. Services that share a volume stay on one server. The v4 service stays stopped for 7 days, then Coolify deletes it.',
        path: '/services/{uuid}/move-to-cluster',
        operationId: 'move-service-to-cluster',
        security: [['bearerAuth' => []]],
        tags: ['Services'],
        parameters: [new OA\Parameter(name: 'uuid', in: 'path', description: 'UUID of the service.', required: true, schema: new OA\Schema(type: 'string'))],
        requestBody: new OA\RequestBody(required: true, content: new OA\JsonContent(type: 'object', required: ['cluster_uuid'], properties: [
            new OA\Property(property: 'cluster_uuid', type: 'string', description: 'UUID of the target cluster.'),
            new OA\Property(property: 'server_uuid', type: 'string', description: 'UUID of a server of the cluster. Default: Coolify selects one.'),
            new OA\Property(property: 'project_uuid', type: 'string', description: 'Target project, with environment_uuid. Default: the project of the resource.'),
            new OA\Property(property: 'environment_uuid', type: 'string', description: 'Target environment, with project_uuid. Default: the environment of the resource.'),
            new OA\Property(property: 'check_only', type: 'boolean', description: 'Only run the checks and list the reasons and the lost settings. Nothing changes.'),
        ])),
        responses: [
            new OA\Response(response: 200, description: 'The move started, or the result of `check_only`.', content: new OA\JsonContent(type: 'object')),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ]
    )]
    public function service(Request $request): JsonResponse
    {
        $service = Service::query()->whereRelation('environment.project', 'team_id', (int) getTeamIdFromToken())->where('uuid', (string) $request->route('uuid'))->first();
        if ($service === null) {
            return response()->json(['message' => 'Service not found.'], 404);
        }

        return $this->move($request, $service);
    }

    #[OA\Post(
        summary: 'Move to Cluster',
        description: 'Move a v4 database to a cluster. Coolify copies the data volume while the database runs, stops it, copies the volume again, and starts the cluster database with the same image and credentials. The v4 database stays stopped for 7 days, then Coolify deletes it.',
        path: '/databases/{uuid}/move-to-cluster',
        operationId: 'move-database-to-cluster',
        security: [['bearerAuth' => []]],
        tags: ['Databases'],
        parameters: [new OA\Parameter(name: 'uuid', in: 'path', description: 'UUID of the database.', required: true, schema: new OA\Schema(type: 'string'))],
        requestBody: new OA\RequestBody(required: true, content: new OA\JsonContent(type: 'object', required: ['cluster_uuid'], properties: [
            new OA\Property(property: 'cluster_uuid', type: 'string', description: 'UUID of the target cluster.'),
            new OA\Property(property: 'server_uuid', type: 'string', description: 'UUID of a server of the cluster. Default: Coolify selects one.'),
            new OA\Property(property: 'project_uuid', type: 'string', description: 'Target project, with environment_uuid. Default: the project of the resource.'),
            new OA\Property(property: 'environment_uuid', type: 'string', description: 'Target environment, with project_uuid. Default: the environment of the resource.'),
            new OA\Property(property: 'check_only', type: 'boolean', description: 'Only run the checks and list the reasons and the lost settings. Nothing changes.'),
        ])),
        responses: [
            new OA\Response(response: 200, description: 'The move started, or the result of `check_only`.', content: new OA\JsonContent(type: 'object')),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ]
    )]
    public function database(Request $request): JsonResponse
    {
        $database = queryDatabaseByUuidWithinTeam((string) $request->route('uuid'), (string) getTeamIdFromToken());
        if ($database === null || ! ClusterMoveMapper::supports($database)) {
            return response()->json(['message' => 'Database not found.'], 404);
        }

        return $this->move($request, $database);
    }

    #[OA\Get(
        summary: 'Get Cluster Move',
        description: 'Get the status and the log of a move to a cluster.',
        path: '/cluster-moves/{uuid}',
        operationId: 'get-cluster-move',
        security: [['bearerAuth' => []]],
        tags: ['Cluster Applications'],
        parameters: [new OA\Parameter(name: 'uuid', in: 'path', description: 'UUID of the move.', required: true, schema: new OA\Schema(type: 'string'))],
        responses: [
            new OA\Response(response: 200, description: 'The move.', content: new OA\JsonContent(type: 'object')),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
        ]
    )]
    public function show(Request $request): JsonResponse
    {
        $move = $this->clusterMove($request);
        if ($move === null) {
            return response()->json(['message' => 'Move not found.'], 404);
        }

        return response()->json($this->moveResponse($move));
    }

    #[OA\Post(
        summary: 'Move Back',
        description: 'Start the v4 resource of a finished move again, give its domains back, and stop the cluster resource. Data that changed on the cluster after the move stays on the cluster.',
        path: '/cluster-moves/{uuid}/move-back',
        operationId: 'move-back-cluster-move',
        security: [['bearerAuth' => []]],
        tags: ['Cluster Applications'],
        parameters: [new OA\Parameter(name: 'uuid', in: 'path', description: 'UUID of the move.', required: true, schema: new OA\Schema(type: 'string'))],
        responses: [
            new OA\Response(response: 200, description: 'The v4 resource starts again.', content: new OA\JsonContent(type: 'object')),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
        ]
    )]
    public function moveBack(Request $request): JsonResponse
    {
        $move = $this->clusterMove($request);
        if ($move === null) {
            return response()->json(['message' => 'Move not found.'], 404);
        }

        return $this->runClusterAction(function () use ($request, $move): JsonResponse {
            MoveV4ResourceToCluster::moveBack($move, $request->user());

            return response()->json(['message' => 'Moved back. The v4 resource starts again.', ...$this->moveResponse($move->refresh())]);
        });
    }

    private function move(Request $request, Model $resource): JsonResponse
    {
        $invalid = $this->validateRequest($request, [
            'cluster_uuid' => 'required|string',
            'server_uuid' => 'string|nullable',
            'project_uuid' => 'string|nullable|required_with:environment_uuid',
            'environment_uuid' => 'string|nullable|required_with:project_uuid',
            'check_only' => 'boolean',
        ]);
        if ($invalid !== null) {
            return $invalid;
        }
        $teamId = (int) $resource->team()?->id;
        $cluster = NodeCluster::query()->where('team_id', $teamId)->where('uuid', (string) $request->input('cluster_uuid'))->first();
        if ($cluster === null) {
            return response()->json(['message' => 'Cluster not found.'], 404);
        }
        $node = null;
        if ($request->filled('server_uuid')) {
            $node = Node::query()->where('node_cluster_id', $cluster->id)->where('uuid', (string) $request->input('server_uuid'))->first();
            if ($node === null) {
                return response()->json(['message' => 'Server not found in this cluster.'], 404);
            }
        }
        $environment = $request->filled('environment_uuid')
            ? Environment::query()->where('uuid', (string) $request->input('environment_uuid'))
                ->whereRelation('project', 'uuid', (string) $request->input('project_uuid'))
                ->whereRelation('project', 'team_id', $teamId)
                ->first()
            : $resource->environment;
        if ($environment === null) {
            return response()->json(['message' => 'Environment not found.'], 404);
        }

        return $this->runClusterAction(function () use ($request, $resource, $cluster, $node, $environment): JsonResponse {
            if ($request->boolean('check_only')) {
                $reasons = MoveV4ResourceToCluster::check($resource, $cluster, $environment, $node, $request->user());

                return response()->json([
                    'can_move' => $reasons === [],
                    'reasons' => $reasons,
                    'lost_settings' => ClusterMoveMapper::lostSettings($resource),
                ]);
            }
            $move = MoveV4ResourceToCluster::run($resource, $cluster, $environment, $node, $request->user());

            return response()->json(['message' => 'The move started.', ...$this->moveResponse($move)]);
        });
    }

    /** A move of the team of the token that the user may view: through its v4 resource or its cluster resource. */
    private function clusterMove(Request $request): ?ClusterMove
    {
        $move = ClusterMove::query()->where('team_id', getTeamIdFromToken())->where('uuid', (string) $request->route('uuid'))->first();
        if ($move === null) {
            return null;
        }
        $source = $move->source;
        $target = $move->stack ?? $move->workload;
        $visible = ($source !== null && Gate::allows('view', $source)) || ($target !== null && Gate::allows('view', $target));

        return $visible ? $move : null;
    }

    /** @return array<string, mixed> */
    private function moveResponse(ClusterMove $move): array
    {
        return [
            'uuid' => $move->uuid,
            'status' => $move->status,
            'step' => $move->step,
            'error' => $move->error,
            'source_type' => $move->source_type,
            'source_uuid' => $move->source_uuid,
            'cluster_resource_uuid' => $move->workload?->uuid,
            'cluster_stack_uuid' => $move->stack?->uuid,
            'lost_settings' => $move->lost_settings ?? [],
            'log' => $move->log,
            'completed_at' => $move->completed_at?->toIso8601String(),
            'purge_after' => $move->purge_after?->toIso8601String(),
            'deletes_at' => $move->deletesAt()?->toIso8601String(),
            'certificates_expire_at' => $move->certificates_expire_at?->toIso8601String(),
        ];
    }
}
