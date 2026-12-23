<?php

namespace App\Actions\CloudInitScript;

use App\Models\CloudInitScript;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Deletes a cloud-init script and writes its audit log entry. Livewire\Security\CloudInitScripts,
 * Livewire\Security\CloudInitScript\Show, and Web\Security\CloudInitScriptController use it after they
 * authorize `delete`.
 */
class DeleteCloudInitScript
{
    use AsAction;

    public function handle(CloudInitScript $cloudInitScript, int $teamId): void
    {
        $scriptId = $cloudInitScript->id;
        $scriptName = $cloudInitScript->name;

        $cloudInitScript->delete();

        auditLog('ui.cloud_init_script.deleted', [
            'team_id' => $teamId,
            'cloud_init_script_id' => $scriptId,
            'cloud_init_script_name' => $scriptName,
        ]);
    }
}
