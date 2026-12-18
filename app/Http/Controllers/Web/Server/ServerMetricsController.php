<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\Server\LoadServerMetrics;
use App\Actions\Server\UpdateServerMetricsSettings;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Server\Concerns\AnswersWithServerPage;
use App\Http\Controllers\Web\Server\Concerns\ToastsHandledErrors;
use App\Models\Server;
use App\Support\ServerLayout;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Support\Str;
use Illuminate\Validation\Rule;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the "Metrics" page of a server (Livewire\Server\Charts). The charts read their
 * series from data(); the settings form and the metrics toggle answer with the page.
 */
class ServerMetricsController extends Controller
{
    use AnswersWithServerPage;
    use ToastsHandledErrors;

    /**
     * @param  array<string, mixed>|null  $form  the form after a refused save (the Livewire properties); null: the saved values
     */
    public function show(Request $request, string $server_uuid, ?array $form = null): Response
    {
        $server = $this->server($server_uuid);
        $metricsEnabled = $server->isMetricsEnabled();

        return Inertia::render('Server/Metrics', [
            'title' => Str::limit($server->name, 10).' > Metrics | Coolify',
            ...ServerLayout::props($server, $request),
            'metricsEnabled' => $metricsEnabled,
            'sentinelEnabled' => $server->isSentinelEnabled(),
            'canUpdate' => Gate::allows('update', $server),
            'form' => $form ?? [
                'sentinelMetricsRefreshRateSeconds' => $server->settings->sentinel_metrics_refresh_rate_seconds,
                'sentinelMetricsHistoryDays' => $server->settings->sentinel_metrics_history_days,
                'sentinelPushIntervalSeconds' => $server->settings->sentinel_push_interval_seconds,
            ],
            'urls' => [
                'save' => route('server.metrics.save', ['server_uuid' => $server->uuid], absolute: false),
                'toggle' => route('server.metrics.toggle', ['server_uuid' => $server->uuid], absolute: false),
                'data' => route('server.metrics.data', ['uuid' => $server->uuid], absolute: false),
                'sentinel' => route('server.sentinel', ['server_uuid' => $server->uuid], absolute: false),
            ],
        ]);
    }

    /**
     * Livewire Charts::loadData() (also pollData() and setInterval()). Not under server/{server_uuid}, so that
     * SwitchToResourceTeam does not switch the session team on each refresh. Like the Livewire page, any member
     * of the team of the server may read the metrics.
     */
    public function data(Request $request, string $uuid): JsonResponse
    {
        $server = $this->server($uuid);
        $validated = $request->validate([
            'interval' => ['required', 'integer', Rule::in(LoadServerMetrics::INTERVALS)],
        ]);
        $interval = (int) $validated['interval'];
        // Livewire pollData(): one read per refresh period (5 s up to one hour, else 60 s) with one second of slack, per
        // user, target, and range. A throttled read answers without data, so the charts keep the data that they show.
        $seconds = $interval <= 60 ? 5 : 60;
        $key = 'metrics-poll:'.$request->user()->id.':server:'.$server->uuid.':'.$interval;
        if (RateLimiter::attempt($key, 1, fn () => true, $seconds - 1) === false) {
            return response()->json(['throttled' => true, 'retryAfter' => max(1, RateLimiter::availableIn($key))]);
        }

        try {
            return response()->json(LoadServerMetrics::run($server, $interval));
        } catch (\Throwable $e) {
            // Livewire handleError(): an error toast; the charts keep their data.
            return response()->json(['message' => $this->handledErrorMessage($e)], 422);
        }
    }

    /**
     * Livewire Charts::saveMetricsSettings().
     */
    public function save(Request $request, string $server_uuid): Response
    {
        $server = $this->server($server_uuid);
        $form = collect(UpdateServerMetricsSettings::RULES)->keys()
            ->mapWithKeys(fn (string $field): array => [$field => is_scalar($request->input($field)) ? $request->input($field) : null])
            ->all();
        try {
            $this->authorize('update', $server);
            UpdateServerMetricsSettings::run($server, $form);
            $form = null;
            $this->flashToast('success', 'Metrics settings updated. Restarting Sentinel.');
        } catch (\Throwable $e) {
            // Like the Livewire properties, a refused save keeps the values that the user entered.
            $this->flashToast('error', $this->handledErrorMessage($e));
        }

        return $this->show($this->pageRequest($request, 'server.metrics'), $server_uuid, $form);
    }

    /**
     * Livewire Charts::toggleMetrics().
     */
    public function toggle(Request $request, string $server_uuid): Response
    {
        $server = $this->server($server_uuid);
        try {
            $this->authorize('update', $server);
            $enabled = UpdateServerMetricsSettings::make()->toggle($server);
            $this->flashToast('success', $enabled ? 'Metrics enabled. Starting Sentinel.' : 'Metrics disabled. Restarting Sentinel.');
        } catch (\Throwable $e) {
            $this->flashToast('error', $this->handledErrorMessage($e));
        }

        return $this->show($this->pageRequest($request, 'server.metrics'), $server_uuid);
    }

    /**
     * The Livewire mount(): handleError() turns a missing server into a 404.
     */
    private function server(string $uuid): Server
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($uuid)->first();
        abort_if($server === null, 404);

        return $server;
    }
}
