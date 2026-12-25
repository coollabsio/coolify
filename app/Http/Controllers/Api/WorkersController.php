<?php

namespace App\Http\Controllers\Api;

use App\Http\Controllers\Controller;
use App\Services\FailedJobs;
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
        $this->authorizeInstance('view');

        return response()->json($workers->status());
    }

    #[OA\Get(
        summary: 'List failed jobs',
        description: 'List the newest 100 background jobs that failed, newest first. Coolify deletes a failed job after one day. Requires a root-team token belonging to a root-team admin or owner.',
        path: '/workers/failed-jobs', operationId: 'list-failed-jobs',
        security: [['bearerAuth' => []]], tags: ['Settings'],
        responses: [
            new OA\Response(
                response: 200,
                description: 'The failed jobs.',
                content: new OA\JsonContent(
                    type: 'object',
                    required: ['failed_jobs'],
                    properties: [
                        new OA\Property(property: 'failed_jobs', type: 'array', items: new OA\Items(
                            type: 'object',
                            required: ['uuid', 'class', 'error', 'failed_at'],
                            properties: [
                                new OA\Property(property: 'uuid', type: 'string'),
                                new OA\Property(property: 'class', type: 'string'),
                                new OA\Property(property: 'error', type: 'string', description: 'The first line of the error.'),
                                new OA\Property(property: 'failed_at', type: 'integer', description: 'Unix seconds.'),
                            ],
                        )),
                    ],
                )),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'Forbidden.'),
        ]
    )]
    public function failedJobs(FailedJobs $failedJobs): JsonResponse
    {
        $this->authorizeInstance('view');

        return response()->json(['failed_jobs' => $failedJobs->latest()]);
    }

    #[OA\Post(
        summary: 'Retry a failed job',
        description: 'Queue a failed background job again and remove it from the list of failed jobs. Requires a root-team token belonging to a root-team admin or owner.',
        path: '/workers/failed-jobs/{uuid}/retry', operationId: 'retry-failed-job',
        security: [['bearerAuth' => []]], tags: ['Settings'],
        parameters: [new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'UUID of the failed job.', schema: new OA\Schema(type: 'string'))],
        responses: [
            new OA\Response(response: 200, description: 'The job is in the queue again.', content: new OA\JsonContent(type: 'object', properties: [new OA\Property(property: 'message', type: 'string')])),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'Forbidden.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, description: 'The job cannot run again.'),
        ]
    )]
    public function retryFailedJob(string $uuid, FailedJobs $failedJobs): JsonResponse
    {
        $this->authorizeInstance('update');
        if (! $failedJobs->retry($uuid, 'api')) {
            return response()->json(['message' => 'Failed job not found.'], 404);
        }

        return response()->json(['message' => 'The job is in the queue again.']);
    }

    #[OA\Delete(
        summary: 'Delete a failed job',
        description: 'Remove a job from the list of failed jobs. It does not run again. Requires a root-team token belonging to a root-team admin or owner.',
        path: '/workers/failed-jobs/{uuid}', operationId: 'delete-failed-job',
        security: [['bearerAuth' => []]], tags: ['Settings'],
        parameters: [new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'UUID of the failed job.', schema: new OA\Schema(type: 'string'))],
        responses: [
            new OA\Response(response: 200, description: 'The job was deleted.', content: new OA\JsonContent(type: 'object', properties: [new OA\Property(property: 'message', type: 'string')])),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'Forbidden.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
        ]
    )]
    public function deleteFailedJob(string $uuid, FailedJobs $failedJobs): JsonResponse
    {
        $this->authorizeInstance('update');
        if (! $failedJobs->delete($uuid, 'api')) {
            return response()->json(['message' => 'Failed job not found.'], 404);
        }

        return response()->json(['message' => 'Failed job deleted.']);
    }

    private function authorizeInstance(string $ability): void
    {
        $teamId = getTeamIdFromToken();
        abort_unless(! is_null($teamId) && (int) $teamId === 0, 403, 'Workers require a root-team API token.');
        $this->authorize($ability, instanceSettings());
    }
}
