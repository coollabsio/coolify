<?php

namespace App\Actions\Server;

use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The options of the "Delete server" confirmation. Livewire\Server\Delete and its Svelte version
 * (Web\Server\ServerDangerController) show these checkboxes.
 */
class BuildServerDeleteCheckboxes
{
    use AsAction;

    /**
     * @return list<array{id: string, label: string, default_warning: string}>
     */
    public function handle(Server $server): array
    {
        $checkboxes = [];

        $resourcesToDelete = $server->primaryResources();

        if ($resourcesToDelete->isNotEmpty() && ! $server->isTransferredAway()) {
            $checkboxes[] = [
                'id' => 'force_delete_resources',
                'label' => "Delete all resources ({$resourcesToDelete->count()} total): ".$resourcesToDelete->pluck('name')->map(fn ($name): string => e((string) $name))->implode(', '),
                'default_warning' => 'Server cannot be deleted while it has resources.',
            ];
            $checkboxes[] = [
                'id' => 'remove_resources_from_server',
                'label' => 'Also remove the containers, volumes, and files of these resources from the server',
                'default_warning' => 'The resources are deleted only from Coolify. Their containers, volumes, and files stay on the server and keep running.',
            ];
        }

        $canDeleteFromProvider = ! $server->isTransferredAway();

        if ($canDeleteFromProvider && $server->definedResources()->isEmpty() && AuthorizedKeys::canRunOn($server) && $server->settings->is_reachable) {
            $checkboxes[] = [
                'id' => 'remove_ssh_key',
                'label' => 'Remove the public key of this server\'s SSH key from ~/.ssh/authorized_keys on the server',
                'default_warning' => 'The public key stays on the server, so this SSH key can still log in.',
            ];
        }

        if ($canDeleteFromProvider && $server->hetzner_server_id) {
            $checkboxes[] = [
                'id' => 'delete_from_hetzner',
                'label' => 'Also delete server from Hetzner Cloud',
                'default_warning' => 'The actual server on Hetzner Cloud will NOT be deleted.',
            ];
        }

        if ($canDeleteFromProvider && $server->vultr_instance_id) {
            $checkboxes[] = [
                'id' => 'delete_from_vultr',
                'label' => 'Also delete server from Vultr',
                'default_warning' => 'The actual server on Vultr will NOT be deleted.',
            ];
        }

        if ($canDeleteFromProvider && $server->digitalocean_droplet_id) {
            $checkboxes[] = [
                'id' => 'delete_from_digitalocean',
                'label' => 'Also delete droplet from DigitalOcean',
                'default_warning' => 'The actual droplet on DigitalOcean will NOT be deleted.',
            ];
        }

        if ($canDeleteFromProvider && $server->hostinger_virtual_machine_id) {
            $checkboxes[] = [
                'id' => 'delete_from_hostinger',
                'label' => 'Also delete VPS from Hostinger (at the end of the paid period)',
                'default_warning' => 'The VPS on Hostinger will NOT be deleted, and Hostinger will keep billing for it.',
            ];
        }

        return $checkboxes;
    }
}
