<?php

namespace App\Livewire\Security\CloudInitScript;

use App\Actions\CloudInitScript\DeleteCloudInitScript;
use App\Actions\CloudInitScript\SaveCloudInitScript;
use App\Models\CloudInitScript;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class Show extends Component
{
    use AuthorizesRequests;

    public CloudInitScript $cloudInitScript;

    public bool $modalMode = false;

    public string $name = '';

    public string $script = '';

    protected function rules(): array
    {
        return SaveCloudInitScript::rules();
    }

    protected function messages(): array
    {
        return SaveCloudInitScript::messages();
    }

    public function mount(string $cloud_init_script_uuid, bool $modalMode = false): void
    {
        $this->modalMode = $modalMode;
        try {
            $this->cloudInitScript = CloudInitScript::ownedByCurrentTeam()
                ->whereUuid($cloud_init_script_uuid)
                ->firstOrFail();

            $this->authorize('view', $this->cloudInitScript);

            $this->name = $this->cloudInitScript->name;
            $this->script = $this->cloudInitScript->script;
        } catch (AuthorizationException) {
            abort(403, 'You do not have permission to view this cloud-init script.');
        } catch (\Throwable) {
            abort(404);
        }
    }

    public function save(): void
    {
        $this->authorize('update', $this->cloudInitScript);
        $this->validate();

        SaveCloudInitScript::run($this->cloudInitScript, $this->name, $this->script, $this->cloudInitScript->team_id);

        $this->dispatch('success', 'Cloud-init script updated successfully.');
        $this->dispatch('securityResourceChanged');
    }

    public function delete(): mixed
    {
        $this->authorize('delete', $this->cloudInitScript);

        DeleteCloudInitScript::run($this->cloudInitScript, $this->cloudInitScript->team_id);

        if ($this->modalMode) {
            $this->dispatch('securityResourceChanged');
            $this->dispatch('close-modal');

            return null;
        }

        return redirectRoute($this, 'security.cloud-init-scripts');
    }

    public function render()
    {
        return view('livewire.security.cloud-init-script.show');
    }
}
