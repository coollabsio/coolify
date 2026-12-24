<?php

namespace App\Http\Controllers\Api;

use App\Actions\Node\UpdateNodeWorkloadFiles;
use App\Http\Controllers\Api\Concerns\HandlesClusterResourcesApi;
use App\Http\Controllers\Controller;
use App\Models\NodeWorkload;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use OpenApi\Attributes as OA;

/**
 * The file mounts of a cluster application or database, and the custom configuration and init
 * scripts of a cluster database, like the File Mounts and Configuration pages. File contents can
 * contain secrets, so they need the sensitive access of the page. The next deploy applies a change.
 */
class ClusterFilesController extends Controller
{
    use HandlesClusterResourcesApi;

    #[OA\Get(
        summary: 'Get Files',
        description: 'The file mounts of a cluster application or database. A database also has `database_config` and `database_init_scripts`. Contents show only for a token that may read sensitive data.',
        path: '/cluster-applications/{uuid}/files',
        operationId: 'get-cluster-application-files',
        security: [['bearerAuth' => []]],
        tags: ['Cluster Applications'],
        parameters: [new OA\Parameter(name: 'uuid', in: 'path', description: 'UUID of the cluster application.', required: true, schema: new OA\Schema(type: 'string'))],
        responses: [
            new OA\Response(response: 200, description: 'The files.', content: new OA\JsonContent(ref: '#/components/schemas/ClusterFiles')),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
        ]
    )]
    #[OA\Get(
        summary: 'Get Files',
        description: 'The file mounts, the custom configuration file, and the init scripts of a cluster database. Contents show only for a token that may read sensitive data.',
        path: '/cluster-databases/{uuid}/files',
        operationId: 'get-cluster-database-files',
        security: [['bearerAuth' => []]],
        tags: ['Cluster Databases'],
        parameters: [new OA\Parameter(name: 'uuid', in: 'path', description: 'UUID of the cluster database.', required: true, schema: new OA\Schema(type: 'string'))],
        responses: [
            new OA\Response(response: 200, description: 'The files.', content: new OA\JsonContent(ref: '#/components/schemas/ClusterFiles')),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
        ]
    )]
    public function show(Request $request): JsonResponse
    {
        $workload = $this->kindWorkload($request);
        if ($workload instanceof JsonResponse) {
            return $workload;
        }
        $this->authorize('view', $workload);

        return response()->json($this->filesResponse($workload));
    }

    #[OA\Patch(
        summary: 'Update Files',
        description: 'Replace the file mounts of a cluster application. Each mount is a file that Coolify writes on the server and mounts into the container. The next deploy applies it. Needs a token that may read sensitive data.',
        path: '/cluster-applications/{uuid}/files',
        operationId: 'update-cluster-application-files',
        security: [['bearerAuth' => []]],
        tags: ['Cluster Applications'],
        parameters: [new OA\Parameter(name: 'uuid', in: 'path', description: 'UUID of the cluster application.', required: true, schema: new OA\Schema(type: 'string'))],
        requestBody: new OA\RequestBody(required: true, content: new OA\JsonContent(ref: '#/components/schemas/ClusterFilesRequest')),
        responses: [
            new OA\Response(response: 200, description: 'The saved files.', content: new OA\JsonContent(ref: '#/components/schemas/ClusterFiles')),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'The token may not read sensitive data.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ]
    )]
    #[OA\Patch(
        summary: 'Update Files',
        description: 'Replace the file mounts, the custom configuration file, or the init scripts (PostgreSQL only) of a cluster database. A field that is not in the request stays. The next deploy applies them. Needs a token that may read sensitive data.',
        path: '/cluster-databases/{uuid}/files',
        operationId: 'update-cluster-database-files',
        security: [['bearerAuth' => []]],
        tags: ['Cluster Databases'],
        parameters: [new OA\Parameter(name: 'uuid', in: 'path', description: 'UUID of the cluster database.', required: true, schema: new OA\Schema(type: 'string'))],
        requestBody: new OA\RequestBody(required: true, content: new OA\JsonContent(ref: '#/components/schemas/ClusterFilesRequest')),
        responses: [
            new OA\Response(response: 200, description: 'The saved files.', content: new OA\JsonContent(ref: '#/components/schemas/ClusterFiles')),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'The token may not read sensitive data.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ]
    )]
    public function update(Request $request): JsonResponse
    {
        $workload = $this->kindWorkload($request);
        if ($workload instanceof JsonResponse) {
            return $workload;
        }
        $this->authorize('update', $workload);
        // The request replaces contents that the token could not read otherwise, like the page needs viewSensitive.
        if (! $this->canReadClusterSecrets($workload)) {
            return response()->json(['message' => 'Changing files needs a token with the root or read:sensitive permission.'], 403);
        }
        $fields = $workload->isDatabase() ? UpdateNodeWorkloadFiles::KEYS : ['file_mounts'];
        $invalid = $this->validateRequest($request, array_fill_keys($fields, 'sometimes'));
        if ($invalid !== null) {
            return $invalid;
        }

        return $this->runClusterAction(fn (): JsonResponse => response()->json(
            $this->filesResponse(UpdateNodeWorkloadFiles::run($workload, $request->only($fields), $request->user()))
        ));
    }

    /** @return array<string, mixed> */
    private function filesResponse(NodeWorkload $workload): array
    {
        $sensitive = $this->canReadClusterSecrets($workload);
        $mounts = collect($workload->file_mounts ?? [])->map(fn (array $mount): array => [
            'path' => $mount['path'],
            'mode' => filled($mount['mode'] ?? null) ? $mount['mode'] : null,
            'content' => $sensitive ? $mount['content'] : null,
        ])->values()->all();
        if (! $workload->isDatabase()) {
            return ['file_mounts' => $mounts];
        }

        return [
            'file_mounts' => $mounts,
            'database_config' => $sensitive ? $workload->database_config : null,
            'database_init_scripts' => collect($workload->database_init_scripts ?? [])->map(fn (array $script): array => [
                'filename' => $script['filename'],
                'content' => $sensitive ? $script['content'] : null,
            ])->values()->all(),
        ];
    }
}
