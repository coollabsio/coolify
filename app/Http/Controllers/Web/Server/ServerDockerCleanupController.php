<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\Server\LoadDockerCleanupStatus;
use App\Actions\Server\StartDockerCleanup;
use App\Actions\Server\UpdateDockerCleanupSettings;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Server\Concerns\AnswersWithServerPage;
use App\Models\DockerCleanupExecution;
use App\Models\Server;
use App\Support\ServerLayout;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;
use Symfony\Component\HttpFoundation\StreamedResponse;

/**
 * The Svelte (Inertia) version of the "Docker Cleanup" page of a server (Livewire\Server\DockerCleanup with its
 * Livewire\Server\DockerCleanupExecutions list).
 */
class ServerDockerCleanupController extends Controller
{
    use AnswersWithServerPage;

    /** Livewire DockerCleanupExecutions: the 20 latest executions. */
    private const EXECUTIONS_SHOWN = 20;

    /**
     * @param  array<string, mixed>|null  $form  the form after a request (the Livewire properties); null: the saved values
     * @param  array<string, string>  $errors
     */
    public function show(Request $request, string $server_uuid, ?array $form = null, array $errors = []): Response|RedirectResponse
    {
        // Livewire mount(): another team's or a missing server opens the server list.
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->first();
        if (! $server) {
            return redirect()->route('server.index');
        }
        $parameters = ['server_uuid' => $server->uuid];

        $props = [
            'title' => Str::limit($server->name, 10).' > Docker Cleanup | Coolify',
            ...ServerLayout::props($server, $request),
            'canUpdate' => Gate::allows('update', $server),
            'isCloud' => isCloud(),
            'cleanupStatus' => LoadDockerCleanupStatus::run($server),
            'form' => $form ?? UpdateDockerCleanupSettings::values($server),
            // Livewire DockerCleanupExecutions::mount() authorizes `view`.
            'executions' => Gate::allows('view', $server) ? $this->executionRows($server) : [],
            'urls' => [
                'update' => route('server.docker-cleanup.update', $parameters, absolute: false),
                'run' => route('server.docker-cleanup.run', $parameters, absolute: false),
                'executions' => route('server.docker-cleanup.executions', $parameters, absolute: false),
                // The client appends /{execution uuid}.
                'download' => route('server.docker-cleanup', $parameters, absolute: false).'/executions',
            ],
        ];
        if ($errors !== []) {
            $props['errors'] = $errors;
        }

        return Inertia::render('Server/DockerCleanup', $props);
    }

    /**
     * Livewire DockerCleanup::submit() and instantSave(): every field is saved, then "Server updated.".
     */
    public function update(Request $request, string $server_uuid): Response|RedirectResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $input = collect(UpdateDockerCleanupSettings::RULES)->keys()
            ->mapWithKeys(fn (string $field): array => [$field => is_scalar($request->input($field)) ? $request->input($field) : null])
            ->all();
        // Like the Livewire properties, a refused save keeps the values that the user entered.
        $form = $input;
        $errors = [];
        try {
            $this->authorize('update', $server);
            UpdateDockerCleanupSettings::run($server, $input);
            $form = null;
            $this->flashToast('success', 'Server updated.');
        } catch (ValidationException $e) {
            $errors = collect($e->errors())->map(fn (array $messages): string => $messages[0])->all();
            $this->flashToast('error', e($e->getMessage()));
        } catch (\InvalidArgumentException $e) {
            // Livewire puts the saved frequency back.
            $form['dockerCleanupFrequency'] = $server->settings->docker_cleanup_frequency;
            $this->flashToast('error', e($e->getMessage()));
        } catch (\Throwable $e) {
            $this->flashToast('error', e($e->getMessage()));
        }

        return $this->show($this->pageRequest($request, 'server.docker-cleanup'), $server_uuid, $form, $errors);
    }

    /**
     * Livewire DockerCleanup::manualCleanup(), confirmed in the dialog (no password).
     * The unused volumes and networks options are saved at once on the page, so the saved values apply.
     */
    public function run(string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('update', $server);
        try {
            StartDockerCleanup::run($server, (bool) $server->settings->delete_unused_volumes, (bool) $server->settings->delete_unused_networks);
        } catch (\Throwable $e) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($e->getMessage())]]);
        }

        return response()->json(['toast' => ['type' => 'success', 'title' => 'Success', 'description' => StartDockerCleanup::STARTED_MESSAGE]]);
    }

    /**
     * Livewire DockerCleanupExecutions refreshExecutions() / polling() / selectExecution(): the list, and the output
     * of the opened execution. POST, so that SwitchToResourceTeam does not switch the team on each poll.
     *
     * @return JsonResponse {executions: list<array<string, mixed>>, selected: array<string, mixed>|null}
     */
    public function executions(Request $request, string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('view', $server);
        $validated = $request->validate(['selected' => ['nullable', 'integer']]);

        $selected = isset($validated['selected'])
            ? $server->dockerCleanupExecutions()->find($validated['selected'])
            : null;

        return response()->json([
            'executions' => $this->executionRows($server),
            'selected' => $selected ? [
                'id' => $selected->id,
                'status' => $selected->status,
                'message' => (string) $selected->message,
                'cleanupLog' => collect(json_decode((string) $selected->cleanup_log, true) ?: [])
                    ->map(fn ($result): array => [
                        'command' => (string) data_get($result, 'command'),
                        'output' => filled(trim((string) data_get($result, 'output', ''))) ? (string) data_get($result, 'output') : 'No output returned.',
                    ])->values()->all(),
            ] : null,
        ]);
    }

    /**
     * Livewire DockerCleanupExecutions::downloadLogs(): the output of an execution of this server as a file.
     */
    public function download(string $server_uuid, string $execution_uuid): StreamedResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('view', $server);
        $execution = $server->dockerCleanupExecutions()->where('uuid', $execution_uuid)->firstOrFail();

        return response()->streamDownload(function () use ($execution) {
            echo $execution->message;
        }, "docker-cleanup-{$execution->uuid}.log");
    }

    /**
     * @return list<array{id: int, uuid: string, status: string, statusLabel: string, startedAt: string, summary: string, hasMessage: bool}>
     */
    private function executionRows(Server $server): array
    {
        return $server->dockerCleanupExecutions()
            ->orderBy('created_at', 'desc')
            ->take(self::EXECUTIONS_SHOWN)
            ->get()
            ->map(fn (DockerCleanupExecution $execution): array => [
                'id' => $execution->id,
                'uuid' => $execution->uuid,
                'status' => (string) $execution->status,
                'statusLabel' => match ($execution->status) {
                    'success' => 'Success',
                    'running' => 'In progress',
                    'failed' => 'Failed',
                    default => str((string) $execution->status)->headline()->value(),
                },
                'startedAt' => formatDateInServerTimezone(data_get($execution, 'created_at', now()), $server),
                'summary' => $execution->status === 'running'
                    ? 'Cleanup is currently running'
                    : calculateDuration(data_get($execution, 'created_at'), data_get($execution, 'finished_at'))
                        .' · finished '.Carbon::parse(data_get($execution, 'finished_at'))->diffForHumans(),
                'hasMessage' => strlen((string) $execution->message) > 0,
            ])
            ->values()
            ->all();
    }
}
