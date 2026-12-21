<?php

namespace App\Actions\Database\Import;

use App\Models\ServiceDatabase;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneRedis;
use App\Support\DatabaseImport\DatabaseImportTarget;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Str;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The server, container, and restore type of a database import. Livewire Project\Database\Import and ImportForm
 * and the Svelte import (Web\Database\DatabaseImportController) use this action. The caller authorizes `view`.
 */
class ResolveDatabaseImportTarget
{
    use AsAction;

    /**
     * Aborts with 404 when the database has no server, like ImportForm::mount().
     */
    public function handle(Model $resource): DatabaseImportTarget
    {
        if ($resource instanceof ServiceDatabase) {
            $server = $resource->service?->server;
            if (! $server) {
                abort(404, 'Server not found for this service database.');
            }
            $container = $resource->name.'-'.$resource->service->uuid;
            $dbType = $resource->databaseType();
            $dbType = match (ServiceDatabase::backupEngineOfType($dbType)) {
                'postgres' => 'standalone-postgresql',
                'mysql' => 'standalone-mysql',
                'mariadb' => 'standalone-mariadb',
                'mongo' => 'standalone-mongodb',
                'cassandra' => 'standalone-cassandra',
                default => $dbType,
            };
        } else {
            $server = $resource->destination?->server;
            if (! $server) {
                abort(404, 'Server not found for this database.');
            }
            $container = $resource->uuid;
            $dbType = $resource->type();
        }

        return new DatabaseImportTarget(
            serverId: $server->id,
            container: $container,
            dbType: $dbType,
            unsupported: self::unsupported($resource),
            running: str($resource->status)->startsWith('running'),
        );
    }

    /**
     * Redis, KeyDB, Dragonfly, and ClickHouse have no backup import.
     */
    public static function unsupported(Model $resource): bool
    {
        if ($resource instanceof StandaloneRedis || $resource instanceof StandaloneKeydb
            || $resource instanceof StandaloneDragonfly || $resource instanceof StandaloneClickhouse) {
            return true;
        }

        if ($resource instanceof ServiceDatabase) {
            return Str::contains($resource->databaseType(), ['redis', 'keydb', 'dragonfly', 'clickhouse']);
        }

        return false;
    }
}
