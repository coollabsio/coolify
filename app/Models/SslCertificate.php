<?php

namespace App\Models;

use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\BelongsTo;

class SslCertificate extends Model
{
    protected $fillable = [
        'ssl_certificate',
        'ssl_private_key',
        'configuration_dir',
        'mount_path',
        'resource_type',
        'resource_id',
        'server_id',
        'node_cluster_id',
        'common_name',
        'subject_alternative_names',
        'valid_until',
        'is_ca_certificate',
    ];

    protected $hidden = [
        'ssl_private_key',
    ];

    protected $casts = [
        'is_ca_certificate' => 'boolean',
        'ssl_certificate' => 'encrypted',
        'ssl_private_key' => 'encrypted',
        'subject_alternative_names' => 'array',
        'valid_until' => 'datetime',
    ];

    public function application()
    {
        return $this->morphTo('resource');
    }

    public function service()
    {
        return $this->morphTo('resource');
    }

    public function database()
    {
        return $this->morphTo('resource');
    }

    public function server()
    {
        return $this->belongsTo(Server::class);
    }

    /** The cluster of a cluster CA or of a cluster database certificate (decision 0034). A row has a server or a cluster. */
    public function nodeCluster(): BelongsTo
    {
        return $this->belongsTo(NodeCluster::class);
    }

    /**
     * Whether the database reads its certificate and key from one combined server.pem file
     * instead of separate server.crt and server.key files.
     */
    public function requiresPemKeyFile(): bool
    {
        if ($this->resource_type === NodeWorkload::class) {
            return NodeWorkload::query()->whereKey($this->resource_id)->value('database_type') === 'mongodb';
        }

        return $this->resource_type === StandaloneMongodb::class;
    }
}
