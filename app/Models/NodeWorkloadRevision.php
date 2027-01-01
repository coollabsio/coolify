<?php

namespace App\Models;

use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Database\Eloquent\Relations\HasMany;
use Illuminate\Database\Eloquent\Relations\HasOne;
use RuntimeException;

class NodeWorkloadRevision extends BaseModel
{
    use HasFactory;

    protected $guarded = [];

    /** The configuration is encrypted too: a stack service command can hold interpolated secrets. */
    protected $hidden = ['configuration', 'environment', 'secrets', 'file_contents'];

    protected function casts(): array
    {
        return [
            'configuration' => 'encrypted:array',
            'environment' => 'encrypted:array',
            'secrets' => 'encrypted:array',
            'file_contents' => 'encrypted:array',
        ];
    }

    /**
     * The file mounts of the workload (NodeWorkload::workloadFiles()) as Sentinel takes them, with the
     * contents that this revision keeps encrypted.
     *
     * @return list<array{path: string, content_base64: string, mode: string, directory: bool}>
     */
    public function fileMounts(): array
    {
        $contents = $this->file_contents ?? [];

        return array_map(fn (array $mount): array => [
            'path' => $mount['path'],
            'content_base64' => $contents[$mount['path']] ?? throw new RuntimeException("The revision has no content for the file {$mount['path']}."),
            'mode' => $mount['mode'],
            'directory' => $mount['directory'],
        ], data_get($this->configuration, 'file_mounts', []));
    }

    /** Whether a secret file has an owner or a mode, which an older Sentinel ignores (decision 0008 amendment). */
    public function setsSecretFileOwner(): bool
    {
        return collect($this->secrets ?? [])->contains(fn (string|array $entry): bool => is_array($entry));
    }

    /** Whether Sentinel mounts the Podman socket of the server in the container of this revision. */
    public function mountsContainerSocket(): bool
    {
        return filled(data_get($this->configuration, 'container_socket_paths'));
    }

    /** The Compose `stop_grace_period` in seconds (decision 0028), or null for the default of 10 seconds. */
    public function stopTimeoutSeconds(): ?int
    {
        $seconds = data_get($this->configuration, 'runtime_options.stop_timeout_seconds');

        return is_int($seconds) ? $seconds : null;
    }

    /**
     * The stop timeout that Coolify sends to a server on a stop, restart, or remove: the Compose
     * `stop_grace_period`, when the server takes a stop timeout.
     */
    public function stopTimeoutSecondsFor(Node $node): ?int
    {
        return $node->supportsCapability('workload.stop_timeout.v1') === true ? $this->stopTimeoutSeconds() : null;
    }

    public function workload(): BelongsTo
    {
        return $this->belongsTo(NodeWorkload::class, 'node_workload_id');
    }

    public function containers(): HasMany
    {
        return $this->hasMany(NodeContainer::class);
    }

    public function operations(): HasMany
    {
        return $this->hasMany(NodeOperation::class, 'node_workload_revision_id');
    }

    /** The build that made the image of this revision. Only a Git application has one. */
    public function build(): HasOne
    {
        return $this->hasOne(NodeBuild::class, 'node_workload_revision_id');
    }
}
