<?php

namespace App\Http\Controllers\Web\Database;

use App\Http\Controllers\Controller;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;

/**
 * The Svelte (Inertia) version of the database backup routes of a service (Livewire Project\Service\DatabaseBackups:
 * service/{service_uuid}/{stack_service_uuid}/backups[/{backup_uuid}[/executions|/danger]]). The schedules of service
 * databases moved to the storage backups page of the service, so mount() always redirects; this does the same checks
 * in the same order and answers with the same redirects and errors.
 */
class ServiceDatabaseBackupsController extends Controller
{
    public function show(Request $request): RedirectResponse
    {
        $parameters = collect($request->route()->parameters())->except('backup_uuid')->all();
        $serviceParameters = collect($parameters)->only(['project_uuid', 'environment_uuid', 'service_uuid'])->all();
        // A full load with ?ui=svelte stays on the Svelte pages (like VolumeBackupController::serviceShow()).
        $query = $request->query('ui') === 'svelte' ? ['ui' => 'svelte'] : [];

        $project = currentTeam()
            ?->projects()
            ->select('id', 'uuid', 'team_id')
            ->where('uuid', $parameters['project_uuid'])
            ->first();
        abort_unless($project !== null, 404);
        $environment = $project->environments()
            ->select('id', 'uuid', 'name', 'project_id')
            ->where('uuid', $parameters['environment_uuid'])
            ->firstOrFail();
        $service = $environment->services()->whereUuid($parameters['service_uuid'])->firstOrFail();
        $this->authorize('view', $service);

        $database = $service->databases()->whereUuid($parameters['stack_service_uuid'])->first();
        if (! $database) {
            return redirect()->route('project.service.configuration', [...$serviceParameters, ...$query]);
        }
        if (! $database->isBackupSolutionAvailable() && ! $database->is_migrated) {
            return redirect()->route('project.service.index', [...$parameters, ...$query]);
        }

        $backupUuid = $request->route('backup_uuid');
        if ($backupUuid) {
            $database->scheduledBackups()->where('uuid', $backupUuid)->firstOrFail();
        }

        return redirect()->route('project.service.volume-backups.index', [...$serviceParameters, ...$query]);
    }
}
