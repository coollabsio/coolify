<?php

namespace App\Actions\Server;

use App\Models\Server;
use App\Models\User;
use App\Services\ServerTransfer\ServerTransferMigrator;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The buttons of the "Transfer" page of a server: transfer the server to another instance, or ask the instance that
 * manages it now to transfer it back. Each writes its audit log entry. The Livewire page (Livewire\Server\Transfer)
 * and its Svelte version (Web\Server\ServerTransferController) use this action. The caller authorizes `transfer`
 * (to another instance) or `update` (back) on the server.
 */
class StartServerTransfer
{
    use AsAction;

    public function __construct(private ServerTransferMigrator $migrator) {}

    public function handle(Server $server, string $targetUrl, string $targetToken): void
    {
        if ((int) $server->id === 0) {
            throw new \RuntimeException('The Coolify host (localhost) cannot be transferred.');
        }

        $this->migrator->start(server: $server, targetUrl: $targetUrl, targetToken: $targetToken);

        auditLog('ui.server.migrate', [
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'target_url' => auditUrl($targetUrl),
        ]);
    }

    public function back(Server $server, User $user, string $managerUrl, string $managerToken, string $thisInstanceUrl): void
    {
        $this->migrator->requestTransferBack($server, $user, $managerUrl, $managerToken, $thisInstanceUrl);

        auditLog('ui.server.transfer_back', [
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'from' => auditUrl($managerUrl),
        ]);
    }
}
