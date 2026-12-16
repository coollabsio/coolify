<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\Server\BuildServerDeleteCheckboxes;
use App\Actions\Server\RemoveServer;
use App\Http\Controllers\Controller;
use App\Models\Application;
use App\Models\Server;
use App\Support\ServerLayout;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Collection;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the server "Danger Zone" page (Livewire\Server\Delete).
 */
class ServerDangerController extends Controller
{
    public function show(Request $request, string $server_uuid): Response
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $isArchive = $server->isTransferredAway();
        $resourcesToDelete = $server->primaryResources();
        $detachedApplications = $server->additionalApplications();

        return Inertia::render('Server/Danger', [
            'title' => Str::limit($server->name, 10).' > Delete Server | Coolify',
            ...ServerLayout::props($server, $request),
            'server' => [
                'name' => $server->name,
                'isCoolifyHost' => (bool) $server->is_coolify_host,
                'isTransferredAway' => $isArchive,
                'isReachable' => (bool) $server->settings->is_reachable,
                'isHostinger' => (bool) $server->hostinger_virtual_machine_id,
            ],
            'resourcesToDelete' => $isArchive ? [] : $resourcesToDelete->pluck('name')->values()->all(),
            'detachedApplications' => $detachedApplications
                ->map(fn (Application $application): array => [
                    'name' => $application->name,
                    'serverName' => (string) data_get($application, 'destination.server.name'),
                ])
                ->values()
                ->all(),
            'deleteConfirmation' => [
                'checkboxes' => collect(BuildServerDeleteCheckboxes::run($server))
                    ->map(fn (array $checkbox): array => [
                        'id' => $checkbox['id'],
                        'label' => $checkbox['label'],
                        'defaultWarning' => $checkbox['default_warning'],
                        // The initial state is the Livewire property of the same name.
                        'checked' => RemoveServer::DEFAULT_OPTIONS[$checkbox['id']] ?? false,
                    ])
                    ->values()
                    ->all(),
                'actions' => $this->deleteActions($server, $detachedApplications),
                'warningMessage' => $this->warningMessage($server),
            ],
            'urls' => [
                'delete' => route('server.delete.destroy', ['server_uuid' => $server->uuid], absolute: false),
            ],
        ]);
    }

    /**
     * Livewire\Server\Delete::delete(). Answers in the contract of components/ui/ModalConfirmation.svelte: 422 for a
     * wrong password, a JSON toast for a refused delete (the dialog closes, like the Livewire error event), and a
     * redirect to the server list after the delete.
     */
    public function destroy(Request $request, string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('delete', $server);

        $request->validate([
            'selectedActions' => ['sometimes', 'array'],
            'selectedActions.*' => ['string'],
        ]);
        ensurePasswordConfirmation($request->input('password'));

        try {
            $error = RemoveServer::run($server, $this->options($server, $request->input('selectedActions', [])));
        } catch (\Throwable $e) {
            $error = e($e->getMessage());
        }
        if ($error !== null) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => $error]]);
        }

        return response()->json(['redirect' => route('server.index', absolute: false)]);
    }

    /**
     * The options as the Livewire component gets them: modal-confirmation.blade.php sets the property of each shown
     * checkbox to its state, and Delete::delete() sets all options from `selectedActions` when one is checked.
     *
     * @param  array<int, string>  $selectedActions
     * @return array<string, bool>
     */
    private function options(Server $server, array $selectedActions): array
    {
        $options = RemoveServer::DEFAULT_OPTIONS;
        if ($selectedActions !== []) {
            foreach (array_keys($options) as $id) {
                $options[$id] = in_array($id, $selectedActions, true);
            }

            return $options;
        }
        foreach (BuildServerDeleteCheckboxes::run($server) as $checkbox) {
            $options[$checkbox['id']] = false;
        }

        return $options;
    }

    /**
     * @param  Collection<int, Application>  $detachedApplications
     * @return list<string>
     */
    private function deleteActions(Server $server, $detachedApplications): array
    {
        $deleteActions = $server->isTransferredAway()
            ? ['This server and the records of its resources will be permanently deleted from this Coolify instance. Nothing on the server changes.']
            : ['This server will be permanently deleted from Coolify.'];
        foreach ($detachedApplications as $application) {
            $deleteActions[] = "Application {$application->name} will be removed from this server and will keep running on ".data_get($application, 'destination.server.name').'.';
        }

        return $deleteActions;
    }

    /**
     * The warning of the confirmation (HTML), as livewire/server/delete.blade.php builds it.
     */
    private function warningMessage(Server $server): ?string
    {
        $deleteWarningMessage = null;
        if ($server->isTransferredAway()) {
            $deleteWarningMessage = '<strong>This removes the option to undo the transfer.</strong><br>'
                .'This archive is the copy that "Transfer back" and "Take back" use. '
                .'Delete it only when the transfer works and you do not need to undo it.';
        }
        if ($server->hostinger_virtual_machine_id && ! $server->isTransferredAway()) {
            $deleteWarningMessage = '<strong>Hostinger deletes a VPS only at the end of its paid period.</strong><br>'
                .'If you select to delete the VPS from Hostinger, Coolify turns off its auto-renewal. '
                .'The VPS keeps running until the paid period ends. Then Hostinger deletes it with all its data. '
                .'To delete it now or to request a refund, '
                .'<a class="underline font-semibold" href="https://hpanel.hostinger.com/" target="_blank" rel="noopener noreferrer">cancel the VPS in hPanel</a>.';
        }

        return $deleteWarningMessage;
    }
}
