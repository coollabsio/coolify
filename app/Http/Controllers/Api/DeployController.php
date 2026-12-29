<?php

namespace App\Http\Controllers\Api;

use App\Actions\Application\CleanupCancelledDeployment;
use App\Actions\Database\StartDatabase;
use App\Actions\Node\Build\StartNodeBuild;
use App\Actions\Node\DeployNodePreview;
use App\Actions\Node\DeployNodeStack;
use App\Actions\Node\PrepareNodeWorkloadRevision;
use App\Actions\Node\RollOutNodeWorkload;
use App\Actions\Service\StartService;
use App\Enums\ApplicationDeploymentStatus;
use App\Enums\CancelPreviousDeployments;
use App\Http\Controllers\Controller;
use App\Jobs\SyncGithubDeploymentJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\Server;
use App\Models\Service;
use App\Models\Tag;
use App\Services\Access\AccessResolver;
use App\Support\ResourceStartActivity;
use App\Support\ValidationPatterns;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Http\Request;
use Illuminate\Support\Collection;
use Illuminate\Support\Str;
use OpenApi\Attributes as OA;
use Throwable;

class DeployController extends Controller
{
    /**
     * The most distinct UUIDs or tags in one deploy request. Each one costs database lookups before any check.
     */
    private const MAX_DEPLOY_TARGETS = 100;

    private function removeSensitiveData($deployment)
    {
        if (! canReadResourceSecretsFromApi($deployment->application)) {
            $deployment->makeHidden([
                'logs',
            ]);
        } else {
            $deployment->makeVisible([
                'logs',
            ]);
        }
        // The checks above load the application with its project, team, and server. They are not part of a deployment.
        $deployment->unsetRelation('application');

        return serializeApiResponse($deployment);
    }

    #[OA\Get(
        summary: 'List',
        description: 'List currently running deployments',
        path: '/deployments',
        operationId: 'list-deployments',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Deployments'],
        responses: [
            new OA\Response(
                response: 200,
                description: 'Get all currently running deployments.',
                content: [

                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'array',
                            items: new OA\Items(ref: '#/components/schemas/ApplicationDeploymentQueue'),
                        )
                    ),
                ]),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
        ]
    )]
    public function deployments(Request $request)
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }
        $query = ApplicationDeploymentQueue::ownedByTeam((int) $teamId)->whereIn('status', ['in_progress', 'queued']);
        if (! app(AccessResolver::class)->coversWholeTeam($request->user(), $teamId)) {
            // application_id is a string column, so compare with string IDs of the applications the actor can see.
            $query->whereIn('application_id', Application::ownedByCurrentTeamAPI($teamId)->pluck('id')->map(fn ($id) => (string) $id));
        }
        $deployments_per_server = $query->get()->sortBy('id');
        $deployments_per_server = $deployments_per_server->map(function ($deployment) {
            return $this->removeSensitiveData($deployment);
        });

        return response()->json($deployments_per_server);
    }

    #[OA\Get(
        summary: 'Get',
        description: 'Get deployment by UUID.',
        path: '/deployments/{uuid}',
        operationId: 'get-deployment-by-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Deployments'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'Deployment UUID', schema: new OA\Schema(type: 'string')),
        ],
        responses: [
            new OA\Response(
                response: 200,
                description: 'Get deployment by UUID.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            ref: '#/components/schemas/ApplicationDeploymentQueue',
                        )
                    ),
                ]),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
            new OA\Response(
                response: 404,
                ref: '#/components/responses/404',
            ),
        ]
    )]
    public function deployment_by_uuid(Request $request)
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }
        $uuid = $request->route('uuid');
        if (! $uuid) {
            return response()->json(['message' => 'UUID is required.'], 400);
        }
        $deployment = ApplicationDeploymentQueue::where('deployment_uuid', $uuid)->first();
        if (! $deployment) {
            return response()->json(['message' => 'Deployment not found.'], 404);
        }
        $application = $deployment->application;
        if (! $application || data_get($application->team(), 'id') !== (int) $teamId) {
            return response()->json(['message' => 'Deployment not found.'], 404);
        }

        return response()->json($this->removeSensitiveData($deployment));
    }

    #[OA\Post(
        summary: 'Cancel',
        description: 'Cancel a deployment by UUID.',
        path: '/deployments/{uuid}/cancel',
        operationId: 'cancel-deployment-by-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Deployments'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'Deployment UUID', schema: new OA\Schema(type: 'string')),
        ],
        responses: [
            new OA\Response(
                response: 200,
                description: 'Deployment cancelled successfully.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'object',
                            properties: [
                                'message' => ['type' => 'string', 'example' => 'Deployment cancelled successfully.'],
                                'deployment_uuid' => ['type' => 'string', 'example' => 'cm37r6cqj000008jm0veg5tkm'],
                                'status' => ['type' => 'string', 'example' => 'cancelled-by-user'],
                            ]
                        )
                    ),
                ]),
            new OA\Response(
                response: 400,
                description: 'Deployment cannot be cancelled (already finished/failed/cancelled).',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'object',
                            properties: [
                                'message' => ['type' => 'string', 'example' => 'Deployment cannot be cancelled. Current status: finished'],
                            ]
                        )
                    ),
                ]),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 403,
                description: 'The token has no deploy permission, or the user has no access to the application. A deployment of another team returns 404.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'object',
                            properties: [
                                'message' => ['type' => 'string', 'example' => 'Missing required permissions: deploy'],
                            ]
                        )
                    ),
                ]),
            new OA\Response(
                response: 404,
                ref: '#/components/responses/404',
            ),
        ]
    )]
    public function cancel_deployment(Request $request)
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $uuid = $request->route('uuid');
        if (! $uuid) {
            return response()->json(['message' => 'UUID is required.'], 400);
        }

        // Find the deployment by UUID
        $deployment = ApplicationDeploymentQueue::where('deployment_uuid', $uuid)->first();
        if (! $deployment) {
            return response()->json(['message' => 'Deployment not found.'], 404);
        }

        // Include soft-deleted apps so in-flight deploys stay cancellable.
        $application = $deployment->application()->withTrashed()->first();
        if (! $application || data_get($application->team(), 'id') !== (int) $teamId) {
            return response()->json(['message' => 'Deployment not found.'], 404);
        }
        // For an actor limited by access grants, deployments of applications outside the grants do not exist.
        // Soft-deleted applications stay included so a deploy that runs during a delete can still be cancelled.
        if (! app(AccessResolver::class)->coversWholeTeam($request->user(), $teamId)) {
            $this->authorize('deploy', $application);
        }

        // Check if deployment can be cancelled (must be queued or in_progress)
        $cancellableStatuses = [
            ApplicationDeploymentStatus::QUEUED->value,
            ApplicationDeploymentStatus::IN_PROGRESS->value,
        ];

        if (! in_array($deployment->status, $cancellableStatuses, true)) {
            return response()->json([
                'message' => "Deployment cannot be cancelled. Current status: {$deployment->status}",
            ], 400);
        }

        // Perform the cancellation
        $cancelled = false;
        $deploymentServer = Server::whereTeamId($teamId)->find($deployment->server_id);

        try {
            // Mark deployment as cancelled
            $updated = ApplicationDeploymentQueue::whereKey($deployment->getKey())
                ->whereIn('status', $cancellableStatuses)
                ->update(['status' => ApplicationDeploymentStatus::CANCELLED_BY_USER->value, 'finished_at' => now()]);

            if ($updated !== 1) {
                $deployment->refresh();

                return response()->json([
                    'message' => "Deployment cannot be cancelled. Current status: {$deployment->status}",
                ], 400);
            }

            $deployment->status = ApplicationDeploymentStatus::CANCELLED_BY_USER->value;
            $cancelled = true;
            // The query update above fires no model event.
            $deployment->broadcastStatusChanged();

            try {
                // The query update above fires no model event.
                SyncGithubDeploymentJob::dispatchFor($deployment);
            } catch (Throwable $e) {
                \Log::warning("Failed to queue the GitHub deployment sync for cancelled deployment {$deployment->id}: {$e->getMessage()}");
            }

            try {
                $deployment->addLogEntry('Deployment cancelled by user via API.', 'stderr');
                CleanupCancelledDeployment::run($deployment, (int) $teamId);
            } catch (Throwable $e) {
                \Log::warning("Failed to clean up cancelled deployment {$deployment->id}: {$e->getMessage()}");
            }

            auditLog('api.deployment.cancelled', [
                'team_id' => $teamId,
                'deployment_uuid' => $deployment->deployment_uuid,
                'application_id' => $deployment->application_id,
                'application_uuid' => $application->uuid,
                'server_id' => $deployment->server_id,
            ]);

            return response()->json([
                'message' => 'Deployment cancelled successfully.',
                'deployment_uuid' => $deployment->deployment_uuid,
                'status' => $deployment->status,
            ]);
        } catch (Throwable $e) {
            return response()->json([
                'message' => 'Failed to cancel deployment: '.userErrorMessage($e),
            ], 500);
        } finally {
            if ($cancelled) {
                try {
                    next_after_cancel($deploymentServer, $application);
                } catch (Throwable $e) {
                    \Log::warning("Failed to advance deployment queue after cancelling deployment {$deployment->id}: {$e->getMessage()}");
                }
            }
        }
    }

    #[OA\Post(
        summary: 'Deploy',
        description: 'Deploy by tag or UUID using query parameters or a JSON body.',
        path: '/deploy',
        operationId: 'deploy-by-tag-or-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Deployments'],
        parameters: [
            new OA\Parameter(name: 'tag', in: 'query', description: 'Tag name(s). Comma separated list of at most 100 tags is also accepted.', schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'uuid', in: 'query', description: 'Resource UUID(s). Comma separated list of at most 100 UUIDs is also accepted.', schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'force', in: 'query', description: 'Force rebuild (without cache)', schema: new OA\Schema(type: 'boolean')),
            new OA\Parameter(name: 'pr', in: 'query', description: 'Pull Request Id for deploying specific PR builds. Cannot be used with tag parameter.', schema: new OA\Schema(type: 'integer', maximum: 2147483647)),
            new OA\Parameter(name: 'pull_request_id', in: 'query', description: 'Preview deployment identifier. Alias of pr.', schema: new OA\Schema(type: 'integer', maximum: 2147483647)),
            new OA\Parameter(name: 'docker_tag', in: 'query', description: 'Docker image tag for Docker Image preview deployments. Requires pull_request_id. Opening a preview or changing its tag also needs the write permission.', schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'cancel_previous', in: 'query', description: 'Cancel the older webhook, API, and MCP deployments of the same application, pull request, and server. `queued` cancels the ones that wait in the queue. `building` also stops the ones that are still building; a deployment that already started to replace containers always finishes. Manual, restart, and rollback deployments are never cancelled. Default: `none`.', schema: new OA\Schema(type: 'string', enum: ['none', 'queued', 'building'], default: 'none')),
        ],

        responses: [
            new OA\Response(
                response: 200,
                description: 'Get deployment(s) UUID\'s',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'object',
                            properties: [
                                'deployments' => new OA\Property(
                                    property: 'deployments',
                                    type: 'array',
                                    items: new OA\Items(
                                        type: 'object',
                                        properties: [
                                            'message' => ['type' => 'string'],
                                            'resource_uuid' => ['type' => 'string'],
                                            'deployment_uuid' => ['type' => 'string', 'description' => 'Application deployment. Poll it with GET /deployments/{uuid}.'],
                                            'activity_id' => ['type' => 'integer', 'description' => 'Service start. Poll it with GET /services/{uuid}/activities/{activity_id}.', 'example' => 1234],
                                        ]
                                    ),
                                ),
                            ],
                        )
                    ),
                ]),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),

        ]
    )]
    public function deploy(Request $request)
    {
        $teamId = getTeamIdFromToken();

        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $uuids = $request->input('uuid');
        $tags = $request->input('tag');
        $force = $request->boolean('force');
        $pullRequestId = $request->input('pull_request_id', $request->input('pr'));
        $pr = $pullRequestId ? max((int) $pullRequestId, 0) : 0;
        $dockerTag = $request->string('docker_tag')->trim()->value() ?: null;
        $cancelPrevious = CancelPreviousDeployments::tryFrom($request->string('cancel_previous', 'none')->trim()->lower()->value());

        if (! $cancelPrevious) {
            return response()->json(['message' => 'cancel_previous must be one of: none, queued, building.'], 400);
        }
        if ($pr > 2147483647) {
            return response()->json(['message' => 'pull_request_id must be between 1 and 2147483647.'], 400);
        }
        if ($uuids && $tags) {
            return response()->json(['message' => 'You can only use uuid or tag, not both.'], 400);
        }
        if ($tags && $pr) {
            return response()->json(['message' => 'You can only use tag or pr, not both.'], 400);
        }
        if (! ValidationPatterns::isValidDockerImageTag($dockerTag, allowVariables: false)) {
            return response()->json(['message' => 'docker_tag must be a valid Docker tag: letters, digits, underscores, periods, and dashes, at most 128 characters.'], 400);
        }
        if ($dockerTag && $pr === 0) {
            return response()->json(['message' => 'docker_tag requires pull_request_id.'], 400);
        }
        if ($dockerTag && $tags) {
            return response()->json(['message' => 'You can only use tag or docker_tag, not both.'], 400);
        }
        if ($tags) {
            return $this->by_tags($tags, $teamId, $force, $cancelPrevious);
        } elseif ($uuids) {
            return $this->by_uuids($uuids, $teamId, $force, $pr, $dockerTag, $cancelPrevious);
        }

        return response()->json(['message' => 'You must provide uuid or tag.'], 400);
    }

    private function by_uuids(string $uuid, int $teamId, bool $force = false, int $pr = 0, ?string $dockerTag = null, CancelPreviousDeployments $cancelPrevious = CancelPreviousDeployments::NONE)
    {
        // array_unique compares the values as text, so each distinct UUID stays.
        $uuids = collect(array_unique(array_filter(explode(',', $uuid))));

        if (count($uuids) === 0) {
            return response()->json(['message' => 'No UUIDs provided.'], 400);
        }
        if (count($uuids) > self::MAX_DEPLOY_TARGETS) {
            return response()->json(['message' => 'Too many UUIDs. Deploy at most '.self::MAX_DEPLOY_TARGETS.' resources in one request.'], 400);
        }
        $deployments = collect();
        $payload = collect();
        foreach ($uuids as $uuid) {
            $resource = getResourceByUuid($uuid, $teamId)
                ?? NodeWorkload::query()->where('uuid', $uuid)->where('team_id', $teamId)->first();
            // Cluster applications do not exist while Nodes are off.
            if ($resource instanceof NodeWorkload && ! nodesEnabled()) {
                $resource = null;
            }
            if ($resource instanceof NodeWorkload) {
                $result = $this->deployClusterWorkload($resource, $pr, $dockerTag);
                $deployments->push(array_filter(['message' => $result['message'], 'resource_uuid' => $uuid, 'deployment_uuid' => $result['deployment_uuid']]));

                continue;
            }
            if ($resource) {
                $dockerTagForResource = $dockerTag;
                $preview = null;
                if ($pr !== 0) {
                    if ($resource instanceof Application && $resource->build_pack === 'dockerimage') {
                        if (! auth()->user()?->can('deploy', $resource)) {
                            $deployments->push(['message' => 'Unauthorized to deploy this application.', 'resource_uuid' => $uuid]);

                            continue;
                        }
                        $preview = $resource->previews()->where('pull_request_id', $pr)->first();
                        $changesPreview = $dockerTag !== null && $dockerTag !== $preview?->docker_registry_image_tag;
                        if ($changesPreview && ! $this->canChangePreview($resource)) {
                            $deployments->push(['message' => 'Missing required permissions: write. Opening a preview or changing its docker tag needs the write permission.', 'resource_uuid' => $uuid]);

                            continue;
                        }
                        $preview = $this->upsertDockerImagePreview($resource, $pr, $dockerTag, $preview);
                        $dockerTagForResource = $preview?->docker_registry_image_tag;
                    } else {
                        $preview = $resource->previews()->where('pull_request_id', $pr)->first();
                    }
                    if (! $preview) {
                        $deployments->push(['message' => "Pull request {$pr} not found for this resource.", 'resource_uuid' => $uuid]);

                        continue;
                    }
                }
                $result = $this->deploy_resource($resource, $force, $pr, $dockerTagForResource, $preview?->git_type, $cancelPrevious);
                if (isset($result['status']) && $result['status'] === 429) {
                    return response()->json(['message' => $result['message']], 429)->header('Retry-After', 60);
                }
                $deployments->push(array_filter([
                    'message' => $result['message'],
                    'resource_uuid' => $uuid,
                    'deployment_uuid' => $result['deployment_uuid'],
                    'activity_id' => $result['activity_id'] ?? null,
                ], fn ($value) => $value !== null));
            }
        }
        if ($deployments->count() > 0) {
            $payload->put('deployments', $deployments->toArray());

            return response()->json(serializeApiResponse($payload->toArray()));
        }

        return response()->json(['message' => 'No resources found.'], 404);
    }

    public function by_tags(string $tags, int $team_id, bool $force = false, CancelPreviousDeployments $cancelPrevious = CancelPreviousDeployments::NONE)
    {
        // array_unique compares the values as text, so tags such as 1.0 and 1.00 both stay.
        $tags = collect(array_unique(array_filter(explode(',', $tags))));

        if (count($tags) === 0) {
            return response()->json(['message' => 'No TAGs provided.'], 400);
        }
        if (count($tags) > self::MAX_DEPLOY_TARGETS) {
            return response()->json(['message' => 'Too many tags. Deploy at most '.self::MAX_DEPLOY_TARGETS.' tags in one request.'], 400);
        }
        $message = collect([]);
        $deployments = collect();
        $payload = collect();
        foreach ($tags as $tag) {
            $found_tag = Tag::where(['name' => $tag, 'team_id' => $team_id])->first();
            if (! $found_tag) {
                // $message->push("Tag {$tag} not found.");
                continue;
            }
            $applications = $found_tag->applications()->whereRelation('environment.project', 'team_id', $team_id)->get();
            $services = $found_tag->services()->whereRelation('environment.project', 'team_id', $team_id)->get();
            [$clusterWorkloads, $clusterStacks] = $this->taggedClusterResources($found_tag, $team_id);
            if ($applications->count() === 0 && $services->count() === 0 && $clusterWorkloads->isEmpty() && $clusterStacks->isEmpty()) {
                $message->push("No resources found for tag {$tag}.");

                continue;
            }
            foreach ($applications as $resource) {
                $result = $this->deploy_resource($resource, $force, cancelPrevious: $cancelPrevious);
                if (isset($result['status']) && $result['status'] === 429) {
                    return response()->json(['message' => $result['message']], 429)->header('Retry-After', 60);
                }
                ['message' => $return_message, 'deployment_uuid' => $deployment_uuid] = $result;
                if ($deployment_uuid) {
                    $deployments->push(['resource_uuid' => $resource->uuid, 'deployment_uuid' => $deployment_uuid]);
                }
                $message = $message->merge($return_message);
            }
            foreach ($services as $resource) {
                $result = $this->deploy_resource($resource, $force);
                if ($result['activity_id'] ?? null) {
                    $deployments->push(['resource_uuid' => $resource->uuid, 'activity_id' => $result['activity_id']]);
                }
                $message = $message->merge($result['message']);
            }
            foreach ($clusterWorkloads as $workload) {
                $result = $this->deployClusterWorkload($workload, 0, null);
                if ($result['deployment_uuid'] !== null) {
                    $deployments->push(['resource_uuid' => $workload->uuid, 'deployment_uuid' => $result['deployment_uuid']]);
                }
                $message->push($result['message']);
            }
            foreach ($clusterStacks as $stack) {
                $message->push($this->deployClusterStack($stack));
            }
        }
        if ($message->count() > 0) {
            $payload->put('message', $message->toArray());
            if ($deployments->count() > 0) {
                $payload->put('details', $deployments->toArray());
            }

            return response()->json(serializeApiResponse($payload->toArray()));
        }

        return response()->json(['message' => 'No resources found with this tag.'], 404);
    }

    /**
     * The cluster applications, databases, and stacks of a tag, like the Deploy button of the Tags page:
     * a tagged service of a stack deploys its stack. Empty while Nodes are off.
     *
     * @return array{0: Collection<int, NodeWorkload>, 1: Collection<int, NodeStack>}
     */
    private function taggedClusterResources(Tag $tag, int $teamId): array
    {
        if (! nodesEnabled()) {
            return [collect(), collect()];
        }
        $stacks = $tag->nodeStacks()->where('node_stacks.team_id', $teamId)->get()->keyBy('id');
        $workloads = $tag->nodeWorkloads()->where('node_workloads.team_id', $teamId)->whereNull('preview_of_id')->get();
        $workloads->whereNotNull('node_stack_id')->each(function (NodeWorkload $workload) use ($stacks): void {
            if (! $stacks->has($workload->node_stack_id) && $workload->stack !== null) {
                $stacks->put($workload->node_stack_id, $workload->stack);
            }
        });

        return [$workloads->whereNull('node_stack_id')->values(), $stacks->values()];
    }

    private function deployClusterStack(NodeStack $stack): string
    {
        try {
            $this->authorize('deploy', $stack);
        } catch (AuthorizationException) {
            return "Unauthorized to deploy the stack {$stack->name}.";
        }
        try {
            DeployNodeStack::run($stack, auth()->user());
        } catch (Throwable $exception) {
            return "{$stack->name}: {$exception->getMessage()}";
        }

        return "Deployment of {$stack->name} queued.";
    }

    public function deploy_resource($resource, bool $force = false, int $pr = 0, ?string $dockerTag = null, ?string $gitType = null, CancelPreviousDeployments $cancelPrevious = CancelPreviousDeployments::NONE): array
    {
        $message = null;
        $deployment_uuid = null;
        if (gettype($resource) !== 'object') {
            return ['message' => "Resource ($resource) not found.", 'deployment_uuid' => $deployment_uuid];
        }
        switch ($resource?->getMorphClass()) {
            case Application::class:
                // Check authorization for application deployment
                try {
                    $this->authorize('deploy', $resource);
                } catch (AuthorizationException $e) {
                    return ['message' => 'Unauthorized to deploy this application.', 'deployment_uuid' => null];
                }
                if ($dockerTag !== null && $resource->build_pack !== 'dockerimage') {
                    return ['message' => 'docker_tag can only be used with Docker Image applications.', 'deployment_uuid' => null];
                }
                $deployment_uuid = new_public_id();
                try {
                    $result = queue_application_deployment(
                        application: $resource,
                        deployment_uuid: $deployment_uuid,
                        force_rebuild: $force,
                        pull_request_id: $pr,
                        is_api: true,
                        git_type: $gitType,
                        docker_registry_image_tag: $dockerTag,
                        cancel_previous: $cancelPrevious,
                    );
                } catch (AuthorizationException $e) {
                    return ['message' => $e->getMessage(), 'deployment_uuid' => null];
                }
                if ($result['status'] === 'queue_full') {
                    return ['message' => $result['message'], 'deployment_uuid' => null, 'status' => 429];
                } elseif ($result['status'] === 'skipped') {
                    $message = $result['message'];
                    $deployment_uuid = $result['deployment_uuid'];
                } else {
                    $message = "Application {$resource->name} deployment queued.";
                    auditLog('api.deployment.triggered', [
                        'resource_type' => 'application',
                        'application_uuid' => $resource->uuid,
                        'application_name' => $resource->name,
                        'deployment_uuid' => $deployment_uuid,
                        'force_rebuild' => $force,
                        'pull_request_id' => $pr,
                    ]);
                }
                break;
            case Service::class:
                // Check authorization for service deployment
                try {
                    $this->authorize('deploy', $resource);
                } catch (AuthorizationException $e) {
                    return ['message' => 'Unauthorized to deploy this service.', 'deployment_uuid' => null];
                }
                if ($resource->isStarting()) {
                    return ['message' => 'There is a deployment in progress.', 'deployment_uuid' => null];
                }
                $activity = StartService::run($resource, pullLatestImages: true);
                auditLog('api.service.deployed', [
                    'team_id' => $resource->team()?->id,
                    'service_uuid' => $resource->uuid,
                    'service_name' => $resource->name,
                    'activity_id' => $activity->id,
                ]);

                return [
                    'message' => "Service {$resource->name} started. It could take a while, be patient.",
                    'deployment_uuid' => null,
                    'activity_id' => $activity->id,
                ];
            default:
                // Only standalone databases start here. A service database starts with its service.
                if (! in_array($resource::class, STANDALONE_DATABASE_MODELS, true)) {
                    return ['message' => 'Unauthorized to start this database.', 'deployment_uuid' => null];
                }
                try {
                    $this->authorize('deploy', $resource);
                } catch (AuthorizationException $e) {
                    return ['message' => 'Unauthorized to start this database.', 'deployment_uuid' => null];
                }
                $prerequisiteError = StartDatabase::prerequisiteError($resource);
                if ($prerequisiteError !== null) {
                    $message = $prerequisiteError;
                    break;
                }
                $reservation = StartDatabase::reserveOperation($resource);
                if ($reservation === null) {
                    $message = ResourceStartActivity::DATABASE_OPERATION_IN_PROGRESS_MESSAGE;
                    break;
                }
                StartDatabase::dispatchReserved(StartDatabase::class, $resource, $reservation);

                $resource->started_at ??= now();
                $resource->save();

                $message = "Database {$resource->name} started.";
                auditLog('api.database.started', [
                    'team_id' => $resource->team()?->id,
                    'database_uuid' => $resource->uuid,
                    'database_name' => $resource->name,
                    'database_type' => $resource->getMorphClass(),
                ]);
                break;
        }

        return ['message' => $message, 'deployment_uuid' => $deployment_uuid];
    }

    /**
     * Deploys a cluster application like its Deploy button: a Git application starts a build,
     * which deploys the built image; other workloads deploy their latest configuration.
     *
     * @return array{message: string, deployment_uuid: ?string}
     */
    private function deployClusterWorkload(NodeWorkload $workload, int $pr, ?string $dockerTag): array
    {
        try {
            $this->authorize('deploy', $workload);
        } catch (AuthorizationException) {
            return ['message' => 'Unauthorized to deploy this application.', 'deployment_uuid' => null];
        }
        if ($dockerTag !== null) {
            return ['message' => 'Cluster applications do not support docker_tag.', 'deployment_uuid' => null];
        }
        if ($pr !== 0) {
            return $this->deployClusterPreview($workload, $pr);
        }
        $nodes = $workload->nodes()->orderBy('nodes.id')->get();
        if ($nodes->isEmpty()) {
            return ['message' => 'This application is not placed on any server.', 'deployment_uuid' => null];
        }

        try {
            if ($workload->buildsFromSource()) {
                $build = StartNodeBuild::run($workload, auth()->user());
                if (! $build->wasRecentlyCreated) {
                    return ['message' => 'A build of this application is already running.', 'deployment_uuid' => $build->uuid];
                }
                $operationUuid = $build->uuid;
            } else {
                $revision = PrepareNodeWorkloadRevision::run($workload);
                // One replica at a time (decision 0042).
                $rollout = RollOutNodeWorkload::run($revision, RollOutNodeWorkload::placements($workload->id), auth()->user(), 'newer', (string) Str::uuid());
                $operationUuid = $rollout['operation']?->uuid;
                $queued = $rollout['queued'];
                if ($operationUuid === null) {
                    return ['message' => $queued ? "Application {$workload->name} deployment queued. It starts after the running operation." : 'This application already has an active operation.', 'deployment_uuid' => null];
                }
            }
        } catch (Throwable $exception) {
            return ['message' => $exception->getMessage(), 'deployment_uuid' => null];
        }

        auditLog('api.deployment.triggered', [
            'resource_type' => 'cluster-application',
            'workload_uuid' => $workload->uuid,
            'workload_name' => $workload->name,
            'deployment_uuid' => $operationUuid,
        ]);

        return ['message' => "Application {$workload->name} deployment queued.", 'deployment_uuid' => $operationUuid];
    }

    /**
     * Deploys a pull request like "Deploy" on the Previews tab (decision 0025): the caller trusts the pull
     * request, as in v4, so a pull request from a fork deploys too. A new preview needs the update level.
     *
     * @return array{message: string, deployment_uuid: ?string}
     */
    private function deployClusterPreview(NodeWorkload $workload, int $pr): array
    {
        try {
            ['build' => $build] = DeployNodePreview::run($workload, $pr, null, DeployNodePreview::manualRef($workload, $pr), requestedBy: auth()->user());
        } catch (AuthorizationException) {
            return ['message' => 'Unauthorized to create a preview of this application.', 'deployment_uuid' => null];
        } catch (Throwable $exception) {
            return ['message' => $exception->getMessage(), 'deployment_uuid' => null];
        }

        auditLog('api.deployment.triggered', [
            'resource_type' => 'cluster-application',
            'workload_uuid' => $workload->uuid,
            'workload_name' => $workload->name,
            'pull_request_id' => $pr,
            'deployment_uuid' => $build->uuid,
        ]);

        return [
            'message' => $build->wasRecentlyCreated
                ? "Preview of pull request #{$pr} of {$workload->name} queued."
                : "A build of pull request #{$pr} is already running.",
            'deployment_uuid' => $build->uuid,
        ];
    }

    /**
     * Opening a preview or changing its docker tag changes what runs, so it needs the write permission and the update policy, as in the UI.
     */
    private function canChangePreview(Application $application): bool
    {
        $user = auth()->user();

        return ($user->tokenCan('write') || $user->tokenCan('root')) && $user->can('update', $application);
    }

    private function upsertDockerImagePreview(Application $application, int $pullRequestId, ?string $dockerTag, ?ApplicationPreview $preview): ?ApplicationPreview
    {
        if (! $preview && $dockerTag === null) {
            return null;
        }

        if (! $preview) {
            $preview = ApplicationPreview::create([
                'application_id' => $application->id,
                'pull_request_id' => $pullRequestId,
                'pull_request_html_url' => '',
                'docker_registry_image_tag' => $dockerTag,
            ]);
            $preview->generate_preview_fqdn();

            return $preview;
        }

        if ($dockerTag !== null && $preview->docker_registry_image_tag !== $dockerTag) {
            $preview->docker_registry_image_tag = $dockerTag;
            $preview->save();
        }

        return $preview;
    }

    #[OA\Get(
        summary: 'List application deployments',
        description: 'List application deployments by using the app uuid',
        path: '/deployments/applications/{uuid}',
        operationId: 'list-deployments-by-app-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Deployments'],
        parameters: [
            new OA\Parameter(
                name: 'uuid',
                in: 'path',
                description: 'UUID of the application.',
                required: true,
                schema: new OA\Schema(
                    type: 'string',
                )
            ),
            new OA\Parameter(name: 'page', in: 'query', description: 'Page number. page and per_page take precedence over skip and take.', required: false, schema: new OA\Schema(type: 'integer', default: 1, minimum: 1)),
            new OA\Parameter(name: 'per_page', in: 'query', description: 'Items per page.', required: false, schema: new OA\Schema(type: 'integer', default: 10, minimum: 1, maximum: 100)),
            new OA\Parameter(
                name: 'skip',
                in: 'query',
                description: 'Number of records to skip. Deprecated: use page and per_page.',
                required: false,
                deprecated: true,
                schema: new OA\Schema(
                    type: 'integer',
                    minimum: 0,
                    default: 0,
                )
            ),
            new OA\Parameter(
                name: 'take',
                in: 'query',
                description: 'Number of records to take. Deprecated: use page and per_page.',
                required: false,
                deprecated: true,
                schema: new OA\Schema(
                    type: 'integer',
                    minimum: 1,
                    default: 10,
                )
            ),
        ],
        responses: [
            new OA\Response(
                response: 200,
                description: 'List application deployments by using the app uuid.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'object',
                            properties: [
                                new OA\Property(property: 'count', type: 'integer', description: 'Total number of deployments of the application.'),
                                new OA\Property(
                                    property: 'deployments',
                                    type: 'array',
                                    items: new OA\Items(ref: '#/components/schemas/ApplicationDeploymentQueue'),
                                ),
                            ],
                        )
                    ),
                ]),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
            new OA\Response(
                response: 404,
                ref: '#/components/responses/404',
            ),
        ]
    )]
    public function get_application_deployments(Request $request)
    {
        // page and per_page take precedence, so skip and take are validated only when neither is given.
        $usesPages = $request->filled('page') || $request->filled('per_page');
        $request->validate($usesPages ? apiPaginationRules() : [
            'skip' => ['nullable', 'integer', 'min:0'],
            'take' => ['nullable', 'integer', 'min:1'],
        ]);

        $app_uuid = $request->route('uuid', null);
        if ($usesPages) {
            $take = (int) ($request->query('per_page') ?: 10);
            $skip = ((int) ($request->query('page') ?: 1) - 1) * $take;
        } else {
            $skip = (int) ($request->query('skip') ?: 0);
            $take = (int) ($request->query('take') ?: 10);
        }

        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }
        if (is_null($app_uuid)) {
            return response()->json(['message' => 'Application uuid is required'], 400);
        }

        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $app_uuid)->first();

        if (is_null($application)) {
            return response()->json(['message' => 'Application not found.'], 404);
        }

        // Check authorization to view application deployments
        $this->authorize('view', $application);

        $deployments = $application->deployments($skip, $take);
        if (canReadResourceSecretsFromApi($application)) {
            $deployments['deployments']->each->makeVisible(['logs']);
        }

        return response()->json($deployments);
    }
}
