<?php

namespace App\Models;

use App\Enums\NodeContainerManagementState;
use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Relations\BelongsTo;

class NodeContainer extends BaseModel
{
    use HasFactory;

    protected $guarded = [];

    /** A container that restarted within this window after a crash counts as restarting, not running. */
    public const RESTART_WINDOW_SECONDS = 300;

    protected function casts(): array
    {
        return [
            'labels' => 'array',
            'ports' => 'array',
            'management_state' => NodeContainerManagementState::class,
            'is_managed' => 'boolean',
            'exit_code' => 'integer',
            'runtime_created_at' => 'datetime',
            'runtime_started_at' => 'datetime',
            'observed_at' => 'datetime',
        ];
    }

    /**
     * Podman reports `running`, `initialized`, or `stopped` between the restarts of a crashing
     * container. A restart count above zero with a start inside the restart window shows that the
     * container is crashing. A caller that knows the workload is stopped on purpose skips this check.
     */
    public function isRestarting(): bool
    {
        if ($this->state === 'restarting') {
            return true;
        }

        return in_array($this->state, ['running', 'initialized', 'created', 'stopped', 'exited'], true)
            && (int) $this->restart_count > 0
            && $this->runtime_started_at !== null
            && $this->runtime_started_at->isAfter(now()->subSeconds(self::RESTART_WINDOW_SECONDS));
    }

    /** The replica of its workload on the Node, from the name: `coolify-<uuid>-<n>-<slot>` is instance n, any other name 1 (decision 0042). */
    public function instance(): int
    {
        return preg_match('/^coolify-[^-]+-([1-9]\d*)-(main|next)$/', (string) $this->name, $matches) === 1 ? (int) $matches[1] : 1;
    }

    public function node(): BelongsTo
    {
        return $this->belongsTo(Node::class);
    }

    public function workload(): BelongsTo
    {
        return $this->belongsTo(NodeWorkload::class, 'node_workload_id');
    }

    public function revision(): BelongsTo
    {
        return $this->belongsTo(NodeWorkloadRevision::class, 'node_workload_revision_id');
    }
}
