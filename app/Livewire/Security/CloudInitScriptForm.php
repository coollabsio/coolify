<?php

namespace App\Livewire\Security;

use App\Livewire\Concerns\CreatesInMountedTeam;
use App\Models\CloudInitScript;
use App\Rules\ValidCloudInitYaml;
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
        return [
            'name' => 'required|string|max:255',
            'script' => ['required', 'string', new ValidCloudInitYaml],
        ];
    }

    protected function messages(): array
    {
        return [
            'name.required' => 'Script name is required.',
            'name.max' => 'Script name cannot exceed 255 characters.',
            'script.required' => 'Cloud-init script content is required.',
        ];
    }

    public function save()
    {
        $this->validate();

        try {
            if ($this->scriptId) {
                // Update existing script
                $cloudInitScript = CloudInitScript::ownedByCurrentTeam()->findOrFail($this->scriptId);
                $this->authorize('update', $cloudInitScript);

                $cloudInitScript->update([
                    'name' => $this->name,
                    'script' => $this->script,
                ]);

                auditLog('ui.cloud_init_script.updated', [
                    'team_id' => currentTeam()->id,
                    'cloud_init_script_id' => $cloudInitScript->id,
                    'cloud_init_script_name' => $cloudInitScript->name,
                ]);

                $message = 'Cloud-init script updated successfully.';
            } else {
                // Create new script
                $this->authorize('create', CloudInitScript::class);
                $teamId = $this->mountedTeamId();

                $cloudInitScript = CloudInitScript::create([
                    'team_id' => $teamId,
                    'name' => $this->name,
                    'script' => $this->script,
                ]);

                auditLog('ui.cloud_init_script.created', [
                    'team_id' => $teamId,
                    'cloud_init_script_id' => $cloudInitScript->id,
                    'cloud_init_script_name' => $cloudInitScript->name,
                ]);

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
