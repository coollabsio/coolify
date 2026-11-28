<?php

namespace App\Http\Controllers\Api;

use App\Actions\Node\ImportNodeDatabase;
use App\Actions\Node\StageNodeDatabaseUpload;
use App\Http\Controllers\Api\Concerns\HandlesClusterResourcesApi;
use App\Http\Controllers\Api\Concerns\RequiresDeployAbility;
use App\Http\Controllers\Controller;
use App\Models\S3Storage;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\Rule;
use OpenApi\Attributes as OA;
use RuntimeException;

/**
 * Import from a file into a cluster database (decision 0034), like the v4 database import API:
 * upload a file (in chunks or as one request), start the import from the upload or from a file
 * in team S3, and read its state.
 */
class ClusterDatabaseImportsController extends Controller
{
    use HandlesClusterResourcesApi;
    use RequiresDeployAbility;

    #[OA\Post(
        summary: 'Upload Import File',
        description: 'Upload a backup file for an import, as one request or in chunks of the v4 chunk upload (send `dzuuid` equal to `upload_id`, `dzchunkindex`, `dztotalfilesize`, `dzchunkbyteoffset`). At most 10 GiB. A new upload replaces the earlier upload of the database.',
        path: '/cluster-databases/{uuid}/imports/uploads',
        operationId: 'upload-cluster-database-import',
        security: [['bearerAuth' => []]],
        tags: ['Cluster Databases'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', description: 'UUID of the cluster database.', required: true, schema: new OA\Schema(type: 'string')),
        ],
        requestBody: new OA\RequestBody(required: true, content: new OA\MediaType(mediaType: 'multipart/form-data', schema: new OA\Schema(
            required: ['upload_id', 'file'],
            properties: [
                new OA\Property(property: 'upload_id', type: 'string', format: 'uuid'),
                new OA\Property(property: 'file', type: 'string', format: 'binary'),
            ],
        ))),
        responses: [
            new OA\Response(response: 200, description: 'A chunk was received.'),
            new OA\Response(response: 201, description: 'The file was uploaded and checked.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, ref: '#/components/responses/403'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ]
    )]
    public function upload(Request $request): JsonResponse
    {
        $workload = $this->clusterWorkload($request, 'database');
        if ($workload === null) {
            return response()->json(['message' => 'Cluster database not found.'], 404);
        }
        $this->authorize('update', $workload);
        $validator = Validator::make($request->all(), ['upload_id' => ['required', 'uuid'], 'file' => ['required', 'file']]);
        if ($validator->fails()) {
            return response()->json(['message' => 'Validation failed.', 'errors' => $validator->errors()], 422);
        }
        $uploadId = $request->string('upload_id')->value();
        if ($request->filled('dzuuid') && $request->string('dzuuid')->value() !== $uploadId) {
            return response()->json(['message' => 'Validation failed.', 'errors' => ['dzuuid' => ['dzuuid must be the upload_id.']]], 422);
        }
        try {
            $result = StageNodeDatabaseUpload::receive($request, $workload, $uploadId, $request->user());
        } catch (RuntimeException $exception) {
            $status = $exception->getCode();

            return response()->json(['message' => $exception->getMessage()], $status >= 400 && $status < 600 ? $status : 422);
        }
        if (! $result['done']) {
            return response()->json(['upload_id' => $uploadId, 'done' => $result['percentage'], 'status' => true]);
        }

        return response()->json([
            'upload_id' => $uploadId,
            'filename' => $result['upload']['filename'] ?? null,
            'size' => $result['upload']['size'] ?? null,
            'compression' => $result['upload']['compression'] ?? null,
            'format' => $result['upload']['format'] ?? null,
        ], 201);
    }

    #[OA\Post(
        summary: 'Import Backup',
        description: 'Restore an uploaded file or a file in an S3 storage of the team into the database. Needs a token with the deploy permission.',
        path: '/cluster-databases/{uuid}/imports',
        operationId: 'create-cluster-database-import',
        security: [['bearerAuth' => []]],
        tags: ['Cluster Databases'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', description: 'UUID of the cluster database.', required: true, schema: new OA\Schema(type: 'string')),
        ],
        requestBody: new OA\RequestBody(required: true, content: new OA\JsonContent(
            required: ['source'],
            properties: [
                new OA\Property(property: 'source', type: 'string', enum: ['upload', 's3']),
                new OA\Property(property: 'upload_id', type: 'string', format: 'uuid'),
                new OA\Property(property: 's3_storage_uuid', type: 'string'),
                new OA\Property(property: 'path', type: 'string', description: 'The key of the file in the S3 storage.'),
                new OA\Property(property: 'dump_all', type: 'boolean', description: 'The file holds every database.'),
            ],
        )),
        responses: [
            new OA\Response(response: 202, description: 'The import was queued.'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, ref: '#/components/responses/403'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ]
    )]
    public function store(Request $request): JsonResponse
    {
        $workload = $this->clusterWorkload($request, 'database');
        if ($workload === null) {
            return response()->json(['message' => 'Cluster database not found.'], 404);
        }
        $this->authorize('update', $workload);
        $payload = $request->json()->all() ?: $request->request->all();
        $allowed = ['source', 'upload_id', 's3_storage_uuid', 'path', 'dump_all'];
        $validator = Validator::make($payload, [
            'source' => ['required', Rule::in(['upload', 's3'])],
            'upload_id' => ['required_if:source,upload', 'prohibited_unless:source,upload', 'uuid'],
            's3_storage_uuid' => ['required_if:source,s3', 'prohibited_unless:source,s3', 'string'],
            'path' => ['required_if:source,s3', 'prohibited_unless:source,s3', 'string', 'max:1024'],
            'dump_all' => ['sometimes', 'boolean'],
        ]);
        $extraFields = array_diff(array_keys($payload), $allowed);
        if ($validator->fails() || $extraFields !== []) {
            $errors = $validator->errors();
            foreach ($extraFields as $field) {
                $errors->add($field, 'This field is not allowed.');
            }

            return response()->json(['message' => 'Validation failed.', 'errors' => $errors], 422);
        }
        if ($response = $this->deployAbilityForbiddenResponse($request, 'An import runs the restore command in the database container, so it needs a token with the deploy permission.')) {
            return $response;
        }
        $source = ['type' => (string) $payload['source'], 'dump_all' => (bool) ($payload['dump_all'] ?? false)];
        if ($source['type'] === 'upload') {
            $source['upload_id'] = (string) $payload['upload_id'];
        } else {
            $s3 = S3Storage::query()->where('team_id', $workload->team_id)->where('uuid', (string) $payload['s3_storage_uuid'])->first();
            if ($s3 === null) {
                return response()->json(['message' => 'S3 storage not found.'], 404);
            }
            $source['s3_storage_id'] = $s3->id;
            $source['path'] = (string) $payload['path'];
        }

        return $this->runClusterAction(function () use ($request, $workload, $source): JsonResponse {
            $importId = ImportNodeDatabase::queue($workload, $source, $request->user());
            auditLog('api.database.import_started', [
                'team_id' => $workload->team_id,
                'database_uuid' => $workload->uuid,
                'database_name' => $workload->name,
                'source' => $source['type'],
                'import_id' => $importId,
            ]);
            $url = route('api.cluster-databases.imports.show', ['uuid' => $workload->uuid, 'import_id' => $importId], false);

            return response()->json(['id' => $importId, 'status' => 'queued', 'message' => 'Database import queued.', 'status_url' => $url], 202)->header('Location', $url);
        });
    }

    #[OA\Get(
        summary: 'Get Import',
        description: 'The state of an import: queued, running, succeeded, or failed. The state stays for 24 hours.',
        path: '/cluster-databases/{uuid}/imports/{import_id}',
        operationId: 'get-cluster-database-import',
        security: [['bearerAuth' => []]],
        tags: ['Cluster Databases'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', description: 'UUID of the cluster database.', required: true, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'import_id', in: 'path', description: 'ID of the import.', required: true, schema: new OA\Schema(type: 'string', format: 'uuid')),
        ],
        responses: [
            new OA\Response(response: 200, description: 'The import.', content: new OA\JsonContent(properties: [
                new OA\Property(property: 'id', type: 'string'),
                new OA\Property(property: 'status', type: 'string', enum: ['queued', 'running', 'succeeded', 'failed']),
                new OA\Property(property: 'source', type: 'string'),
                new OA\Property(property: 'bytes_done', type: 'integer'),
                new OA\Property(property: 'bytes_total', type: 'integer'),
                new OA\Property(property: 'error', type: 'string', nullable: true),
                new OA\Property(property: 'updated_at', type: 'string', format: 'date-time'),
            ])),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
        ]
    )]
    public function show(Request $request): JsonResponse
    {
        $workload = $this->clusterWorkload($request, 'database');
        if ($workload === null) {
            return response()->json(['message' => 'Cluster database not found.'], 404);
        }
        $this->authorize('view', $workload);
        $state = ImportNodeDatabase::state($workload);
        if (($state['import_id'] ?? null) !== (string) $request->route('import_id')) {
            return response()->json(['message' => 'Database import not found.'], 404);
        }

        return response()->json([
            'id' => $state['import_id'],
            'status' => $state['state'] ?? null,
            'source' => $state['source'] ?? null,
            'bytes_done' => (int) ($state['bytes_done'] ?? 0),
            'bytes_total' => (int) ($state['bytes_total'] ?? 0),
            'error' => $request->user()->can('update', $workload) ? ($state['error'] ?? null) : null,
            'updated_at' => $state['updated_at'] ?? null,
        ]);
    }
}
