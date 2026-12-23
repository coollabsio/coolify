<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\Server\UpdateTrafficAnalyticsSettings;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Fleet\AnalyticsController;
use App\Http\Controllers\Web\Server\Concerns\AnswersWithServerPage;
use App\Http\Controllers\Web\Server\Concerns\ToastsHandledErrors;
use App\Models\Server;
use App\Support\ServerLayout;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the "Analytics" page of a server (Livewire\Server\Analytics\Show): the traffic
 * analytics settings (Livewire\Server\TrafficAnalyticsSettings, for users who may update the server) and the traffic
 * of the server (Livewire\Analytics with scopedServerUuid; components/analytics/TrafficAnalytics.svelte, whose data
 * comes from Web\Fleet\AnalyticsController).
 */
class ServerAnalyticsController extends Controller
{
    use AnswersWithServerPage;
    use ToastsHandledErrors;

    /**
     * @param  array<string, mixed>|null  $form  the settings form after a refused save (the Livewire properties); null: the saved values
     */
    public function show(Request $request, string $server_uuid, ?array $form = null): Response
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('view', $server);
        $enabled = $server->isTrafficAnalyticsEnabled();

        return Inertia::render('Server/Analytics', [
            'title' => Str::limit($server->name, 10).' > Analytics | Coolify',
            ...ServerLayout::props($server, $request),
            // @can('update', $server): the settings (with the MaxMind license key) are only for users who may update it.
            'settings' => Gate::allows('update', $server) ? [
                'enabled' => $enabled,
                'unsupportedReason' => $server->trafficAnalyticsUnsupportedReason(),
                'caddyRedeployNote' => UpdateTrafficAnalyticsSettings::caddyRedeployNote($server),
                'outdatedCaddyImage' => $server->outdatedCaddyProxyImage(),
                'recommendedCaddyImage' => Server::RECOMMENDED_CADDY_PROXY_IMAGE,
                'form' => $form ?? UpdateTrafficAnalyticsSettings::values($server),
                'urls' => [
                    'save' => route('server.analytics.save', ['server_uuid' => $server->uuid], absolute: false),
                    'toggle' => route('server.analytics.toggle', ['server_uuid' => $server->uuid], absolute: false),
                ],
            ] : null,
            'trafficEnabled' => $enabled,
            'dataUrl' => route('analytics.data', absolute: false),
            // :lazy="$server->isTrafficAnalyticsEnabled()": the Sentinel requests load after the page.
            'analytics' => $enabled
                ? Inertia::defer(fn (): array => AnalyticsController::state($request, $server->uuid))
                : AnalyticsController::state($request, $server->uuid),
        ]);
    }

    /**
     * Livewire TrafficAnalyticsSettings::saveTrafficAnalyticsSettings().
     */
    public function save(Request $request, string $server_uuid): Response
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $form = collect(UpdateTrafficAnalyticsSettings::values($server))
            ->map(fn (mixed $saved, string $field): mixed => is_scalar($request->input($field)) ? $request->input($field) : null)
            ->all();
        $form['isGeoipEnabled'] = $request->boolean('isGeoipEnabled');
        try {
            $this->authorize('update', $server);
            UpdateTrafficAnalyticsSettings::run($server, $form);
            $form = null;
            $this->flashToast('success', 'Traffic analytics settings updated. Restarting Sentinel.');
        } catch (\Throwable $e) {
            // Like the Livewire properties, a refused save keeps the values that the user entered.
            $this->flashToast('error', $this->handledErrorMessage($e));
        }

        return $this->show($this->pageRequest($request, 'server.analytics'), $server_uuid, $form);
    }

    /**
     * Livewire TrafficAnalyticsSettings::toggleTrafficAnalytics().
     */
    public function toggle(Request $request, string $server_uuid): Response
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        try {
            $this->authorize('update', $server);
            [$type, $message] = UpdateTrafficAnalyticsSettings::make()->toggle($server);
            $this->flashToast($type, e($message));
        } catch (\Throwable $e) {
            $this->flashToast('error', $this->handledErrorMessage($e));
        }

        return $this->show($this->pageRequest($request, 'server.analytics'), $server_uuid);
    }
}
