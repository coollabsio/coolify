<?php

namespace App\Actions\Server;

use App\Models\Server;
use App\Services\ServerTransfer\ServerTransferClaimer;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Deletes a server from Coolify after the "Delete server" confirmation. Livewire\Server\Delete and its Svelte
 * version (Web\Server\ServerDangerController) use this action. The caller checks the password and authorizes
 * the user (`delete` on the server) first.
 */
class RemoveServer
{
    use AsAction;

    /**
     * The options of the confirmation and their values when the user does not see or change them.
     */
    public const DEFAULT_OPTIONS = [
        'delete_from_hetzner' => false,
        'delete_from_vultr' => false,
        'delete_from_digitalocean' => false,
        'delete_from_hostinger' => false,
        'force_delete_resources' => false,
        'remove_resources_from_server' => true,
        'remove_ssh_key' => false,
    ];

    /**
     * @param  array<string, bool>  $options  the keys of DEFAULT_OPTIONS
     * @return string|null the error message (it can contain HTML), or null when the server was deleted
     */
    public function handle(Server $server, array $options): ?string
    {
        $options = [...self::DEFAULT_OPTIONS, ...array_intersect_key($options, self::DEFAULT_OPTIONS)];

        // Another Coolify instance manages a transferred server. This instance deletes only its own records:
        // never the VM, and never the containers that the other instance runs.
        $isArchive = $server->isTransferredAway();
        if ($isArchive) {
            $options = [
                ...$options,
                'delete_from_hetzner' => false,
                'delete_from_vultr' => false,
                'delete_from_digitalocean' => false,
                'delete_from_hostinger' => false,
                'force_delete_resources' => true,
                'remove_resources_from_server' => false,
                'remove_ssh_key' => false,
            ];
        }

        if ($server->is_coolify_host) {
            return 'The Coolify host server cannot be deleted.';
        }
        $resources = $server->primaryResources();
        if ($resources->isNotEmpty() && ! $options['force_delete_resources']) {
            return 'Server has defined resources. Please delete them first or select "Delete all resources".';
        }

        $deletesCloudServer = DeleteServer::deletesCloudServerNow(
            $options['delete_from_hetzner'],
            $options['delete_from_vultr'],
            $options['delete_from_digitalocean'],
        );
        $shouldRemoveSshKey = $options['remove_ssh_key'] && ! $deletesCloudServer;
        if ($shouldRemoveSshKey && ($error = $this->removeSshKey($server)) !== null) {
            return $error;
        }

        if ($isArchive) {
            app(ServerTransferClaimer::class)->forgetDnsRecords($server);
        }
        // Applications that use the server only as an additional destination stay; they lose this server.
        // Another instance manages a transferred server, so the containers stay as they are there.
        $server->detachAdditionalApplications(stopContainers: $options['remove_resources_from_server']);

        $server->delete();
        DeleteServer::dispatch(
            $server->id,
            $options['delete_from_hetzner'],
            $server->hetzner_server_id,
            $server->cloud_provider_token_id,
            $server->team_id,
            $options['delete_from_vultr'],
            $server->vultr_instance_id,
            $options['delete_from_digitalocean'],
            $server->digitalocean_droplet_id,
            $options['delete_from_hostinger'],
            $server->hostinger_virtual_machine_id,
            $options['remove_resources_from_server'],
            $shouldRemoveSshKey,
        );

        return null;
    }

    /**
     * The key is removed before the server record, while the connection still works.
     * Resources must be deleted first, because their delete jobs need the connection.
     *
     * @return string|null the error message, or null when the key was removed (or another server still uses it)
     */
    private function removeSshKey(Server $server): ?string
    {
        if ($server->definedResources()->isNotEmpty()) {
            return 'Delete the resources of the server first, then delete the server and remove the SSH key.';
        }
        if (! $server->settings->is_reachable) {
            return 'The server is not reachable, so the SSH key cannot be removed from it. Clear the option to delete the server without removing the key.';
        }

        $context = [
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
            'private_key_uuid' => $server->privateKey?->uuid,
        ];
        try {
            $removed = DeleteServer::stopSentinelAndRemoveSshKey($server);
        } catch (\Throwable $e) {
            auditLog('ui.server.ssh_key_removed', [...$context, 'result' => 'failed'], 'warning');

            return 'The SSH key was not removed from the server, so the server was not deleted. Clear the option to delete the server without removing the key.<br><br>Error: '.htmlspecialchars(remove_iip($e->getMessage()), ENT_QUOTES, 'UTF-8');
        }
        auditLog('ui.server.ssh_key_removed', [...$context, 'result' => $removed ? 'removed' : 'kept_for_other_server']);

        return null;
    }
}
