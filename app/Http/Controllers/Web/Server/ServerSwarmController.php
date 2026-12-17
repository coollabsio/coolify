<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\Server\UpdateServerSwarmRoles;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Server\Concerns\AnswersWithServerPage;
use App\Http\Controllers\Web\Server\Concerns\ToastsHandledErrors;
use App\Models\Server;
use App\Support\ServerLayout;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the "Swarm" page of a server (Livewire\Server\Swarm).
 */
class ServerSwarmController extends Controller
{
    use AnswersWithServerPage;
    use ToastsHandledErrors;

    /**
     * @param  array{isSwarmManager: bool, isSwarmWorker: bool}|null  $form  the roles after a refused save (the Livewire properties)
     */
    public function show(Request $request, string $server_uuid, ?array $form = null): Response|RedirectResponse
    {
        // Livewire mount(): another team's or a missing server opens the server list.
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->first();
        if (! $server) {
            return redirect()->route('server.index');
        }

        return Inertia::render('Server/Swarm', [
            'title' => Str::limit($server->name, 10).' > Swarm | Coolify',
            ...ServerLayout::props($server, $request),
            'canUseSwarm' => $server->team->usesSwarm(),
            'canUpdate' => Gate::allows('update', $server),
            'deprecation' => (string) config('deprecations.swarm'),
            // The listboxes are disabled by the saved roles, like $server->settings in the Blade view.
            'saved' => [
                'isSwarmManager' => (bool) $server->settings->is_swarm_manager,
                'isSwarmWorker' => (bool) $server->settings->is_swarm_worker,
            ],
            'form' => $form ?? [
                'isSwarmManager' => (bool) $server->settings->is_swarm_manager,
                'isSwarmWorker' => (bool) $server->settings->is_swarm_worker,
            ],
            'url' => route('server.swarm.update', ['server_uuid' => $server->uuid], absolute: false),
        ]);
    }

    /**
     * Livewire Swarm::instantSave().
     */
    public function update(Request $request, string $server_uuid): Response|RedirectResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $request->validate([
            'isSwarmManager' => ['required', 'boolean'],
            'isSwarmWorker' => ['required', 'boolean'],
        ]);
        $form = [
            'isSwarmManager' => $request->boolean('isSwarmManager'),
            'isSwarmWorker' => $request->boolean('isSwarmWorker'),
        ];
        try {
            $this->authorize('update', $server);
            UpdateServerSwarmRoles::run($server, $form['isSwarmManager'], $form['isSwarmWorker']);
            $form = null;
            $this->flashToast('success', 'Swarm settings updated.');
        } catch (\Throwable $e) {
            // Livewire keeps the chosen roles in its properties after an error.
            $this->flashToast('error', $this->handledErrorMessage($e));
        }

        return $this->show($this->pageRequest($request, 'server.swarm'), $server_uuid, $form);
    }
}
