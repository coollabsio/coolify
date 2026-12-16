<?php

namespace App\Models;

use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Database\Eloquent\Relations\MorphTo;
use Illuminate\Support\Carbon;

/**
 * The move of one v4 application, database, Compose application, or service to a cluster (decision
 * 0041). The cluster resource, a cluster application (`workload`) or for Compose a stack (`stack`), is
 * created stopped, the data is copied in two passes, the v4 resource stops, the cluster resource
 * deploys, and the domains move. The v4 resource stays stopped, with its data, until deletesAt();
 * until then, Move back starts it again.
 */
class ClusterMove extends BaseModel
{
    public const RUNNING = 'running';

    public const FAILED = 'failed';

    public const COMPLETED = 'completed';

    public const MOVED_BACK = 'moved_back';

    public const PURGED = 'purged';

    /** The days that the stopped v4 resource stays after a move. */
    public const KEEP_DAYS = 7;

    /** The most days that the v4 resource stays while the v4 proxy still forwards domains whose DNS did not change. */
    public const MAX_KEEP_DAYS = 30;

    /** The days before the delete, and before the copied certificates expire, that the team gets a notification. */
    public const DELETE_WARNING_DAYS = 2;

    public const CERTIFICATE_WARNING_DAYS = 14;

    protected $guarded = [];

    protected $hidden = ['v4_fqdn', 'v4_domains'];

    protected function casts(): array
    {
        return [
            'lost_settings' => 'array',
            'paused_v4_settings' => 'array',
            // The domains of each v4 Compose service, for Move back.
            'v4_domains' => 'encrypted:array',
            'completed_at' => 'datetime',
            'purge_after' => 'datetime',
            'forward_started_at' => 'datetime',
            'forward_ended_at' => 'datetime',
            'certificates_expire_at' => 'datetime',
            'delete_postponed_at' => 'datetime',
            'delete_warned_at' => 'datetime',
            'certificate_warned_at' => 'datetime',
        ];
    }

    /** The v4 resource. Null after Coolify deleted it. */
    public function source(): MorphTo
    {
        return $this->morphTo()->withTrashed();
    }

    public function workload(): BelongsTo
    {
        return $this->belongsTo(NodeWorkload::class, 'node_workload_id');
    }

    public function stack(): BelongsTo
    {
        return $this->belongsTo(NodeStack::class, 'node_stack_id');
    }

    public function cluster(): BelongsTo
    {
        return $this->belongsTo(NodeCluster::class, 'node_cluster_id');
    }

    public function requestedBy(): BelongsTo
    {
        return $this->belongsTo(User::class, 'requested_by_id');
    }

    /** The latest move of a v4 resource. */
    public static function latestOf(Model $resource): ?self
    {
        return self::query()
            ->where('source_type', $resource->getMorphClass())
            ->where('source_id', $resource->getKey())
            ->latest('id')
            ->first();
    }

    /** @param  Builder<self>  $query */
    public function scopeActive(Builder $query): void
    {
        $query->whereIn('status', [self::RUNNING, self::COMPLETED]);
    }

    /** Adds a line with the time to the move log. */
    public function addLog(string $line): void
    {
        $this->update(['log' => trim(($this->log ?? '')."\n".now()->format('H:i:s').' '.$line)]);
    }

    public function isRunning(): bool
    {
        return $this->status === self::RUNNING;
    }

    /** The v4 proxy forwards the domains of the move to the cluster (ClusterMoveForward). */
    public function hasActiveForward(): bool
    {
        return $this->forward_started_at !== null && $this->forward_ended_at === null;
    }

    /**
     * When Coolify deletes the v4 resource: KEEP_DAYS after the move, or, while the v4 proxy still forwards
     * domains whose DNS does not point to the cluster, MAX_KEEP_DAYS after the move. Stop forwarding ends the
     * forward, and with it the wait. Null when the move is not completed.
     */
    public function deletesAt(): ?Carbon
    {
        if ($this->status !== self::COMPLETED || $this->purge_after === null) {
            return null;
        }
        if (! $this->hasActiveForward()) {
            return $this->purge_after;
        }
        $completedAt = $this->completed_at ?? $this->purge_after->copy()->subDays(self::KEEP_DAYS);

        return $completedAt->copy()->addDays(self::MAX_KEEP_DAYS)->max($this->purge_after);
    }

    public function canMoveBack(): bool
    {
        return $this->status === self::COMPLETED && $this->source !== null && ! $this->source->trashed();
    }
}
