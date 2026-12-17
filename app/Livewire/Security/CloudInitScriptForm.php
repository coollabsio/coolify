<?php

namespace App\Livewire\Security;

use App\Actions\CloudInitScript\SaveCloudInitScript;
use App\Livewire\Concerns\CreatesInMountedTeam;
use App\Models\CloudInitScript;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class CloudInitScriptForm extends Component
{
    use AuthorizesRequests;
    use CreatesInMountedTeam;

    public bool $modal_mode = true;

    public ?int $scriptId = null;

    public string $name = '';

    public string $script = '';

    public function mount(?int $scriptId = null)
    {
        try {
            if ($scriptId) {
                $this->scriptId = $scriptId;
                $cloudInitScript = CloudInitScript::ownedByCurrentTeam()->findOrFail($scriptId);
                $this->authorize('update', $cloudInitScript);

                $this->name = $cloudInitScript->name;
                $this->script = $cloudInitScript->script;
            } else {
                $this->authorize('create', CloudInitScript::class);
            }
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    protected function rules(): array
    {
        return SaveCloudInitScript::rules();
    }

    protected function messages(): array
    {
        return SaveCloudInitScript::messages();
    }

    public function save()
    {
        $this->validate();

        try {
            if ($this->scriptId) {
                // Update existing script
                $cloudInitScript = CloudInitScript::ownedByCurrentTeam()->findOrFail($this->scriptId);
                $this->authorize('update', $cloudInitScript);

                SaveCloudInitScript::run($cloudInitScript, $this->name, $this->script, currentTeam()->id);

                $message = 'Cloud-init script updated successfully.';
            } else {
                // Create new script
                $this->authorize('create', CloudInitScript::class);
                $teamId = $this->mountedTeamId();

                SaveCloudInitScript::run(null, $this->name, $this->script, $teamId);

                $message = 'Cloud-init script created successfully.';
            }

            // Only reset fields if creating (not editing)
            if (! $this->scriptId) {
                $this->reset(['name', 'script']);
            }

            $this->dispatch('scriptSaved');
            $this->dispatch('success', $message);

            if ($this->modal_mode) {
                $this->dispatch('closeModal');
            }
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.security.cloud-init-script-form');
    }
}
