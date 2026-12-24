<?php

namespace App\Http\Controllers\Api;

use App\Http\Controllers\Controller;
use App\Services\GoWorkers;
use Illuminate\Http\JsonResponse;
use OpenApi\Attributes as OA;

class WorkersController extends Controller
{
    #[OA\Get(
        summary: 'List Go workers',
        description: 'List the Go worker nodes of this Coolify instance with their pools and running jobs, and the sizes of the Go queues. Without a Go worker, `nodes` is empty and Horizon runs all jobs. Experimental. Requires a root-team token belonging to a root-team admin or owner.',
        path: '/workers', operationId: 'list-workers',
        security: [['bearerAuth' => []]], tags: ['Settings'],
        responses: [
            new OA\Response(
                response: 200,
                description: 'Go worker nodes and queues. All times are Unix seconds.',
                content: new OA\JsonContent(
                    type: 'object',
                    required: ['nodes', 'queues'],
                    properties: [
                        new OA\Property(property: 'nodes', type: 'array', items: new OA\Items(
                            type: 'object',
                            required: ['id', 'host', 'version', 'state', 'scheduler', 'started_at', 'seen_at', 'pools', 'jobs'],
                            properties: [
                                new OA\Property(property: 'id', type: 'string', description: 'Random for each worker process.'),
                                new OA\Property(property: 'host', type: 'string'),
                                new OA\Property(property: 'version', type: 'string'),
                                new OA\Property(property: 'state', type: 'string', enum: ['running', 'paused', 'stopping']),
                                new OA\Property(property: 'scheduler', type: 'boolean', description: 'Whether this process has the scheduler.'),
                                new OA\Property(property: 'started_at', type: 'integer'),
                                new OA\Property(property: 'seen_at', type: 'integer', description: 'Time of the last report. A node reports every 5 seconds.'),
                                new OA\Property(property: 'pools', type: 'array', items: new OA\Items(
                                    type: 'object',
                                    required: ['name', 'queues', 'slots', 'busy'],
                                    properties: [
                                        new OA\Property(property: 'name', type: 'string'),
                                        new OA\Property(property: 'queues', type: 'array', items: new OA\Items(type: 'string')),
                                        new OA\Property(property: 'slots', type: 'integer'),
                                        new OA\Property(property: 'busy', type: 'integer'),
                                    ],
                                )),
                                new OA\Property(property: 'jobs', type: 'array', items: new OA\Items(
                                    type: 'object',
                                    required: ['id', 'class', 'queue', 'attempt', 'started_at'],
                                    properties: [
                                        new OA\Property(property: 'id', type: 'string'),
                                        new OA\Property(property: 'class', type: 'string'),
                                        new OA\Property(property: 'queue', type: 'string'),
                                        new OA\Property(property: 'attempt', type: 'integer'),
                                        new OA\Property(property: 'started_at', type: 'integer'),
                                    ],
                                )),
                            ],
                        )),
                        new OA\Property(property: 'queues', type: 'array', items: new OA\Items(
                            type: 'object',
                            required: ['name', 'waiting', 'delayed', 'running'],
                            properties: [
                                new OA\Property(property: 'name', type: 'string'),
                                new OA\Property(property: 'waiting', type: 'integer'),
                                new OA\Property(property: 'delayed', type: 'integer'),
                                new OA\Property(property: 'running', type: 'integer'),
                            ],
                        )),
                    ],
                )),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'Forbidden.'),
        ]
    )]
    public function index(GoWorkers $workers): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        abort_unless(! is_null($teamId) && (int) $teamId === 0, 403, 'Workers require a root-team API token.');
        $this->authorize('view', instanceSettings());

        return response()->json($workers->status());
    }
}
