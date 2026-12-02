<?php

use App\Jobs\CloseServerDataDirectoryJob;
use App\Models\Server;
use Illuminate\Database\Migrations\Migration;
use Illuminate\Support\Facades\Log;

/**
 * Closes /data/coolify on existing servers once, at the upgrade. New servers get it when they are validated.
 */
return new class extends Migration
{
    public function up(): void
    {
        try {
            Server::query()->get()
                ->reject(fn (Server $server) => $server->isTransferredAway() || $server->isNonRoot())
                ->each(fn (Server $server) => CloseServerDataDirectoryJob::dispatch($server));
        } catch (Throwable $e) {
            Log::warning('Could not queue closing the data directory on servers: '.$e->getMessage());
        }
    }

    public function down(): void
    {
        //
    }
};
