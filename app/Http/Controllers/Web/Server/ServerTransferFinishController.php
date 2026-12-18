<?php

namespace App\Http\Controllers\Web\Server;

use App\Http\Controllers\Controller;
use App\Jobs\CheckTransferFinishStepsJob;
use App\Models\Server;
use App\Services\ServerTransfer\TransferFinishChecklist;
use Illuminate\Http\Exceptions\ThrottleRequestsException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Carbon;

/**
 * The Svelte version of the "Finish the transfer" list of the General page of a server (Livewire\Server\TransferFinish).
 * Every action answers the new list (`transferFinish`) and the toasts. The POST routes do not switch the session team.
 */
class ServerTransferFinishController extends Controller
{
    /**
     * The `transferFinish` prop: null when the server has no open list.
     *
     * @return array<string, mixed>|null
     */
    public static function data(Server $server, Request $request): ?array
    {
        $checklist = app(TransferFinishChecklist::class);
        if (! $checklist->isOpen($server)) {
            return null;
        }
        $finish = $checklist->of($server);
        $items = collect($finish['items'] ?? []);
        $isOpen = fn (array $item): bool => in_array($item['status'], TransferFinishChecklist::OPEN_STATUSES, true);
        $openItems = $items->filter($isOpen);
        $badges = [
            'action' => ['Needs action', 'warning'],
            'unchecked' => ['Cannot check', 'neutral'],
            'pending' => ['Not checked yet', 'neutral'],
        ];
        $lastCheckedAt = data_get($finish, 'last_checked_at');
        $parameters = ['server_uuid' => $server->uuid];

        return [
            'teamId' => $server->team_id,
            'openCount' => $openItems->count(),
            'totalCount' => $items->count(),
            'lastCheckedAt' => $lastCheckedAt ? Carbon::parse($lastCheckedAt)->format('H:i') : null,
            'openGroups' => collect(TransferFinishChecklist::GROUPS)
                ->map(fn (string $label, string $group): array => [
                    'label' => $label,
                    'items' => $openItems->filter(fn (array $item): bool => $checklist->groupOf($item) === $group)->map(function (array $step) use ($checklist, $badges): array {
                        [$link, $linkLabel] = $checklist->linkOf($step) ?? [null, null];
                        $manualOnly = ! $checklist->canCheck($step);
                        [$badgeLabel, $badgeType] = $badges[$step['status']] ?? ['Not checked yet', 'neutral'];

                        return [
                            'key' => (string) $step['key'],
                            'label' => (string) $step['label'],
                            'message' => $step['message'] ?? null,
                            'hint' => $step['hint'] ?? null,
                            'error' => $step['error'] ?? null,
                            'details' => array_values(array_map(fn (array $detail): array => ['label' => (string) $detail['label'], 'value' => (string) $detail['value']], $step['details'] ?? [])),
                            'badgeLabel' => $badgeLabel,
                            'badgeType' => $badgeType,
                            'fixLabel' => $checklist->fixLabel($step),
                            'manualOnly' => $manualOnly,
                            'link' => $link ? ['href' => $link, 'label' => $linkLabel, 'external' => str_starts_with($link, 'http')] : null,
                        ];
                    })->values()->all(),
                ])
                ->filter(fn (array $group): bool => $group['items'] !== [])
                ->values()
                ->all(),
            'doneItems' => $items->reject($isOpen)->map(fn (array $step): array => [
                'key' => (string) $step['key'],
                'label' => (string) $step['label'],
                'message' => $step['message'] ?? null,
            ])->values()->all(),
            'urls' => [
                'refresh' => route('server.transfer-finish.refresh', $parameters, absolute: false),
                'checkAll' => route('server.transfer-finish.check-all', $parameters, absolute: false),
                'step' => route('server.transfer-finish.step', $parameters, absolute: false),
                'finish' => route('server.transfer-finish.finish', $parameters, absolute: false),
            ],
        ];
    }

    /**
     * Livewire refreshSteps(): the panel load and its 15 s poll start the background checks when they are stale.
     */
    public function refresh(Request $request, string $server_uuid, TransferFinishChecklist $checklist): JsonResponse
    {
        $server = $this->server($request, $server_uuid);
        $this->authorize('view', $server);
        if ($request->user()->can('update', $server)) {
            $checklist->checkWhenStale($server);
        }

        return $this->answer($server->refresh(), $request);
    }

    /**
     * Livewire checkAllNow().
     */
    public function checkAll(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($request, $server_uuid);
        $this->authorize('update', $server);
        if ($error = $this->throttleConnectionCheck($server)) {
            return $this->answer($server, $request, [['error', null, e($error)]]);
        }
        CheckTransferFinishStepsJob::dispatch($server);

        return $this->answer($server, $request);
    }

    /**
     * Livewire checkStep(), fixStep(), and markStepDone() (`action` check, fix, done).
     */
    public function step(Request $request, string $server_uuid, TransferFinishChecklist $checklist): JsonResponse
    {
        $server = $this->server($request, $server_uuid);
        $this->authorize('update', $server);
        $validated = $request->validate([
            'action' => ['required', 'in:check,fix,done'],
            'key' => ['required', 'string', 'max:255'],
        ]);
        $key = $validated['key'];
        $toasts = [];

        try {
            if ($validated['action'] === 'check') {
                if (str_starts_with($key, 'server_connection:') && ($error = $this->throttleConnectionCheck($server))) {
                    return $this->answer($server, $request, [['error', null, e($error)]]);
                }
                $checklist->check($server, $key);
            } elseif ($validated['action'] === 'fix') {
                $item = $checklist->fix($server, $key);
                $toasts[] = [match ($item['status']) {
                    'ok' => 'success',
                    'pending' => 'info',
                    default => 'error',
                }, null, e($item['message'] ?? 'Done.')];
            } else {
                $checklist->markDone($server, $key);
            }
        } catch (\Throwable $e) {
            $toasts[] = ['error', null, e($e->getMessage())];
        }

        return $this->answer($server->refresh(), $request, $toasts);
    }

    /**
     * Livewire finishTransfer().
     */
    public function finish(Request $request, string $server_uuid, TransferFinishChecklist $checklist): JsonResponse
    {
        $server = $this->server($request, $server_uuid);
        $this->authorize('update', $server);
        try {
            $skipped = count($checklist->openItems($server));
            $checklist->finish($server, $request->user());
        } catch (\Throwable $e) {
            return $this->answer($server, $request, [['error', null, e($e->getMessage())]]);
        }

        auditLog('ui.server.transfer_finished', [
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'skipped_steps' => $skipped,
        ]);

        return $this->answer($server->refresh(), $request, [['success', null, 'The transfer is finished.']]);
    }

    /**
     * @param  list<array{0: string, 1: string|null, 2: string}>  $toasts
     */
    private function answer(Server $server, Request $request, array $toasts = []): JsonResponse
    {
        return response()->json(['transferFinish' => self::data($server, $request), 'toasts' => $toasts]);
    }

    /**
     * A connection check logs in to the server like a validation, so it counts against the same limit.
     */
    private function throttleConnectionCheck(Server $server): ?string
    {
        try {
            Server::throttleValidation($server->team_id, $server->ip);

            return null;
        } catch (ThrottleRequestsException $e) {
            return $e->getMessage();
        }
    }

    private function server(Request $request, string $uuid): Server
    {
        return Server::query()
            ->whereIn('team_id', $request->user()->teams()->pluck('teams.id'))
            ->where('uuid', $uuid)
            ->firstOrFail();
    }
}
