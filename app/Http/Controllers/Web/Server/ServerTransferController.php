<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\Server\StartServerTransfer;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Server\Concerns\AnswersWithServerPage;
use App\Http\Controllers\Web\Server\Concerns\ToastsHandledErrors;
use App\Models\Server;
use App\Services\ServerTransfer\ServerTransferMigrator;
use App\Support\ServerLayout;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the "Transfer" page of a server (Livewire\Server\Transfer).
 *
 * The transfer and the transfer back answer with the page. The state of a running transfer comes from status()
 * (Livewire: wire:poll.5s="refreshMigration").
 */
class ServerTransferController extends Controller
{
    use AnswersWithServerPage;
    use ToastsHandledErrors;

    /**
     * @param  array{targetUrl?: string, managerUrl?: string, thisInstanceUrl?: string}  $form  the fields after a request (the Livewire properties); the tokens are always empty
     * @param  list<string>  $lastWarnings  Livewire $lastWarnings after a request
     */
    public function show(Request $request, string $server_uuid, array $form = [], array $lastWarnings = []): Response|RedirectResponse
    {
        // Livewire mount(): a missing server is a 404 (handleError()); a user who may not update it opens the server list.
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        if (Gate::denies('update', $server)) {
            return redirect()->route('server.index');
        }

        $isLocalhost = (int) $server->id === 0;
        $managerUrl = data_get($server->server_metadata, 'transfer.target_instance_url');
        $defaultManagerUrl = is_string($managerUrl) && ! data_get($server->server_metadata, 'transfer.claimed_by_marker')
            && ServerTransferMigrator::isValidInstanceUrl($managerUrl) ? $managerUrl : '';

        return Inertia::render('Server/Transfer', [
            'title' => Str::limit($server->name, 10).' > Transfer | Coolify',
            ...ServerLayout::props($server, $request),
            'isLocalhost' => $isLocalhost,
            'transfer' => $isLocalhost ? null : [
                ...$this->state($server),
                'lastWarnings' => $lastWarnings,
            ],
            'form' => [
                'targetUrl' => $form['targetUrl'] ?? '',
                'managerUrl' => $form['managerUrl'] ?? $defaultManagerUrl,
                'thisInstanceUrl' => $form['thisInstanceUrl'] ?? rtrim((string) (instanceSettings()->fqdn ?: config('app.url')), '/'),
            ],
            'canUpdate' => Gate::allows('update', $server),
            'canTransfer' => Gate::allows('transfer', $server),
            'urls' => [
                'migrate' => route('server.transfer.migrate', ['server_uuid' => $server->uuid], absolute: false),
                'transferBack' => route('server.transfer.back', ['server_uuid' => $server->uuid], absolute: false),
                'status' => route('server.transfer.status', ['uuid' => $server->uuid], absolute: false),
            ],
        ]);
    }

    /**
     * Livewire Transfer::refreshMigration(). Not under server/{server_uuid}, so that SwitchToResourceTeam does not
     * switch the session team on each poll.
     */
    public function status(string $uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($uuid)->firstOrFail();
        $this->authorize('update', $server);

        return response()->json($this->state($server));
    }

    /**
     * Livewire Transfer::migrateServer().
     */
    public function migrate(Request $request, string $server_uuid): Response|RedirectResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $form = $this->form($request, ['targetUrl', 'managerUrl', 'thisInstanceUrl']);
        $lastWarnings = array_values(array_filter((array) $request->input('lastWarnings', []), 'is_string'));
        try {
            $this->authorize('transfer', $server);
            StartServerTransfer::run($server, $form['targetUrl'], $this->scalar($request, 'targetToken'));
            $lastWarnings = [];
            $this->flashToast('success', 'All checks passed. The transfer started.');
        } catch (\Throwable $e) {
            // A failed check is saved in the transfer log, so the page shows it.
            $this->flashToast('error', $this->handledErrorMessage($e));
        }

        return $this->show($this->pageRequest($request, 'server.transfer'), $server_uuid, $form, $lastWarnings);
    }

    /**
     * Livewire Transfer::transferBack().
     */
    public function transferBack(Request $request, string $server_uuid): Response|RedirectResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $form = $this->form($request, ['targetUrl', 'managerUrl', 'thisInstanceUrl']);
        $lastWarnings = array_values(array_filter((array) $request->input('lastWarnings', []), 'is_string'));
        try {
            $this->authorize('update', $server);
            StartServerTransfer::make()->back($server, $request->user(), $form['managerUrl'], $this->scalar($request, 'managerToken'), $form['thisInstanceUrl']);
            $this->flashToast('success', 'The other instance started the transfer back.');
        } catch (\Throwable $e) {
            $this->flashToast('error', $this->handledErrorMessage($e));
        }

        return $this->show($this->pageRequest($request, 'server.transfer'), $server_uuid, $form, $lastWarnings);
    }

    /**
     * The state that the Blade view reads from the server metadata.
     *
     * @return array<string, mixed>
     */
    private function state(Server $server): array
    {
        $metadata = $server->server_metadata;
        $migration = data_get($metadata, 'migration');
        $migration = is_array($migration) ? $migration : null;
        $status = data_get($migration, 'status');
        $transferredAway = $server->isTransferredAway();
        $markerConflict = $transferredAway ? null : data_get($metadata, 'transfer.owner_marker_conflict');
        $transferBackAt = data_get($metadata, 'transfer.transfer_back.requested_at');
        $targetServerUrl = data_get($migration, 'target_server_url');

        return [
            'exportId' => data_get($metadata, 'transfer.export_id'),
            'transferredAway' => $transferredAway,
            'markerConflict' => $markerConflict ? ['instanceUrl' => (string) (data_get($markerConflict, 'instance_url') ?: '')] : null,
            'transferBack' => $transferBackAt ? [
                'from' => (string) data_get($metadata, 'transfer.transfer_back.from'),
                'at' => Carbon::parse($transferBackAt)->format('H:i'),
            ] : null,
            'migration' => $migration === null ? null : [
                'status' => is_string($status) ? $status : null,
                'phase' => data_get($migration, 'phase'),
                'targetUrl' => (string) data_get($migration, 'target_url'),
                'error' => (string) data_get($migration, 'error'),
                'log' => collect((array) data_get($migration, 'log', []))->values()->map(fn (mixed $entry, int $index): array => [
                    'key' => $index.'-'.data_get($entry, 'at'),
                    'level' => (string) data_get($entry, 'level'),
                    'time' => Carbon::parse(data_get($entry, 'at'))->format('H:i:s'),
                    'message' => (string) data_get($entry, 'message'),
                ])->all(),
                // Livewire getPostTransferChecklistProperty(): only for a finished transfer.
                'checklist' => $status === 'succeeded' ? array_values(array_filter((array) data_get($migration, 'checklist', []), 'is_string')) : [],
                'hasTargetServerUrl' => (bool) $targetServerUrl,
                // Livewire getTargetServerUrlProperty(): the target sends it, so only an https link is shown.
                'targetServerUrl' => ServerTransferMigrator::isLinkableUrl($targetServerUrl) ? $targetServerUrl : null,
                // Livewire refreshMigration() keeps its warnings when the transfer has none.
                'warnings' => array_key_exists('warnings', $migration) ? array_values(array_filter((array) $migration['warnings'], 'is_string')) : null,
            ],
        ];
    }

    /**
     * @param  list<string>  $keys
     * @return array<string, string>
     */
    private function form(Request $request, array $keys): array
    {
        return collect($keys)->mapWithKeys(fn (string $key): array => [$key => $this->scalar($request, $key)])->all();
    }

    private function scalar(Request $request, string $key): string
    {
        $value = $request->input($key);

        return is_scalar($value) ? (string) $value : '';
    }
}
