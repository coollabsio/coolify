<?php

namespace App\Support\DatabaseImport;

/**
 * Where an import of a database (standalone or service database) runs, from
 * App\Actions\Database\Import\ResolveDatabaseImportTarget.
 */
readonly class DatabaseImportTarget
{
    public function __construct(
        public int $serverId,
        /** The database container. */
        public string $container,
        /** The type the restore options depend on, for example `standalone-postgresql`. */
        public string $dbType,
        public bool $unsupported,
        public bool $running,
    ) {}
}
