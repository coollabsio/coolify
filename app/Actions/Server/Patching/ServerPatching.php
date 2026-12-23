<?php

namespace App\Actions\Server\Patching;

use App\Models\Server;

/**
 * Shared parts of the patching actions of a server (the "Patching" page and the package updates of the
 * vulnerabilities page).
 */
final class ServerPatching
{
    /**
     * A transferred server is an archive: another instance manages the host.
     *
     * @throws \RuntimeException
     */
    public static function ensureManagedHere(Server $server): void
    {
        if ($server->isTransferredAway()) {
            throw new \RuntimeException('This server is managed by another Coolify instance.');
        }
    }

    /**
     * @param  array<string, mixed>  $context
     */
    public static function audit(Server $server, string $action, array $context, string $level = 'info'): void
    {
        auditLog("ui.server.{$action}", [
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
            ...$context,
        ], $level);
    }
}
