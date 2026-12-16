<?php

namespace App\Http\Controllers\Web\Settings;

use App\Actions\Settings\SaveInstanceSettings;
use App\Http\Controllers\Controller;
use App\Models\Server;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the General instance settings page (Livewire\Settings\Index). Like its mount(),
 * only an instance admin opens it, and the localhost server is needed on a self-hosted instance. Every mutation
 * also authorizes `update` on the instance settings, like the Livewire actions. Each mutation answers with the
 * page itself (with a toast) instead of a redirect back, like StorageController.
 */
class GeneralController extends Controller
{
    /** The fields that the form sends (the ports are not in the form; they keep their saved values). */
    private const FORM_FIELDS = ['fqdn', 'is_dashboard_force_https_enabled', 'instance_name', 'public_ipv4', 'public_ipv6', 'instance_timezone', 'dev_helper_version'];

    /**
     * @param  array<int, array<string, mixed>>  $domainConflicts  the conflicts of a submit that was not saved
     */
    public function show(array $domainConflicts = []): Response|RedirectResponse
    {
        if (! isInstanceAdmin()) {
            return redirect()->route('dashboard');
        }
        $settings = instanceSettings();
        $this->localhost();

        return Inertia::render('Settings/Index', [
            'title' => 'Settings | Coolify',
            'settings' => [
                'fqdn' => $settings->fqdn,
                'is_dashboard_force_https_enabled' => (bool) $settings->is_dashboard_force_https_enabled,
                'instance_name' => $settings->instance_name,
                'public_ipv4' => $settings->public_ipv4,
                'public_ipv6' => $settings->public_ipv6,
                'instance_timezone' => $settings->instance_timezone,
                'dev_helper_version' => $settings->dev_helper_version,
            ],
            'timezones' => collect(timezone_identifiers_list())->sort()->values()->all(),
            // The "Development helper" section shows only in development (isDev()).
            'devHelper' => isDev() ? ['defaultVersion' => (string) config('constants.coolify.helper_version')] : null,
            'domainConflicts' => $domainConflicts,
            'urls' => [
                'save' => route('settings.index.save', absolute: false),
                'detectPublicIps' => route('settings.index.detect-public-ips', absolute: false),
            ],
        ]);
    }

    /**
     * Livewire\Settings\Index::submit(), and confirmDomainUsage() with `forceSaveDomains`.
     */
    public function save(Request $request): Response|RedirectResponse
    {
        if (! isInstanceAdmin()) {
            return redirect()->route('dashboard');
        }
        $settings = instanceSettings();
        $this->authorize('update', $settings);

        $values = $request->only(self::FORM_FIELDS);
        foreach (self::FORM_FIELDS as $field) {
            $values[$field] ??= null;
        }
        $values['public_port_min'] = $settings->public_port_min;
        $values['public_port_max'] = $settings->public_port_max;

        if (! is_string($values['instance_timezone']) || ! validate_timezone($values['instance_timezone'])) {
            return $this->answer($request, 'error', 'Invalid timezone.');
        }
        // Livewire adds a field error that the page does not show, and saves nothing.
        if ($settings->public_port_min > $settings->public_port_max) {
            return $this->answer($request);
        }

        try {
            $result = SaveInstanceSettings::run($settings, $this->localhost(), $values, $request->boolean('forceSaveDomains'));
        } catch (ValidationException $e) {
            // Livewire catches the exception in submit(): only an error toast, no field errors.
            return $this->answer($request, 'error', $e->getMessage());
        } catch (\Throwable $e) {
            return $this->answer($request, 'error', $e->getMessage());
        }

        if (! $result['saved']) {
            return $this->answer($request, $result['dnsError'] !== null ? 'error' : null, $result['dnsError'], escape: false, domainConflicts: $result['conflicts']);
        }
        if ($result['dnsError'] !== null) {
            return $this->answer($request, 'error', $result['dnsError'], escape: false);
        }

        return $this->answer($request, 'success', 'Instance settings updated successfully!');
    }

    /**
     * Livewire\Settings\Index::detectPublicIps().
     */
    public function detectPublicIps(Request $request): Response|RedirectResponse
    {
        if (! isInstanceAdmin()) {
            return redirect()->route('dashboard');
        }
        $settings = instanceSettings();
        $this->authorize('update', $settings);

        try {
            $detected = SaveInstanceSettings::detectPublicIps($settings);
        } catch (\Throwable $e) {
            return $this->answer($request, 'error', $e->getMessage());
        }
        if ($detected === []) {
            return $this->answer($request, 'error', 'Could not detect a public IP address.');
        }

        return $this->answer($request, 'success', 'Detected '.implode(' and ', $detected).'.');
    }

    /**
     * The localhost server on a self-hosted instance (Livewire mount: Server::findOrFail(0)), null on cloud.
     */
    private function localhost(): ?Server
    {
        return isCloud() ? null : Server::findOrFail(0);
    }

    /**
     * The page itself with an optional toast (title "Success" or "Error", like the Livewire success/error events).
     *
     * @param  'success'|'error'|null  $type
     * @param  array<int, array<string, mixed>>  $domainConflicts
     */
    private function answer(Request $request, ?string $type = null, ?string $description = null, bool $escape = true, array $domainConflicts = []): Response|RedirectResponse
    {
        if ($type !== null && $description !== null) {
            Inertia::flash('toast', [
                'type' => $type,
                'title' => $type === 'success' ? 'Success' : 'Error',
                // The DNS message is HTML of the server (links, line breaks), like in Livewire.
                'description' => $escape ? e($description) : $description,
            ]);
        }
        Inertia::resolveUrlUsing(fn (): string => $this->pageUrl($request));

        return $this->show($domainConflicts);
    }

    /**
     * The settings page with the query of the page that sent the form (for example ?ui=svelte).
     */
    private function pageUrl(Request $request): string
    {
        $referer = (string) $request->headers->get('referer');
        $query = parse_url($referer, PHP_URL_HOST) === $request->getHost() ? parse_url($referer, PHP_URL_QUERY) : null;

        return route('settings.index', absolute: false).($query ? '?'.$query : '');
    }
}
