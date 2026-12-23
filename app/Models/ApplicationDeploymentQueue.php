<?php

namespace App\Models;

use App\Casts\EncryptedArrayCast;
use App\Enums\ApplicationDeploymentStatus;
use App\Events\DeploymentLogUpdated;
use App\Events\DeploymentQueueChanged;
use App\Jobs\SyncGithubDeploymentJob;
use App\Services\Access\AccessResolver;
use App\Services\Security\SensitiveDataRedactor;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Casts\Attribute;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Carbon;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;
use OpenApi\Attributes as OA;

#[OA\Schema(
    description: 'Application deployment model',
    type: 'object',
    properties: [
        'id' => ['type' => 'integer'],
        'application_id' => ['type' => 'string'],
        'deployment_uuid' => ['type' => 'string'],
        'pull_request_id' => ['type' => 'integer'],
        'docker_registry_image_tag' => ['type' => 'string', 'nullable' => true],
        'configuration_hash' => ['type' => 'string', 'nullable' => true],
        'configuration_snapshot' => ['type' => 'object', 'nullable' => true],
        'configuration_diff' => ['type' => 'object', 'nullable' => true],
        'force_rebuild' => ['type' => 'boolean'],
        'commit' => ['type' => 'string'],
        'status' => ['type' => 'string'],
        'is_webhook' => ['type' => 'boolean'],
        'is_api' => ['type' => 'boolean'],
        'is_mcp' => ['type' => 'boolean'],
        'created_at' => ['type' => 'string'],
        'updated_at' => ['type' => 'string'],
        'logs' => ['type' => 'string'],
        'current_process_id' => ['type' => 'string'],
        'restart_only' => ['type' => 'boolean'],
        'git_type' => ['type' => 'string'],
        'server_id' => ['type' => 'integer'],
        'application_name' => ['type' => 'string'],
        'server_name' => ['type' => 'string'],
        'deployment_url' => ['type' => 'string'],
        'destination_id' => ['type' => 'string'],
        'only_this_server' => ['type' => 'boolean'],
        'parent_deployment_uuid' => ['type' => 'string', 'nullable' => true],
        'rollback' => ['type' => 'boolean'],
        'commit_message' => ['type' => 'string'],
    ],
)]
class ApplicationDeploymentQueue extends Model
{
    /**
     * Only deployments of applications the authenticated member or API token can see.
     */
    public function scopeVisibleToCurrentActor(Builder $query): Builder
    {
        foreach (app(AccessResolver::class)->currentLayers() as $layer) {
            if (! $layer->coversWholeTeam()) {
                return $query->whereIn('application_id', Application::query()->pluck('id')->map(fn ($id) => (string) $id));
            }
        }

        return $query;
    }

    /**
     * Log redaction variants of remote secrets. Kept in memory only, never saved.
     *
     * @var array<int, string>
     */
    private array $remoteSecretsForRedaction = [];

    public const HIDDEN_ENV_VALUES_HINT = 'Some environment variable values are hidden in this log. To show values that are not locked, go to Environment Variables > Environment values in logs and select "Hide locked values only".';

    /** @var array{known: array<int, string>, locked: array<int, string>}|null */
    private ?array $logRedactionSecrets = null;

    private bool $hiddenEnvValuesHintAdded = false;

    private bool $corruptedLogsWarned = false;

    protected static function booted(): void
    {
        static::created(function (ApplicationDeploymentQueue $deployment): void {
            $deployment->broadcastStatusChanged();
        });

        static::updated(function (ApplicationDeploymentQueue $deployment): void {
            if ($deployment->wasChanged('status')) {
                $deployment->broadcastStatusChanged();
            }
        });

        static::created(function (ApplicationDeploymentQueue $deployment): void {
            if (! auth()->check() || ! $deployment->rollback) {
                return;
            }

            $application = $deployment->application;
            $source = match (true) {
                (bool) $deployment->is_mcp => 'mcp',
                (bool) $deployment->is_api => 'api',
                default => 'ui',
            };

            auditLog("{$source}.application.rollback", [
                'team_id' => $application?->team()?->id,
                'application_uuid' => $application?->uuid,
                'application_name' => $application?->name,
                'deployment_uuid' => $deployment->deployment_uuid,
                'commit' => $deployment->commit,
            ]);
        });

        // A worker that kills the job at the timeout skips the finally block of handle(), which records the end time.
        static::saving(function (ApplicationDeploymentQueue $deployment): void {
            if ($deployment->isDirty('status')
                && $deployment->finished_at === null
                && ApplicationDeploymentStatus::tryFrom((string) $deployment->status)?->isFinal()) {
                $deployment->finished_at = now();
            }
        });

        static::updated(function (ApplicationDeploymentQueue $deployment): void {
            if (! $deployment->wasChanged('status')) {
                return;
            }

            // A failed GitHub sync must not stop the status transition or the deployment queue.
            try {
                SyncGithubDeploymentJob::dispatchFor($deployment);
            } catch (\Throwable $e) {
                Log::warning('Failed to queue the GitHub deployment sync.', [
                    'deployment_uuid' => $deployment->deployment_uuid,
                    'error' => $e->getMessage(),
                ]);
            }
        });

        static::updated(function (ApplicationDeploymentQueue $deployment): void {
            if (! auth()->check()
                || ! $deployment->wasChanged('status')
                || $deployment->status !== ApplicationDeploymentStatus::CANCELLED_BY_USER->value) {
                return;
            }

            // The API and MCP cancel paths do not fire model events and record their own audit event.
            $application = $deployment->application;

            auditLog('ui.deployment.cancelled', [
                'team_id' => $application?->team()?->id,
                'application_uuid' => $application?->uuid,
                'application_name' => $application?->name,
                'deployment_uuid' => $deployment->deployment_uuid,
            ]);
        });
    }

    protected $fillable = [
        'application_id',
        'deployment_uuid',
        'pull_request_id',
        'docker_registry_image_tag',
        'configuration_hash',
        'configuration_snapshot',
        'configuration_diff',
        'force_rebuild',
        'commit',
        'status',
        'is_webhook',
        'logs',
        'current_process_id',
        'restart_only',
        'git_type',
        'server_id',
        'application_name',
        'server_name',
        'deployment_url',
        'destination_id',
        'only_this_server',
        'parent_deployment_uuid',
        'rollback',
        'commit_message',
        'is_api',
        'is_mcp',
        'build_server_id',
        'horizon_job_id',
        'horizon_job_worker',
        'finished_at',
        'scan_gate_result',
        'scan_gate_bypassed_by',
        'deploy_started_at',
    ];

    /**
     * The configuration snapshot/diff hold full (decrypted on read) configuration,
     * including unlocked environment variable values. They are only meant for the
     * in-app diff modal (which redacts per role) and must never be serialized by the
     * API, so hide them globally as defense in depth.
     *
     * @var array<int, string>
     */
    protected $hidden = [
        'logs',
        'configuration_snapshot',
        'configuration_diff',
    ];

    protected $casts = [
        'force_rebuild' => 'boolean',
        'is_api' => 'boolean',
        'is_mcp' => 'boolean',
        'is_webhook' => 'boolean',
        'only_this_server' => 'boolean',
        'restart_only' => 'boolean',
        'rollback' => 'boolean',
        'pull_request_id' => 'integer',
        'finished_at' => 'datetime',
        'scan_gate_result' => 'array',
        'deploy_started_at' => 'datetime',
        'configuration_snapshot' => EncryptedArrayCast::class,
        'configuration_diff' => EncryptedArrayCast::class,
    ];

    public function application()
    {
        return $this->belongsTo(Application::class);
    }

    /**
     * Scope to deployments of the team's applications.
     */
    public function scopeOwnedByTeam(Builder $query, int $teamId): Builder
    {
        return $query->whereIn('application_id', self::applicationIdsOwnedByTeam($teamId));
    }

    /**
     * IDs of the team's applications, deleted ones included, as strings to match application_id.
     *
     * application_id is varchar; whereHas joins to applications.id (bigint) and breaks on PostgreSQL.
     *
     * @return Collection<int, string>
     */
    public static function applicationIdsOwnedByTeam(int $teamId): Collection
    {
        return Application::withTrashed()
            ->withoutGlobalScope('withRelations')
            ->whereRelation('environment.project.team', 'id', $teamId)
            ->pluck('id')
            ->map(fn ($id) => (string) $id);
    }

    public function server(): Attribute
    {
        return Attribute::make(
            get: fn () => Server::find($this->server_id),
        );
    }

    public function setStatus(string $status)
    {
        $this->update([
            'status' => $status,
        ]);
    }

    public function getOutput($name)
    {
        if (! $this->logs) {
            return null;
        }

        return collect(json_decode($this->logs))->where('name', $name)->first()?->output ?? null;
    }

    public function getHorizonJobStatus()
    {
        return getJobStatus($this->horizon_job_id);
    }

    /**
     * Horizon drops its job record 'trim.pending' minutes after the push, also while the job runs,
     * so a missing record counts as running only until the deployment timeout has passed.
     */
    public function isHorizonJobActive(): bool
    {
        return match ($this->getHorizonJobStatus()) {
            'reserved' => true,
            'unknown' => $this->updated_at?->gt(now()->subSeconds($this->server?->settings?->dynamic_timeout ?? 3600)) ?? false,
            default => false,
        };
    }

    /**
     * The image scan gate stopped this deployment. The status stays failed, the UI shows "Blocked".
     */
    public function isImageScanBlocked(): bool
    {
        return (bool) data_get($this->scan_gate_result, 'blocked', false);
    }

    /**
     * The image scan could not run and the deployment went on without it.
     */
    public function isImageScanSkipped(): bool
    {
        return ! $this->isImageScanBlocked() && filled(data_get($this->scan_gate_result, 'error'));
    }

    public function commitMessage()
    {
        if (empty($this->commit_message) || is_null($this->commit_message)) {
            return null;
        }

        return str($this->commit_message)->value();
    }

    /**
     * @param  array<array-key, mixed>  $secrets
     */
    public function redactRemoteSecrets(array $secrets): void
    {
        $this->remoteSecretsForRedaction = EnvironmentVariable::remoteSecretLogRedactionValues($secrets);
    }

    /**
     * Redact a deployment log text. The application secrets are collected once per deployment.
     */
    public function redactLogText(string $text): string
    {
        try {
            // The deployment job registers its remote secrets with redactRemoteSecrets(), so they are not fetched again.
            $this->logRedactionSecrets ??= EnvironmentVariable::logRedactionSecretsFor($this->application, $this->pull_request_id !== 0, resolveRemoteSecrets: false);
        } catch (\Throwable) {
            return REDACTED;
        }

        return app(SensitiveDataRedactor::class)->redactText(
            $text,
            $this->logRedactionSecrets['known'],
            array_merge($this->logRedactionSecrets['locked'], $this->remoteSecretsForRedaction),
        );
    }

    /**
     * Tell if the "redact all values" setting hides an environment value that is not locked in this text.
     */
    private function hidesUnlockedEnvValues(string $text): bool
    {
        if ($this->logRedactionSecrets === null) {
            return false;
        }

        $unlockedValues = array_diff($this->logRedactionSecrets['known'], $this->logRedactionSecrets['locked'], $this->remoteSecretsForRedaction);

        return app(SensitiveDataRedactor::class)->containsKnownSecret($text, $unlockedValues);
    }

    /**
     * Tells the team's open deployment lists and the open log view of this deployment that it was queued or changed
     * its status. The query updates of the cancel paths fire no model event, so they call this themselves.
     */
    public function broadcastStatusChanged(): void
    {
        $this->broadcastSafely(function (): void {
            $teamId = $this->application?->team()?->id;
            if ($teamId !== null) {
                DeploymentQueueChanged::dispatch((int) $teamId);
            }
        });
        $this->broadcastSafely(fn () => DeploymentLogUpdated::dispatch((string) $this->deployment_uuid));
    }

    /**
     * Tells the open log view that new lines were written, at most once per second per deployment. The view reads
     * the lines again shortly after an event, and the final status change sends an event too, so no line stays
     * unread.
     */
    private function broadcastLogUpdated(): void
    {
        $this->broadcastSafely(function (): void {
            if (Cache::add("deployment-log-broadcast:{$this->deployment_uuid}", true, 1)) {
                DeploymentLogUpdated::dispatch((string) $this->deployment_uuid);
            }
        });
    }

    /**
     * A live update is only a hint for open pages: a failure must never stop or slow the deployment.
     */
    private function broadcastSafely(\Closure $dispatch): void
    {
        try {
            $dispatch();
        } catch (\Throwable $e) {
            Log::debug('Failed to broadcast a deployment update.', [
                'deployment_uuid' => $this->deployment_uuid,
                'error' => $e->getMessage(),
            ]);
        }
    }

    /**
     * @param  bool  $sensitive  The entry holds output of the application (container logs), which only users who can
     *                           change the application may read (see decode_remote_command_output()).
     */
    public function addLogEntry(
        string $message,
        string $type = 'stdout',
        bool $hidden = false,
        ?string $command = null,
        int $batch = 1,
        bool $sensitive = false,
    ): void {
        if ($type === 'error') {
            $type = 'stderr';
        }
        $message = str($message)->trim();
        if ($message->startsWith('╔')) {
            $message = "\n".$message;
        }
        $newLogEntry = [
            'command' => $command === null ? null : $this->redactLogText($command),
            'output' => $this->redactLogText($message),
            'type' => $type,
            'timestamp' => Carbon::now('UTC'),
            'hidden' => $hidden,
            'batch' => $batch,
        ];
        if ($sensitive) {
            $newLogEntry['sensitive'] = true;
        }

        $addHiddenEnvValuesHint = ! $this->hiddenEnvValuesHintAdded && $this->hidesUnlockedEnvValues($message.' '.$command);

        DB::transaction(function () use ($newLogEntry, $addHiddenEnvValuesHint): void {
            $storedLogs = static::query()->whereKey($this->getKey())->lockForUpdate()->value('logs');
            $previousLogs = $this->decodeLogs($storedLogs);
            if ($previousLogs === null) {
                // Keep the stored log history instead of overwriting it with a new list.
                if (! $this->corruptedLogsWarned) {
                    $this->corruptedLogsWarned = true;
                    Log::warning('Skipped a deployment log entry because the stored deployment logs cannot be decoded.', [
                        'deployment_uuid' => $this->deployment_uuid,
                    ]);
                }

                return;
            }
            $newLogEntry['order'] = count($previousLogs) + 1;
            $previousLogs[] = $newLogEntry;
            if ($addHiddenEnvValuesHint) {
                $this->hiddenEnvValuesHintAdded = true;
                if (! collect($previousLogs)->contains('output', self::HIDDEN_ENV_VALUES_HINT)) {
                    $previousLogs[] = [...$newLogEntry, 'command' => null, 'output' => self::HIDDEN_ENV_VALUES_HINT, 'type' => 'stdout', 'hidden' => false, 'order' => $newLogEntry['order'] + 1];
                }
            }
            $logs = json_encode($previousLogs, flags: JSON_THROW_ON_ERROR | JSON_INVALID_UTF8_SUBSTITUTE);

            // Update only the logs column without model events to prevent race conditions.
            static::query()->whereKey($this->getKey())->update(['logs' => $logs]);
            $this->logs = $logs;
            $this->syncOriginalAttribute('logs');
        });

        $this->broadcastLogUpdated();
    }

    /**
     * @return array<int, mixed>|null Null when the stored logs are not blank and cannot be decoded.
     */
    private function decodeLogs(?string $logs): ?array
    {
        if (blank($logs)) {
            return [];
        }

        try {
            $decoded = json_decode($logs, associative: true, flags: JSON_THROW_ON_ERROR);
        } catch (\JsonException) {
            return null;
        }

        return is_array($decoded) ? array_values($decoded) : null;
    }
}
