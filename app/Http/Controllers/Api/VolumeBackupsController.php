<?php

namespace App\Http\Controllers\Api;

use App\Actions\Shared\DeleteScheduledVolumeBackup;
use App\Actions\VolumeBackup\SaveVolumeBackupSchedule;
use App\Http\Controllers\Api\Concerns\RequiresDeployAbility;
use App\Http\Controllers\Controller;
use App\Jobs\VolumeBackupJob;
use App\Models\Application;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\S3Storage;
use App\Models\ScheduledVolumeBackup;
use App\Models\ScheduledVolumeBackupExecution;
use App\Models\Service;
use App\Services\Security\SensitiveDataRedactor;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Collection;
use Illuminate\Support\MessageBag;
use OpenApi\Attributes as OA;
use RuntimeException;

#[OA\Schema(
    schema: 'VolumeBackupScheduleRequest',
    required: ['frequency'],
    properties: [
        new OA\Property(property: 'frequency', type: 'string', maxLength: 255, example: '0 2 * * *'),
        new OA\Property(property: 'enabled', type: 'boolean', default: true),
        new OA\Property(property: 'save_s3', type: 'boolean', default: false),
        new OA\Property(property: 'disable_local_backup', type: 'boolean', default: false),
        new OA\Property(property: 'stop_during_backup', type: 'boolean', default: false, description: 'Stop the resource containers during the backup. Needs a token with the deploy permission.'),
        new OA\Property(property: 's3_storage_uuid', type: 'string', nullable: true, description: 'Primary S3 storage UUID. Sent without s3_storage_uuids, it selects this storage as the only destination.'),
        new OA\Property(property: 's3_storage_uuids', type: 'array', items: new OA\Items(type: 'string'), description: 'UUIDs of every S3 storage the backup is uploaded to. When s3_storage_uuid is also sent, it must be in this list and becomes the primary destination; otherwise the first entry is the primary destination. save_s3 requires at least one destination.'),
        new OA\Property(property: 'retention_amount_locally', type: 'integer', default: 7, minimum: 0, maximum: 10000),
        new OA\Property(property: 'retention_days_locally', type: 'integer', default: 0, maximum: 2147483647, minimum: 0),
        new OA\Property(property: 'retention_max_storage_locally', type: 'number', format: 'float', default: 0, maximum: 9999999999, minimum: 0),
        new OA\Property(property: 'retention_amount_s3', type: 'integer', default: 7, minimum: 0, maximum: 10000),
        new OA\Property(property: 'retention_days_s3', type: 'integer', default: 0, maximum: 2147483647, minimum: 0),
        new OA\Property(property: 'retention_max_storage_s3', type: 'number', format: 'float', default: 0, maximum: 9999999999, minimum: 0),
        new OA\Property(property: 'timeout', type: 'integer', default: ScheduledVolumeBackup::DEFAULT_TIMEOUT, minimum: 60, maximum: 36000),
        new OA\Property(property: 'missing_backup_notification_days', type: 'integer', description: 'Alert after this many days without an execution; 0 disables alerts', default: 0, minimum: 0, maximum: 365),
    ],
    type: 'object',
    additionalProperties: false,
)]
#[OA\Schema(
    schema: 'VolumeBackupScheduleResponse',
    required: ['uuid', 'storage_uuid', 'storage_type', 'frequency', 'enabled', 'save_s3', 'disable_local_backup', 'stop_during_backup', 'retention_amount_locally', 'retention_days_locally', 'retention_max_storage_locally', 'retention_amount_s3', 'retention_days_s3', 'retention_max_storage_s3', 'timeout', 'missing_backup_notification_days'],
    properties: [
        new OA\Property(property: 'uuid', type: 'string'),
        new OA\Property(property: 'message', type: 'string', description: 'Only in the response of a create or replace.'),
        new OA\Property(property: 'storage_uuid', type: 'string'),
        new OA\Property(property: 'storage_type', type: 'string', enum: ['persistent', 'directory']),
        new OA\Property(property: 'frequency', type: 'string'),
        new OA\Property(property: 'enabled', type: 'boolean'),
        new OA\Property(property: 'save_s3', type: 'boolean'),
        new OA\Property(property: 'disable_local_backup', type: 'boolean'),
        new OA\Property(property: 'stop_during_backup', type: 'boolean'),
        new OA\Property(property: 's3_storage_uuid', type: 'string', nullable: true, description: 'Primary S3 destination.'),
        new OA\Property(property: 's3_storage_uuids', type: 'array', items: new OA\Items(type: 'string'), description: 'Every S3 destination, primary first.'),
        new OA\Property(property: 'retention_amount_locally', type: 'integer'),
        new OA\Property(property: 'retention_days_locally', type: 'integer'),
        new OA\Property(property: 'retention_max_storage_locally', type: 'number', format: 'float'),
        new OA\Property(property: 'retention_amount_s3', type: 'integer'),
        new OA\Property(property: 'retention_days_s3', type: 'integer'),
        new OA\Property(property: 'retention_max_storage_s3', type: 'number', format: 'float'),
        new OA\Property(property: 'timeout', type: 'integer'),
        new OA\Property(property: 'missing_backup_notification_days', type: 'integer'),
    ],
    type: 'object',
)]
#[OA\Schema(
    schema: 'VolumeBackupExecutionList',
    required: ['uuid', 'storage_uuid', 'message_included', 'executions', 'page', 'per_page', 'total'],
    properties: [
        new OA\Property(property: 'uuid', type: 'string', description: 'Backup schedule UUID.'),
        new OA\Property(property: 'storage_uuid', type: 'string'),
        new OA\Property(property: 'message_included', type: 'boolean'),
        new OA\Property(property: 'executions', type: 'array', items: new OA\Items(
            required: ['uuid', 'status', 'size', 'filename', 's3_uploaded', 'local_storage_deleted', 's3_storage_deleted', 'created_at', 'finished_at'],
            properties: [
                new OA\Property(property: 'uuid', type: 'string'),
                new OA\Property(property: 'status', type: 'string', enum: ['running', 'success', 'failed']),
                new OA\Property(property: 'size', type: 'integer', nullable: true),
                new OA\Property(property: 'filename', type: 'string', nullable: true),
                new OA\Property(property: 's3_uploaded', type: 'boolean', nullable: true),
                new OA\Property(property: 'local_storage_deleted', type: 'boolean'),
                new OA\Property(property: 's3_storage_deleted', type: 'boolean'),
                new OA\Property(property: 'created_at', type: 'string', format: 'date-time'),
                new OA\Property(property: 'finished_at', type: 'string', format: 'date-time', nullable: true),
                new OA\Property(property: 'message', type: 'string', nullable: true, description: 'Only with read:sensitive or root.'),
            ],
            type: 'object',
        )),
        new OA\Property(property: 'page', type: 'integer'),
        new OA\Property(property: 'per_page', type: 'integer'),
        new OA\Property(property: 'total', type: 'integer'),
    ],
    type: 'object',
)]
class VolumeBackupsController extends Controller
{
    use RequiresDeployAbility;

    #[OA\Put(
        summary: 'Set application storage backup schedule',
        description: 'Create or replace the backup schedule for an application persistent volume or directory storage. A schedule with stop_during_backup needs a token with the deploy permission.',
        path: '/applications/{uuid}/storages/{storage_uuid}/backups',
        operationId: 'set-application-storage-backup-schedule',
        security: [['bearerAuth' => []]],
        requestBody: new OA\RequestBody(required: true, content: new OA\JsonContent(ref: '#/components/schemas/VolumeBackupScheduleRequest')),
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'UUID of the application.', schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'storage_uuid', in: 'path', required: true, description: 'UUID of the persistent volume or directory storage.', schema: new OA\Schema(type: 'string')),
        ],
        responses: [
            new OA\Response(response: 200, description: 'Backup schedule replaced.', content: new OA\JsonContent(ref: '#/components/schemas/VolumeBackupScheduleResponse')),
            new OA\Response(response: 201, description: 'Backup schedule created.', content: new OA\JsonContent(ref: '#/components/schemas/VolumeBackupScheduleResponse')),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'Forbidden, or the token needs the deploy permission for stop_during_backup.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ],
    )]
    #[OA\Put(
        summary: 'Set database storage backup schedule',
        description: 'Create or replace the backup schedule for a database persistent volume or directory storage. A schedule with stop_during_backup needs a token with the deploy permission.',
        path: '/databases/{uuid}/storages/{storage_uuid}/backups',
        operationId: 'set-database-storage-backup-schedule',
        security: [['bearerAuth' => []]],
        requestBody: new OA\RequestBody(required: true, content: new OA\JsonContent(ref: '#/components/schemas/VolumeBackupScheduleRequest')),
        tags: ['Databases'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'UUID of the database.', schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'storage_uuid', in: 'path', required: true, description: 'UUID of the persistent volume or directory storage.', schema: new OA\Schema(type: 'string')),
        ],
        responses: [
            new OA\Response(response: 200, description: 'Backup schedule replaced.', content: new OA\JsonContent(ref: '#/components/schemas/VolumeBackupScheduleResponse')),
            new OA\Response(response: 201, description: 'Backup schedule created.', content: new OA\JsonContent(ref: '#/components/schemas/VolumeBackupScheduleResponse')),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'Forbidden, or the token needs the deploy permission for stop_during_backup.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ],
    )]
    #[OA\Put(
        summary: 'Set service storage backup schedule',
        description: 'Create or replace the backup schedule for a service persistent volume or directory storage. A schedule with stop_during_backup needs a token with the deploy permission.',
        path: '/services/{uuid}/storages/{storage_uuid}/backups',
        operationId: 'set-service-storage-backup-schedule',
        security: [['bearerAuth' => []]],
        requestBody: new OA\RequestBody(required: true, content: new OA\JsonContent(ref: '#/components/schemas/VolumeBackupScheduleRequest')),
        tags: ['Services'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'UUID of the service.', schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'storage_uuid', in: 'path', required: true, description: 'UUID of the persistent volume or directory storage.', schema: new OA\Schema(type: 'string')),
        ],
        responses: [
            new OA\Response(response: 200, description: 'Backup schedule replaced.', content: new OA\JsonContent(ref: '#/components/schemas/VolumeBackupScheduleResponse')),
            new OA\Response(response: 201, description: 'Backup schedule created.', content: new OA\JsonContent(ref: '#/components/schemas/VolumeBackupScheduleResponse')),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'Forbidden, or the token needs the deploy permission for stop_during_backup.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ],
    )]
    public function upsert(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $invalidRequest = validateIncomingRequest($request);
        if ($invalidRequest instanceof JsonResponse) {
            return $invalidRequest;
        }

        $resourceType = $request->route('resource_type');
        $resource = $this->findResource($resourceType, $request->route('uuid'), $teamId);
        if (! $resource) {
            return response()->json([
                'message' => match ($resourceType) {
                    'application' => 'Application not found.',
                    'database' => 'Database not found.',
                    'service' => 'Service not found.',
                    default => 'Resource not found.',
                },
            ], 404);
        }

        $this->authorize('manageBackups', $resource);

        if ($request->boolean('stop_during_backup')) {
            $forbidden = $this->deployAbilityForbiddenResponse($request, 'A backup that stops the containers needs a token with the deploy permission.');
            if ($forbidden) {
                return $forbidden;
            }
        }

        $storage = $this->findStorage($resource, $request->route('storage_uuid'));
        if (! $storage) {
            return response()->json(['message' => 'Storage not found.'], 404);
        }

        ['errors' => $errors, 's3Storages' => $s3Storages, 'saveToS3' => $saveToS3] = $this->validateUpsertRequest($request, $storage, $resource);

        if ($errors->isNotEmpty()) {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => $errors,
            ], 422);
        }

        return $this->persistSchedule($request, $storage, $teamId, $s3Storages, $saveToS3, $resourceType, $resource);
    }

    /**
     * @return array{errors: MessageBag, s3Storages: Collection<int, S3Storage>, saveToS3: bool}
     */
    private function validateUpsertRequest(
        Request $request,
        LocalPersistentVolume|LocalFileVolume $storage,
        Model $resource,
    ): array {
        $validator = customApiValidator($request->all(), [
            'frequency' => 'required|string|max:255',
            'enabled' => 'boolean',
            'save_s3' => 'boolean',
            'disable_local_backup' => 'boolean',
            'stop_during_backup' => 'boolean',
            's3_storage_uuid' => 'nullable|string',
            's3_storage_uuids' => 'array',
            's3_storage_uuids.*' => 'string|distinct',
            'retention_amount_locally' => 'integer|min:0|max:10000',
            'retention_days_locally' => 'integer|min:0|max:2147483647',
            'retention_max_storage_locally' => 'numeric|min:0|max:9999999999',
            'retention_amount_s3' => 'integer|min:0|max:10000',
            'retention_days_s3' => 'integer|min:0|max:2147483647',
            'retention_max_storage_s3' => 'numeric|min:0|max:9999999999',
            'timeout' => 'integer|min:60|max:36000',
            'missing_backup_notification_days' => 'integer|min:0|max:365',
        ]);
        $errors = $validator->errors();
        $allowedFields = [
            'frequency',
            'enabled',
            'save_s3',
            'disable_local_backup',
            'stop_during_backup',
            's3_storage_uuid',
            's3_storage_uuids',
            'retention_amount_locally',
            'retention_days_locally',
            'retention_max_storage_locally',
            'retention_amount_s3',
            'retention_days_s3',
            'retention_max_storage_s3',
            'timeout',
            'missing_backup_notification_days',
        ];

        foreach (array_diff(array_keys($request->all()), $allowedFields) as $field) {
            $errors->add($field, 'This field is not allowed.');
        }

        if (! $errors->has('frequency') && ! validate_cron_expression($request->string('frequency')->toString())) {
            $errors->add('frequency', 'The frequency must be a valid cron or human expression.');
        }

        $saveToS3 = $request->boolean('save_s3');
        if ($request->boolean('disable_local_backup') && ! $saveToS3) {
            $errors->add('disable_local_backup', 'Local backups can only be disabled when S3 backups are enabled.');
        }

        $s3Storages = collect();
        if ($saveToS3 && ! $errors->hasAny(['s3_storage_uuid', 's3_storage_uuids', 's3_storage_uuids.*'])) {
            $hasList = $request->has('s3_storage_uuids');
            $uuids = collect($hasList ? $request->input('s3_storage_uuids') : [$request->input('s3_storage_uuid')])->filter()->unique()->values();
            $primaryUuid = $request->input('s3_storage_uuid') ?? $uuids->first();

            $s3Storages = SaveVolumeBackupSchedule::selectableS3Storages($storage, $resource)
                ->whereIn('uuid', $uuids->all())
                ->get()
                ->sortBy(fn (S3Storage $s3Storage): int => $s3Storage->uuid === $primaryUuid ? 0 : 1)
                ->values();

            if ($hasList && filled($primaryUuid) && ! $uuids->contains($primaryUuid)) {
                $errors->add('s3_storage_uuid', 'The s3_storage_uuid must be one of the s3_storage_uuids.');
            } elseif ($uuids->isEmpty() || $s3Storages->count() !== $uuids->count()) {
                $errors->add($hasList ? 's3_storage_uuids' : 's3_storage_uuid', 'Select a usable S3 storage owned by your team.');
            }
        }

        if ($storage instanceof LocalFileVolume && (! $storage->is_directory || $storage->is_host_file)) {
            $errors->add('storage_uuid', 'Only directory file storages can be backed up.');
        }

        return [
            'errors' => $errors,
            's3Storages' => $s3Storages,
            'saveToS3' => $saveToS3,
        ];
    }

    private function persistSchedule(
        Request $request,
        LocalPersistentVolume|LocalFileVolume $storage,
        int|string $teamId,
        Collection $s3Storages,
        bool $saveToS3,
        string $resourceType,
        Model $resource,
    ): JsonResponse {
        $existing = $storage->scheduledBackups()->first();
        $newStorageIds = $existing ? $existing->newS3StorageIds($s3Storages->pluck('id'), $saveToS3) : $s3Storages->pluck('id');
        if ($newStorageIds->isNotEmpty()) {
            $this->authorize('useTeamCredentials', $resource);
        }

        $attributes = [
            'team_id' => $teamId,
            'frequency' => $request->string('frequency')->toString(),
            'enabled' => $request->boolean('enabled', true),
            'save_s3' => $saveToS3,
            'disable_local_backup' => $saveToS3 && $request->boolean('disable_local_backup'),
            'stop_during_backup' => $request->boolean('stop_during_backup'),
            's3_storage_id' => $s3Storages->first()?->id,
            'retention_amount_locally' => $request->integer('retention_amount_locally', 7),
            'retention_days_locally' => $request->integer('retention_days_locally'),
            'retention_max_storage_locally' => $request->float('retention_max_storage_locally'),
            'retention_amount_s3' => $request->integer('retention_amount_s3', 7),
            'retention_days_s3' => $request->integer('retention_days_s3'),
            'retention_max_storage_s3' => $request->float('retention_max_storage_s3'),
        ];
        if ($request->has('timeout')) {
            $attributes['timeout'] = $request->integer('timeout');
        }
        if ($request->has('missing_backup_notification_days')) {
            $attributes['missing_backup_notification_days'] = $request->integer('missing_backup_notification_days');
        }

        $backup = $storage->scheduledBackups()->updateOrCreate([], $attributes);
        $backup->syncS3Storages($s3Storages->pluck('id')->all());
        $created = $backup->wasRecentlyCreated;

        auditLog('api.volume_backup.schedule_set', [
            'team_id' => $teamId,
            'resource_type' => $resourceType,
            'resource_uuid' => $resource->uuid,
            'storage_uuid' => $storage->uuid,
            'backup_uuid' => $backup->uuid,
        ]);

        return response()->json([
            'message' => $created ? 'Storage backup schedule created.' : 'Storage backup schedule updated.',
            ...$this->responseData($backup, $storage, $s3Storages),
        ], $created ? 201 : 200);
    }

    #[OA\Get(
        summary: 'Get application storage backup schedule',
        description: 'Get the backup schedule of an application storage.',
        path: '/applications/{uuid}/storages/{storage_uuid}/backups',
        operationId: 'get-application-storage-backup-schedule',
        security: [['bearerAuth' => []]],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'storage_uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
        ],
        responses: [
            new OA\Response(response: 200, description: 'Backup schedule.', content: new OA\JsonContent(ref: '#/components/schemas/VolumeBackupScheduleResponse')),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'Forbidden.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
        ],
    )]
    #[OA\Get(
        summary: 'Get database storage backup schedule',
        description: 'Get the backup schedule of a database storage.',
        path: '/databases/{uuid}/storages/{storage_uuid}/backups',
        operationId: 'get-database-storage-backup-schedule',
        security: [['bearerAuth' => []]],
        tags: ['Databases'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'storage_uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
        ],
        responses: [
            new OA\Response(response: 200, description: 'Backup schedule.', content: new OA\JsonContent(ref: '#/components/schemas/VolumeBackupScheduleResponse')),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'Forbidden.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
        ],
    )]
    #[OA\Get(
        summary: 'Get service storage backup schedule',
        description: 'Get the backup schedule of a service storage.',
        path: '/services/{uuid}/storages/{storage_uuid}/backups',
        operationId: 'get-service-storage-backup-schedule',
        security: [['bearerAuth' => []]],
        tags: ['Services'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'storage_uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
        ],
        responses: [
            new OA\Response(response: 200, description: 'Backup schedule.', content: new OA\JsonContent(ref: '#/components/schemas/VolumeBackupScheduleResponse')),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'Forbidden.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
        ],
    )]
    public function show(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $resource = $this->findResource($request->route('resource_type'), $request->route('uuid'), $teamId);
        if (! $resource) {
            return response()->json(['message' => 'Resource not found.'], 404);
        }

        $this->authorize('view', $resource);

        $storage = $this->findStorage($resource, $request->route('storage_uuid'));
        if (! $storage) {
            return response()->json(['message' => 'Storage not found.'], 404);
        }

        $backup = $storage->scheduledBackups()->first();
        if (! $backup) {
            return response()->json(['message' => 'Storage backup schedule not found.'], 404);
        }

        return response()->json($this->responseData($backup, $storage, $backup->selectedS3Storages()));
    }

    #[OA\Delete(
        summary: 'Delete application storage backup schedule',
        description: 'Delete the backup schedule and, by default, its local and S3 archives for an application storage.',
        path: '/applications/{uuid}/storages/{storage_uuid}/backups',
        operationId: 'delete-application-storage-backup-schedule',
        security: [['bearerAuth' => []]],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'storage_uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'delete_local_archives', in: 'query', description: 'Also delete the backup archives on the server.', required: false, schema: new OA\Schema(type: 'boolean', default: true)),
            new OA\Parameter(name: 'delete_s3_archives', in: 'query', description: 'Also delete the backup archives on the S3 storages.', required: false, schema: new OA\Schema(type: 'boolean', default: true)),
        ],
        responses: [
            new OA\Response(response: 200, description: 'Backup schedule deleted.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'Forbidden.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 409, description: 'Backup or recovery operation is still running.'),
        ],
    )]
    #[OA\Delete(
        summary: 'Delete database storage backup schedule',
        description: 'Delete the backup schedule and, by default, its local and S3 archives for a database storage.',
        path: '/databases/{uuid}/storages/{storage_uuid}/backups',
        operationId: 'delete-database-storage-backup-schedule',
        security: [['bearerAuth' => []]],
        tags: ['Databases'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'storage_uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'delete_local_archives', in: 'query', description: 'Also delete the backup archives on the server.', required: false, schema: new OA\Schema(type: 'boolean', default: true)),
            new OA\Parameter(name: 'delete_s3_archives', in: 'query', description: 'Also delete the backup archives on the S3 storages.', required: false, schema: new OA\Schema(type: 'boolean', default: true)),
        ],
        responses: [
            new OA\Response(response: 200, description: 'Backup schedule deleted.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'Forbidden.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 409, description: 'Backup or recovery operation is still running.'),
        ],
    )]
    #[OA\Delete(
        summary: 'Delete service storage backup schedule',
        description: 'Delete the backup schedule and, by default, its local and S3 archives for a service storage.',
        path: '/services/{uuid}/storages/{storage_uuid}/backups',
        operationId: 'delete-service-storage-backup-schedule',
        security: [['bearerAuth' => []]],
        tags: ['Services'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'storage_uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'delete_local_archives', in: 'query', description: 'Also delete the backup archives on the server.', required: false, schema: new OA\Schema(type: 'boolean', default: true)),
            new OA\Parameter(name: 'delete_s3_archives', in: 'query', description: 'Also delete the backup archives on the S3 storages.', required: false, schema: new OA\Schema(type: 'boolean', default: true)),
        ],
        responses: [
            new OA\Response(response: 200, description: 'Backup schedule deleted.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'Forbidden.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 409, description: 'Backup or recovery operation is still running.'),
        ],
    )]
    public function destroy(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $resourceType = $request->route('resource_type');
        $resource = $this->findResource($resourceType, $request->route('uuid'), $teamId);
        if (! $resource) {
            return response()->json(['message' => 'Resource not found.'], 404);
        }

        $this->authorize('delete', $resource);

        $storage = $this->findStorage($resource, $request->route('storage_uuid'));
        if (! $storage) {
            return response()->json(['message' => 'Storage not found.'], 404);
        }

        $backup = $storage->scheduledBackups()->first();
        if (! $backup) {
            return response()->json(['message' => 'Storage backup schedule not found.'], 404);
        }

        $deleteLocalArchives = $request->boolean('delete_local_archives', true);
        $deleteS3Archives = $request->boolean('delete_s3_archives', true);

        try {
            DeleteScheduledVolumeBackup::run($backup, deleteLocalArchives: $deleteLocalArchives, deleteS3Archives: $deleteS3Archives);
        } catch (RuntimeException $exception) {
            return response()->json(['message' => $exception->getMessage()], 409);
        }

        auditLog('api.volume_backup.schedule_deleted', [
            'team_id' => $teamId,
            'resource_type' => $resourceType,
            'resource_uuid' => $resource->uuid,
            'storage_uuid' => $storage->uuid,
            'backup_uuid' => $backup->uuid,
            'delete_local_archives' => $deleteLocalArchives,
            'delete_s3_archives' => $deleteS3Archives,
        ]);

        return response()->json(['message' => $deleteLocalArchives && $deleteS3Archives ? 'Storage backup schedule and archives deleted.' : 'Storage backup schedule deleted.']);
    }

    private function findResource(string $resourceType, string $uuid, int|string $teamId): ?Model
    {
        return match ($resourceType) {
            'application' => Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $uuid)->first(),
            'database' => queryDatabaseByUuidWithinTeam($uuid, $teamId),
            'service' => Service::query()->whereRelation('environment.project.team', 'id', $teamId)->where('uuid', $uuid)->first(),
            default => null,
        };
    }

    private function findStorage(Model $resource, string $storageUuid): LocalPersistentVolume|LocalFileVolume|null
    {
        if ($resource instanceof Service) {
            foreach ($resource->applications->concat($resource->databases) as $serviceResource) {
                $storage = $this->findStorage($serviceResource, $storageUuid);
                if ($storage) {
                    return $storage;
                }
            }

            return null;
        }

        $storage = $resource->persistentStorages()->where('uuid', $storageUuid)->first();

        return $storage ?? $resource->fileStorages()->where('uuid', $storageUuid)->first();
    }

    private function responseData(
        ScheduledVolumeBackup $backup,
        LocalPersistentVolume|LocalFileVolume $storage,
        Collection $s3Storages,
    ): array {
        return [
            'uuid' => $backup->uuid,
            'storage_uuid' => $storage->uuid,
            'storage_type' => $storage instanceof LocalFileVolume ? 'directory' : 'persistent',
            'frequency' => $backup->frequency,
            'enabled' => $backup->enabled,
            'save_s3' => $backup->save_s3,
            'disable_local_backup' => $backup->disable_local_backup,
            'stop_during_backup' => $backup->stop_during_backup,
            's3_storage_uuid' => $s3Storages->first()?->uuid,
            's3_storage_uuids' => $s3Storages->pluck('uuid')->all(),
            'retention_amount_locally' => $backup->retention_amount_locally,
            'retention_days_locally' => $backup->retention_days_locally,
            'retention_max_storage_locally' => $backup->retention_max_storage_locally,
            'retention_amount_s3' => $backup->retention_amount_s3,
            'retention_days_s3' => $backup->retention_days_s3,
            'retention_max_storage_s3' => $backup->retention_max_storage_s3,
            'timeout' => $backup->timeout,
            'missing_backup_notification_days' => $backup->missing_backup_notification_days ?? 0,
        ];
    }

    #[OA\Get(
        summary: 'List application storage backup executions',
        description: 'List the runs of the backup schedule of a application storage, newest first. message is returned only for tokens with the read:sensitive or root permission.',
        path: '/applications/{uuid}/storages/{storage_uuid}/backups/executions',
        operationId: 'list-application-storage-backup-executions',
        security: [['bearerAuth' => []]],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'storage_uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'page', in: 'query', required: false, schema: new OA\Schema(type: 'integer', default: 1, minimum: 1)),
            new OA\Parameter(name: 'per_page', in: 'query', required: false, schema: new OA\Schema(type: 'integer', default: 50, maximum: 100, minimum: 1)),
        ],
        responses: [
            new OA\Response(response: 200, description: 'Storage backup executions.', content: new OA\JsonContent(ref: '#/components/schemas/VolumeBackupExecutionList')),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'Forbidden.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, description: 'Invalid page or per_page.'),
        ],
    )]
    #[OA\Get(
        summary: 'List database storage backup executions',
        description: 'List the runs of the backup schedule of a database storage, newest first. message is returned only for tokens with the read:sensitive or root permission.',
        path: '/databases/{uuid}/storages/{storage_uuid}/backups/executions',
        operationId: 'list-database-storage-backup-executions',
        security: [['bearerAuth' => []]],
        tags: ['Databases'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'storage_uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'page', in: 'query', required: false, schema: new OA\Schema(type: 'integer', default: 1, minimum: 1)),
            new OA\Parameter(name: 'per_page', in: 'query', required: false, schema: new OA\Schema(type: 'integer', default: 50, maximum: 100, minimum: 1)),
        ],
        responses: [
            new OA\Response(response: 200, description: 'Storage backup executions.', content: new OA\JsonContent(ref: '#/components/schemas/VolumeBackupExecutionList')),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'Forbidden.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, description: 'Invalid page or per_page.'),
        ],
    )]
    #[OA\Get(
        summary: 'List service storage backup executions',
        description: 'List the runs of the backup schedule of a service storage, newest first. message is returned only for tokens with the read:sensitive or root permission.',
        path: '/services/{uuid}/storages/{storage_uuid}/backups/executions',
        operationId: 'list-service-storage-backup-executions',
        security: [['bearerAuth' => []]],
        tags: ['Services'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'storage_uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'page', in: 'query', required: false, schema: new OA\Schema(type: 'integer', default: 1, minimum: 1)),
            new OA\Parameter(name: 'per_page', in: 'query', required: false, schema: new OA\Schema(type: 'integer', default: 50, maximum: 100, minimum: 1)),
        ],
        responses: [
            new OA\Response(response: 200, description: 'Storage backup executions.', content: new OA\JsonContent(ref: '#/components/schemas/VolumeBackupExecutionList')),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'Forbidden.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, description: 'Invalid page or per_page.'),
        ],
    )]
    public function executions(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $validator = customApiValidator($request->query(), [
            'page' => 'integer|min:1',
            'per_page' => 'integer|min:1|max:100',
        ]);
        if ($validator->fails()) {
            return response()->json(['message' => 'Validation failed.', 'errors' => $validator->errors()], 422);
        }

        $resourceType = $request->route('resource_type');
        $resource = $this->findResource($resourceType, $request->route('uuid'), $teamId);
        if (! $resource) {
            return response()->json(['message' => 'Resource not found.'], 404);
        }

        $this->authorize('view', $resource);

        $storage = $this->findStorage($resource, $request->route('storage_uuid'));
        if (! $storage) {
            return response()->json(['message' => 'Storage not found.'], 404);
        }

        $backup = $storage->scheduledBackups()->first();
        if (! $backup) {
            return response()->json(['message' => 'Storage backup schedule not found.'], 404);
        }

        $includeMessage = $request->attributes->get('can_read_sensitive', false) === true;
        $page = (int) $request->query('page', 1);
        $perPage = (int) $request->query('per_page', 50);
        $query = $backup->executions()->orderByDesc('created_at')->orderByDesc('id');
        $total = (clone $query)->count();

        $executions = $query->skip(($page - 1) * $perPage)->take($perPage)->get()
            ->map(function (ScheduledVolumeBackupExecution $execution) use ($includeMessage): array {
                $row = [
                    'uuid' => $execution->uuid,
                    'status' => $execution->status,
                    'size' => $execution->size,
                    'filename' => $execution->filename,
                    's3_uploaded' => $execution->s3_uploaded,
                    'local_storage_deleted' => $execution->local_storage_deleted,
                    's3_storage_deleted' => $execution->s3_storage_deleted,
                    'created_at' => $execution->created_at?->toIso8601String(),
                    'finished_at' => $execution->finished_at?->toIso8601String(),
                ];
                if ($includeMessage) {
                    $row['message'] = is_string($execution->message)
                        ? app(SensitiveDataRedactor::class)->redactText($execution->message)
                        : $execution->message;
                }

                return $row;
            })
            ->values();

        return response()->json([
            'uuid' => $backup->uuid,
            'storage_uuid' => $storage->uuid,
            'message_included' => $includeMessage,
            'executions' => $executions,
            'page' => $page,
            'per_page' => $perPage,
            'total' => $total,
        ]);
    }

    #[OA\Post(
        summary: 'Run application storage backup',
        description: 'Queue an immediate volume backup for an application storage that has a schedule. Needs a token with the write and deploy permissions.',
        path: '/applications/{uuid}/storages/{storage_uuid}/backups/run',
        operationId: 'run-application-storage-backup',
        security: [['bearerAuth' => []]],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'storage_uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
        ],
        responses: [
            new OA\Response(response: 200, description: 'Storage backup queued. execution_uuid is the UUID of the execution that the run records when it starts. A run is skipped, and no execution gets this UUID, while another run of the same schedule is in progress.', content: new OA\JsonContent(properties: [new OA\Property(property: 'message', type: 'string'), new OA\Property(property: 'uuid', type: 'string', description: 'Backup schedule UUID.'), new OA\Property(property: 'execution_uuid', type: 'string')], type: 'object')),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'The token needs the write and deploy permissions.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
        ]
    )]
    #[OA\Post(
        summary: 'Run database storage backup',
        description: 'Queue an immediate volume backup for a database storage that has a schedule. Needs a token with the write and deploy permissions.',
        path: '/databases/{uuid}/storages/{storage_uuid}/backups/run',
        operationId: 'run-database-storage-backup',
        security: [['bearerAuth' => []]],
        tags: ['Databases'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'storage_uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
        ],
        responses: [
            new OA\Response(response: 200, description: 'Storage backup queued. execution_uuid is the UUID of the execution that the run records when it starts. A run is skipped, and no execution gets this UUID, while another run of the same schedule is in progress.', content: new OA\JsonContent(properties: [new OA\Property(property: 'message', type: 'string'), new OA\Property(property: 'uuid', type: 'string', description: 'Backup schedule UUID.'), new OA\Property(property: 'execution_uuid', type: 'string')], type: 'object')),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'The token needs the write and deploy permissions.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
        ]
    )]
    #[OA\Post(
        summary: 'Run service storage backup',
        description: 'Queue an immediate volume backup for a service storage that has a schedule. Needs a token with the write and deploy permissions.',
        path: '/services/{uuid}/storages/{storage_uuid}/backups/run',
        operationId: 'run-service-storage-backup',
        security: [['bearerAuth' => []]],
        tags: ['Services'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'storage_uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
        ],
        responses: [
            new OA\Response(response: 200, description: 'Storage backup queued. execution_uuid is the UUID of the execution that the run records when it starts. A run is skipped, and no execution gets this UUID, while another run of the same schedule is in progress.', content: new OA\JsonContent(properties: [new OA\Property(property: 'message', type: 'string'), new OA\Property(property: 'uuid', type: 'string', description: 'Backup schedule UUID.'), new OA\Property(property: 'execution_uuid', type: 'string')], type: 'object')),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'The token needs the write and deploy permissions.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
        ]
    )]
    public function run(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $resourceType = $request->route('resource_type');
        $resource = $this->findResource($resourceType, $request->route('uuid'), $teamId);
        if (! $resource) {
            return response()->json([
                'message' => match ($resourceType) {
                    'application' => 'Application not found.',
                    'database' => 'Database not found.',
                    'service' => 'Service not found.',
                    default => 'Resource not found.',
                },
            ], 404);
        }

        $this->authorize('manageBackups', $resource);

        $storage = $this->findStorage($resource, $request->route('storage_uuid'));
        if (! $storage) {
            return response()->json(['message' => 'Storage not found.'], 404);
        }

        $backup = $storage->scheduledBackups()->first();
        if (! $backup) {
            return response()->json(['message' => 'Storage backup schedule not found.'], 404);
        }

        $executionUuid = new_public_id();
        VolumeBackupJob::dispatch($backup, executionUuid: $executionUuid);

        auditLog('api.volume_backup.run', [
            'team_id' => $teamId,
            'resource_type' => $resourceType,
            'resource_uuid' => $resource->uuid,
            'storage_uuid' => $storage->uuid,
            'backup_uuid' => $backup->uuid,
            'execution_uuid' => $executionUuid,
        ]);

        return response()->json([
            'message' => 'Storage backup queued.',
            'uuid' => $backup->uuid,
            'execution_uuid' => $executionUuid,
        ]);
    }
}
