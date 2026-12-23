<?php

namespace App\Livewire\Security;

use App\Actions\CloudInitScript\DeleteCloudInitScript;
use App\Models\CloudInitScript;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class CloudInitScripts extends Component
{
    use AuthorizesRequests;

    public $scripts;

    public function mount()
    {
        $this->authorize('viewAny', CloudInitScript::class);
        $this->loadScripts();
    }

    public function getListeners()
    {
        return [
            'scriptSaved' => 'loadScripts',
            'securityResourceChanged' => 'loadScripts',
        ];
    }

    public function loadScripts()
    {
        $this->authorize('viewAny', CloudInitScript::class);

        CloudInitScript::ownedByCurrentTeam()
            ->whereNull('uuid')
            ->get()
            ->each(function (CloudInitScript $script): void {
                $script->forceFill(['uuid' => new_public_id()])->save();
            });

        $this->scripts = CloudInitScript::ownedByCurrentTeam()->orderBy('created_at', 'desc')->get();
    }

    public function deleteScript(int $scriptId)
    {
        try {
            $script = CloudInitScript::ownedByCurrentTeam()->findOrFail($scriptId);
            $this->authorize('delete', $script);

            DeleteCloudInitScript::run($script, currentTeam()->id);
            $this->loadScripts();

            $this->dispatch('success', 'Cloud-init script deleted successfully.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.security.cloud-init-scripts');
    }
}
