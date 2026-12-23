<?php

namespace App\Actions\CloudInitScript;

use App\Models\CloudInitScript;
use App\Rules\ValidCloudInitYaml;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Creates or updates a cloud-init script and writes its audit log entry. The Livewire forms
 * (Livewire\Security\CloudInitScriptForm, Livewire\Security\CloudInitScript\Show) and their Svelte version
 * (Web\Security\CloudInitScriptController) validate with rules() and messages() first. The caller authorizes
 * `create` or `update` and keeps a new script on the team that the form was opened for.
 */
class SaveCloudInitScript
{
    use AsAction;

    /**
     * @return array<string, mixed>
     */
    public static function rules(): array
    {
        return [
            'name' => 'required|string|max:255',
            'script' => ['required', 'string', new ValidCloudInitYaml],
        ];
    }

    /**
     * @return array<string, string>
     */
    public static function messages(): array
    {
        return [
            'name.required' => 'Script name is required.',
            'name.max' => 'Script name cannot exceed 255 characters.',
            'script.required' => 'Cloud-init script content is required.',
        ];
    }

    /**
     * @param  CloudInitScript|null  $cloudInitScript  null creates a script in $teamId
     */
    public function handle(?CloudInitScript $cloudInitScript, string $name, string $script, int $teamId): CloudInitScript
    {
        if ($cloudInitScript !== null) {
            $cloudInitScript->update([
                'name' => $name,
                'script' => $script,
            ]);

            auditLog('ui.cloud_init_script.updated', [
                'team_id' => $teamId,
                'cloud_init_script_id' => $cloudInitScript->id,
                'cloud_init_script_name' => $cloudInitScript->name,
            ]);

            return $cloudInitScript;
        }

        $cloudInitScript = CloudInitScript::create([
            'team_id' => $teamId,
            'name' => $name,
            'script' => $script,
        ]);

        auditLog('ui.cloud_init_script.created', [
            'team_id' => $teamId,
            'cloud_init_script_id' => $cloudInitScript->id,
            'cloud_init_script_name' => $cloudInitScript->name,
        ]);

        return $cloudInitScript;
    }
}
