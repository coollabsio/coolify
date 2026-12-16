<?php

namespace App\Mcp\Tools;

use App\Mcp\Concerns\BuildsResponse;
use App\Mcp\Concerns\CallsRestApi;
use App\Mcp\Concerns\ResolvesTeam;
use App\Models\ScheduledDatabaseBackup;
use Illuminate\Contracts\JsonSchema\JsonSchema;
use Laravel\Mcp\Request;
use Laravel\Mcp\Response;
use Laravel\Mcp\Server\Tool;
use Laravel\Mcp\Server\Tools\Annotations\IsReadOnly;

#[IsReadOnly]
class ListBackupExecutions extends Tool
{
    protected string $name = 'list_backup_executions';

    protected string $description = 'List backup executions, newest first, of a scheduled database backup (database_uuid, scheduled_backup_uuid) or of a volume backup schedule (resource, uuid, storage_uuid) owned by the authenticated team. Execution messages require read:sensitive and are best-effort redacted.';

    use BuildsResponse;
    use CallsRestApi;
    use ResolvesTeam;

    private const VOLUME_BACKUP_PATHS = [
        'application' => 'applications/{uuid}/storages/{storage_uuid}/backups/executions',
        'database' => 'databases/{uuid}/storages/{storage_uuid}/backups/executions',
        'service' => 'services/{uuid}/storages/{storage_uuid}/backups/executions',
    ];

    public function handle(Request $request): Response
    {
        if ($error = $this->ensureAbility($request, 'read', $this->name)) {
            return $error;
        }

        $teamId = $this->resolveTeamId($request);
        if (is_null($teamId)) {
            return $this->mcpError($request, 'Invalid token.');
        }

        if ($request->get('storage_uuid') !== null || $request->get('resource') !== null) {
            return $this->listVolumeBackupExecutions($request);
        }

        $databaseUuid = $request->get('database_uuid');
        $backupUuid = $request->get('scheduled_backup_uuid');

        if (! is_string($databaseUuid) || $databaseUuid === '') {
            return $this->mcpError($request, 'database_uuid argument is required. For a volume backup, pass resource, uuid, and storage_uuid instead.');
        }
        if (! is_string($backupUuid) || $backupUuid === '') {
            return $this->mcpError($request, 'scheduled_backup_uuid argument is required.');
        }

        $database = queryDatabaseByUuidWithinTeam($databaseUuid, (string) $teamId);
        if (! $database) {
            return $this->mcpError($request, "Database [{$databaseUuid}] not found. For a volume backup of an application, database, or service, pass resource, uuid, and storage_uuid instead.", ['resource_uuid' => $databaseUuid]);
        }

        $backup = ScheduledDatabaseBackup::ownedByCurrentTeamAPI($teamId)
            ->where('uuid', $backupUuid)
            ->where('database_id', $database->id)
            ->where('database_type', $database->getMorphClass())
            ->first();

        if (! $backup) {
            return $this->mcpError($request, "Backup schedule [{$backupUuid}] not found.", ['resource_uuid' => $backupUuid]);
        }

        // Free-form execution output can embed secrets; gate like get_logs / task executions.
        $token = $request->user()?->currentAccessToken();
        $includeMessage = $token !== null && ($token->can('root') || $token->can('read:sensitive'));

        $args = $this->paginationArgs($request);
        $query = $backup->executions()->orderByDesc('created_at')->orderByDesc('id');
        $total = (clone $query)->count();

        $executions = $query
            ->skip($args['offset'])
            ->take($args['per_page'])
            ->get()
            ->map(function ($ex) use ($includeMessage) {
                $row = [
                    'uuid' => $ex->uuid ?? null,
                    'status' => $ex->status ?? null,
                    'message_included' => $includeMessage,
                    'size' => $ex->size ?? null,
                    'filename' => $ex->filename ?? null,
                    'created_at' => $ex->created_at,
                    'updated_at' => $ex->updated_at,
                ];
                if ($includeMessage) {
                    $message = $ex->message;
                    $row['message'] = is_string($message) ? $this->redactLogText($message) : $message;
                }

                return $this->scrubSensitive($row);
            })
            ->values()
            ->all();

        return $this->mcpSuccess($request, $this->respond(
            [
                'database_uuid' => $databaseUuid,
                'scheduled_backup_uuid' => $backupUuid,
                'message_included' => $includeMessage,
                'executions' => $executions,
            ],
            [],
            $this->paginationMeta('list_backup_executions', $args, $total, [
                'database_uuid' => $databaseUuid,
                'scheduled_backup_uuid' => $backupUuid,
            ]),
        ), ['resource_uuid' => $backupUuid]);
    }

    private function listVolumeBackupExecutions(Request $request): Response
    {
        $resource = $request->get('resource');
        if (! is_string($resource) || ! isset(self::VOLUME_BACKUP_PATHS[$resource])) {
            return $this->mcpError($request, 'resource must be one of: '.implode(', ', array_keys(self::VOLUME_BACKUP_PATHS)).'.');
        }

        $args = $this->paginationArgs($request);
        $pathParams = ['uuid' => $request->get('uuid'), 'storage_uuid' => $request->get('storage_uuid')];

        try {
            $result = $this->callRestApi('GET', self::VOLUME_BACKUP_PATHS[$resource], $pathParams, ['page' => $args['page'], 'per_page' => $args['per_page']]);
        } catch (\InvalidArgumentException $e) {
            return $this->mcpError($request, $e->getMessage());
        }

        $body = is_array($result['body']) ? $result['body'] : [];
        $context = ['resource' => $resource, 'resource_uuid' => (string) $pathParams['uuid'], 'storage_uuid' => (string) $pathParams['storage_uuid']];
        if ($result['status'] >= 400) {
            return $this->mcpError($request, (string) ($body['message'] ?? 'Request failed.'), $context);
        }

        return $this->mcpSuccess($request, $this->respond(
            [
                'resource' => $resource,
                'uuid' => $pathParams['uuid'],
                'storage_uuid' => $pathParams['storage_uuid'],
                'scheduled_backup_uuid' => $body['uuid'] ?? null,
                'message_included' => $body['message_included'] ?? false,
                'executions' => $body['executions'] ?? [],
            ],
            [],
            $this->paginationMeta('list_backup_executions', $args, (int) ($body['total'] ?? 0), [
                'resource' => $resource,
                'uuid' => $pathParams['uuid'],
                'storage_uuid' => $pathParams['storage_uuid'],
            ]),
        ), $context);
    }

    public function schema(JsonSchema $schema): array
    {
        return [
            'database_uuid' => $schema->string()->description('Database UUID (database backups).'),
            'scheduled_backup_uuid' => $schema->string()->description('Scheduled database backup UUID (database backups).'),
            'resource' => $schema->string()->enum(array_keys(self::VOLUME_BACKUP_PATHS))->description('Resource type that owns the storage (volume backups).'),
            'uuid' => $schema->string()->description('Application, database, or service UUID (volume backups).'),
            'storage_uuid' => $schema->string()->description('Storage UUID (volume backups).'),
            'page' => $schema->integer()->description('Page number (default 1).'),
            'per_page' => $schema->integer()->description('Items per page (default 50, max 100).'),
        ];
    }
}
