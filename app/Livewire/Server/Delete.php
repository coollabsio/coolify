<?php

namespace App\Livewire\Server;

use App\Actions\Server\BuildServerDeleteCheckboxes;
use App\Actions\Server\RemoveServer;
use App\Models\Server;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class Delete extends Component
{
    use AuthorizesRequests;

    public Server $server;

    public bool $delete_from_hetzner = false;

    public bool $delete_from_vultr = false;

    public bool $delete_from_digitalocean = false;

    public bool $delete_from_hostinger = false;

    public bool $force_delete_resources = false;

    public bool $remove_resources_from_server = true;

    public bool $remove_ssh_key = false;

    public function mount(string $server_uuid)
    {
        try {
            $this->server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function delete($password, $selectedActions = [])
    {
        if (! verifyPasswordConfirmation($password, $this)) {
            return 'The provided password is incorrect.';
        }

        if (! empty($selectedActions)) {
            $this->delete_from_hetzner = in_array('delete_from_hetzner', $selectedActions);
            $this->delete_from_vultr = in_array('delete_from_vultr', $selectedActions);
            $this->delete_from_digitalocean = in_array('delete_from_digitalocean', $selectedActions);
            $this->delete_from_hostinger = in_array('delete_from_hostinger', $selectedActions);
            $this->force_delete_resources = in_array('force_delete_resources', $selectedActions);
            $this->remove_resources_from_server = in_array('remove_resources_from_server', $selectedActions);
            $this->remove_ssh_key = in_array('remove_ssh_key', $selectedActions);
        }
        try {
            $this->authorize('delete', $this->server);
            $error = RemoveServer::run($this->server, [
                'delete_from_hetzner' => $this->delete_from_hetzner,
                'delete_from_vultr' => $this->delete_from_vultr,
                'delete_from_digitalocean' => $this->delete_from_digitalocean,
                'delete_from_hostinger' => $this->delete_from_hostinger,
                'force_delete_resources' => $this->force_delete_resources,
                'remove_resources_from_server' => $this->remove_resources_from_server,
                'remove_ssh_key' => $this->remove_ssh_key,
            ]);
            if ($error !== null) {
                $this->dispatch('error', $error);

                return;
            }

            return redirectRoute($this, 'server.index');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render()
    {
        // x-forms.checkbox renders the label as HTML.
        $checkboxes = array_map(
            fn (array $checkbox): array => [...$checkbox, 'label' => e($checkbox['label'])],
            BuildServerDeleteCheckboxes::run($this->server),
        );

        $resourcesToDelete = $this->server->primaryResources();
        $detachedApplications = $this->server->additionalApplications();

        return view('livewire.server.delete', [
            'checkboxes' => $checkboxes,
            'resourcesToDelete' => $resourcesToDelete,
            'detachedApplications' => $detachedApplications,
        ]);
    }
}
