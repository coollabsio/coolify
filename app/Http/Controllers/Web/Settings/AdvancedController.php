<?php

namespace App\Http\Controllers\Web\Settings;

use App\Actions\Settings\SetNodesEnabled;
use App\Actions\Settings\UpdateAdvancedSettings;
use App\Actions\Settings\UpdateFluxUrl;
use App\Actions\Settings\UpdateInstanceCustomTheme;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Server\Concerns\ToastsHandledErrors;
use App\Models\InstanceSettings;
use App\Rules\ValidCustomTheme;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;
use Symfony\Component\HttpFoundation\Response as HttpResponse;

/**
 * The Svelte (Inertia) version of the Advanced instance settings (Livewire\Settings\Advanced). Each mutation runs
 * the steps of the Livewire method in the same order (UpdateAdvancedSettings) and answers with the page: its
 * `form` prop is the state of the form after the request, as the Livewire properties would be (normalized
 * values after a save, the reverted download method after a refused storage).
 */
class AdvancedController extends Controller
{
    use ToastsHandledErrors;

    /**
     * The text fields that both forms send.
     */
    private const STRING_FIELDS = ['custom_dns_servers', 'allowed_ips', 'trusted_proxies', 'webhook_allowed_internal_hosts', 'domain_connect_private_key', 'image_cdn_url'];

    private const INTEGER_FIELDS = ['server_validation_rate_limit_seconds', 'server_validation_max_failures_per_ip', 'server_validation_max_failures_per_team'];

    /**
     * Like Livewire\Settings\Advanced::mount(), only instance admins see the page.
     */
    public function show(): Response|RedirectResponse
    {
        if (! isInstanceAdmin()) {
            return redirect()->route('dashboard');
        }

        return $this->render($this->savedForm(instanceSettings()));
    }

    /**
     * The Save button (Livewire submit()).
     */
    public function submit(Request $request): Response
    {
        $settings = instanceSettings();
        $this->authorize('update', $settings);

        $form = $this->submittedForm($request);
        if (is_string($form)) {
            return $this->failed($request, $this->savedForm($settings), $form);
        }

        try {
            Validator::make($form, UpdateAdvancedSettings::rules())->validate();

            $form['custom_dns_servers'] = UpdateAdvancedSettings::normalizeCustomDnsServers($form['custom_dns_servers']);
            $form['allowed_ips'] = UpdateAdvancedSettings::trimAllowedIps($form['allowed_ips']);
            $form['allowed_ips'] = UpdateAdvancedSettings::normalizeAllowedIps($form['allowed_ips']);

            $webhookAllowedInternalHosts = UpdateAdvancedSettings::normalizeWebhookAllowedInternalHosts($form['webhook_allowed_internal_hosts']);
            $form['webhook_allowed_internal_hosts'] = implode(',', $webhookAllowedInternalHosts);

            if (isCloud()) {
                $settings->server_validation_rate_limit_seconds = (int) $form['server_validation_rate_limit_seconds'];
                $settings->server_validation_max_failures_per_ip = (int) $form['server_validation_max_failures_per_ip'];
                $settings->server_validation_max_failures_per_team = (int) $form['server_validation_max_failures_per_team'];
            }

            if (isCloud() && filled($form['domain_connect_private_key'])) {
                $settings->domain_connect_private_key = UpdateAdvancedSettings::normalizeDomainConnectPrivateKey($form['domain_connect_private_key']);
                $form['domain_connect_private_key'] = null;
            }
        } catch (\Exception $e) {
            return $this->failed($request, $form, $e->getMessage());
        }

        return $this->save($request, $settings, $form, $webhookAllowedInternalHosts);
    }

    /**
     * A listbox with onChange="instantSave" (Livewire instantSave()): saves every field of the form as it is, with
     * only the `allowed_ips` check.
     */
    public function instantSave(Request $request): Response
    {
        $settings = instanceSettings();
        $this->authorize('update', $settings);

        $form = $this->submittedForm($request);
        if (is_string($form)) {
            return $this->failed($request, $this->savedForm($settings), $form);
        }

        return $this->save($request, $settings, $form);
    }

    /**
     * The "Remove key" button of Domain Connect (Livewire clearDomainConnectPrivateKey()), only on Coolify Cloud.
     */
    public function clearDomainConnectPrivateKey(Request $request): Response
    {
        $settings = instanceSettings();
        $this->authorize('update', $settings);
        $form = $this->submittedForm($request);
        $form = is_string($form) ? $this->savedForm($settings) : $form;

        if (! isCloud()) {
            return $this->render($form, $request);
        }

        try {
            $settings->domain_connect_private_key = null;
            UpdateAdvancedSettings::saveAndAudit($settings);
            $form['domain_connect_private_key'] = null;
        } catch (\Exception $e) {
            return $this->failed($request, $form, $e->getMessage());
        }

        Inertia::flash('toast', ['type' => 'success', 'title' => 'Success', 'description' => e('Domain Connect private key removed.')]);

        return $this->render($form, $request);
    }

    /**
     * The Nodes listbox (Livewire saveNodesEnabled()). The page loads again, so the navigation follows the setting.
     */
    public function saveNodesEnabled(Request $request): HttpResponse
    {
        $settings = instanceSettings();
        $this->authorize('update', $settings);
        $validated = $request->validate(['enabled' => ['required', 'boolean']]);

        try {
            SetNodesEnabled::run($settings, (bool) $validated['enabled']);
        } catch (\Exception $e) {
            return $this->failed($request, $this->savedForm($settings), $e->getMessage())->toResponse($request);
        }

        return Inertia::location($this->pageUrl($request));
    }

    /**
     * Save Flux URL (Livewire saveFluxUrl()): the toast, and the host as it was saved. An invalid value answers 422,
     * which the page shows as an error toast.
     */
    public function saveFluxUrl(Request $request): JsonResponse
    {
        $settings = instanceSettings();
        $this->authorize('update', $settings);
        $fields = $request->validate(['host' => ['nullable', 'string'], 'port' => ['nullable', 'string']]);
        $host = UpdateFluxUrl::normalizeHost($fields['host'] ?? null);

        try {
            $message = UpdateFluxUrl::run($settings, $host, $fields['port'] ?? null);
        } catch (ValidationException $e) {
            throw $e;
        } catch (\Exception $e) {
            return response()->json(['message' => $this->handledErrorMessage($e)], 422);
        }

        return response()->json([
            'host' => $host,
            'toast' => ['type' => 'success', 'title' => 'Success', 'description' => $message],
        ]);
    }

    /**
     * Default theme > Save theme (Livewire Settings\CustomTheme::saveCustomTheme()). A null code removes the theme.
     * Answers with the saved code, or 422 with the field error.
     */
    public function saveCustomTheme(Request $request): JsonResponse
    {
        $settings = instanceSettings();
        $this->authorize('update', $settings);
        $code = $request->input('code');
        if ($code !== null && ! is_string($code)) {
            return response()->json(['errors' => ['custom_theme' => 'The custom theme must be four hex colors, separated by commas.']], 422);
        }

        try {
            $customTheme = UpdateInstanceCustomTheme::run($settings, $code);
        } catch (ValidationException $e) {
            return response()->json(['errors' => ['custom_theme' => $e->validator->errors()->first('custom_theme')]], 422);
        }

        return response()->json([
            'customTheme' => $customTheme,
            'toast' => ['type' => 'success', 'title' => 'Success', 'description' => UpdateInstanceCustomTheme::successMessage($customTheme)],
        ]);
    }

    /**
     * Livewire instantSave() after its authorization.
     *
     * @param  array<string, mixed>  $form
     * @param  array<int, string>|null  $webhookAllowedInternalHosts
     */
    private function save(Request $request, InstanceSettings $settings, array $form, ?array $webhookAllowedInternalHosts = null): Response
    {
        $message = UpdateAdvancedSettings::allowedIpsError($form['allowed_ips']);
        if ($message !== null) {
            return $this->failed($request, $form, $message, ['allowed_ips' => $message]);
        }
        // Listboxes save without submit, so an unchecked typed value must never be stored.
        try {
            $form['trusted_proxies'] = UpdateAdvancedSettings::normalizeTrustedProxies($form['trusted_proxies']);
        } catch (\InvalidArgumentException $e) {
            return $this->failed($request, $form, $e->getMessage());
        }

        try {
            UpdateAdvancedSettings::fill($settings, $form, $webhookAllowedInternalHosts);
            UpdateAdvancedSettings::applyAvatarStorage($settings, $form['avatar_storage']);
            try {
                UpdateAdvancedSettings::applyFileDownloadStorage($settings, $form['file_download_storage']);
            } catch (\InvalidArgumentException $e) {
                $form['file_download_storage'] = 'stream';
                throw $e;
            } catch (\RuntimeException $e) {
                $form['file_download_storage'] = UpdateAdvancedSettings::fileDownloadStorageValue($settings);
                throw $e;
            }
            $previousUploadStorage = UpdateAdvancedSettings::uploadStorageValue($settings);
            try {
                $bucketProblems = UpdateAdvancedSettings::applyUploadStorage($settings, $form['upload_storage']);
            } catch (\InvalidArgumentException|\RuntimeException $e) {
                $form['upload_storage'] = $previousUploadStorage;
                throw $e;
            }
            UpdateAdvancedSettings::saveAndAudit($settings);
        } catch (\Exception $e) {
            return $this->failed($request, $form, $e->getMessage());
        }

        Inertia::flash('toast', ['type' => 'success', 'title' => 'Success', 'description' => e('Settings updated!')]);
        if ($bucketProblems !== []) {
            Inertia::flash('toasts', array_map(fn (string $problem): array => ['type' => 'warning', 'title' => 'Warning', 'description' => e($problem)], $bucketProblems));
        }

        return $this->render($form, $request);
    }

    /**
     * The boolean fields of the Svelte form. It has no Navigation setting (`is_wire_navigate_enabled` is about the
     * Livewire UI), so a save keeps the stored value.
     *
     * @return array<int, string>
     */
    private static function booleanFields(): array
    {
        return array_values(array_diff(UpdateAdvancedSettings::BOOLEAN_FIELDS, ['is_wire_navigate_enabled']));
    }

    /**
     * The form fields of the request with the types of the Livewire properties, or the error text when a field has
     * the wrong type.
     *
     * @return array<string, mixed>|string
     */
    private function submittedForm(Request $request): array|string
    {
        $rules = [
            ...array_fill_keys(self::booleanFields(), ['required', 'boolean']),
            'is_terminal_api_enabled' => ['required', 'boolean'],
            ...array_fill_keys(self::STRING_FIELDS, ['nullable', 'string']),
            ...array_fill_keys(self::INTEGER_FIELDS, ['nullable']),
            'avatar_storage' => ['required', 'string'],
            'file_download_storage' => ['required', 'string'],
            'upload_storage' => ['required', 'string'],
        ];
        $validator = Validator::make($request->only(array_keys($rules)), $rules);
        if ($validator->fails()) {
            return $validator->errors()->first();
        }

        $form = $validator->validated();
        foreach ([...self::booleanFields(), 'is_terminal_api_enabled'] as $field) {
            $form[$field] = filter_var($form[$field], FILTER_VALIDATE_BOOLEAN);
        }
        foreach (self::STRING_FIELDS as $field) {
            $form[$field] ??= null;
        }
        foreach (self::INTEGER_FIELDS as $field) {
            $value = $form[$field] ?? null;
            // The integer rules of a Save reject everything else with the Livewire message.
            $form[$field] = is_scalar($value) ? (string) $value : null;
        }

        return $form;
    }

    /**
     * The form as Livewire\Settings\Advanced::mount() fills it. The Domain Connect key is never sent to the browser.
     *
     * @return array<string, mixed>
     */
    private function savedForm(InstanceSettings $settings): array
    {
        return [
            'is_registration_enabled' => (bool) $settings->is_registration_enabled,
            'disable_registration_when_oauth_enabled' => (bool) $settings->disable_registration_when_oauth_enabled,
            'do_not_track' => (bool) $settings->do_not_track,
            'is_dns_validation_enabled' => (bool) $settings->is_dns_validation_enabled,
            'custom_dns_servers' => $settings->custom_dns_servers,
            'is_api_enabled' => (bool) $settings->is_api_enabled,
            'allowed_ips' => $settings->allowed_ips,
            'trusted_proxies' => $settings->trusted_proxies,
            'is_sponsorship_popup_enabled' => (bool) $settings->is_sponsorship_popup_enabled,
            'disable_two_step_confirmation' => (bool) $settings->disable_two_step_confirmation,
            'is_passkey_enabled' => (bool) ($settings->is_passkey_enabled ?? true),
            'is_mcp_server_enabled' => (bool) ($settings->is_mcp_server_enabled ?? false),
            'is_terminal_api_enabled' => (bool) ($settings->is_terminal_api_enabled ?? false),
            'webhook_allowed_internal_hosts' => collect($settings->webhook_allowed_internal_hosts ?? [])->implode(','),
            'webhook_allow_localhost' => (bool) ($settings->webhook_allow_localhost ?? false),
            'domain_connect_private_key' => null,
            'avatar_storage' => UpdateAdvancedSettings::avatarStorageValue($settings),
            'image_cdn_url' => $settings->image_cdn_url,
            'file_download_storage' => UpdateAdvancedSettings::fileDownloadStorageValue($settings),
            'upload_storage' => UpdateAdvancedSettings::uploadStorageValue($settings),
            'server_validation_rate_limit_seconds' => (string) $settings->server_validation_rate_limit_seconds,
            'server_validation_max_failures_per_ip' => (string) $settings->server_validation_max_failures_per_ip,
            'server_validation_max_failures_per_team' => (string) $settings->server_validation_max_failures_per_team,
        ];
    }

    /**
     * @param  array<string, mixed>  $form
     * @param  array<string, string>  $fieldErrors
     */
    private function failed(Request $request, array $form, string $message, array $fieldErrors = []): Response
    {
        Inertia::flash('toast', ['type' => 'error', 'title' => 'Error', 'description' => e($message)]);

        return $this->render($form, $request, $fieldErrors);
    }

    /**
     * @param  array<string, mixed>  $form
     * @param  array<string, string>  $fieldErrors
     */
    private function render(array $form, ?Request $request = null, array $fieldErrors = []): Response
    {
        if ($request !== null) {
            Inertia::resolveUrlUsing(fn (): string => $this->pageUrl($request));
        }

        $settings = instanceSettings()->refresh();
        $isCloud = isCloud();
        // A key that the admin typed is not sent back: the browser keeps its field until a save clears it (null).
        if ($form['domain_connect_private_key'] !== null) {
            unset($form['domain_connect_private_key']);
        }

        return Inertia::render('Settings/Advanced', [
            'title' => 'Advanced Settings | Coolify',
            'form' => $form,
            'fieldErrors' => (object) $fieldErrors,
            'canUpdate' => Gate::allows('update', $settings),
            'storageOptions' => UpdateAdvancedSettings::storageOptions(),
            'isCloud' => $isCloud,
            'isDev' => isDev(),
            'mcpUrl' => url('/mcp'),
            'baseUrl' => rtrim(base_url(), '/'),
            'apiTokensUrl' => route('security.api-tokens', absolute: false),
            'domainConnect' => $isCloud ? [
                'keyConfigured' => filled($settings->domain_connect_private_key),
                'envKeyConfigured' => filled(config('services.domain_connect.private_key')),
            ] : null,
            'customTheme' => [
                'code' => ValidCustomTheme::normalize($settings->custom_theme),
                'canUpdate' => Gate::allows('update', $settings),
                'url' => route('settings.advanced.custom-theme', absolute: false),
            ],
            'nodes' => ['enabled' => (bool) $settings->is_nodes_enabled],
            'flux' => [
                'host' => $settings->flux_host,
                'port' => $settings->flux_port === null ? null : (string) $settings->flux_port,
                'defaultPort' => (string) config('constants.flux.port'),
                ...UpdateFluxUrl::pageData(),
            ],
            'urls' => [
                'nodes' => route('settings.advanced.nodes', absolute: false),
                'fluxUrl' => route('settings.advanced.flux-url', absolute: false),
                'submit' => route('settings.advanced.submit', absolute: false),
                'instantSave' => route('settings.advanced.instant-save', absolute: false),
                'clearDomainConnectPrivateKey' => route('settings.advanced.domain-connect-key.clear', absolute: false),
            ],
        ]);
    }

    /**
     * The page URL with the query of the page that sent the form (for example ?ui=svelte), so the browser keeps it.
     */
    private function pageUrl(Request $request): string
    {
        $referer = (string) $request->headers->get('referer');
        $query = parse_url($referer, PHP_URL_HOST) === $request->getHost() ? parse_url($referer, PHP_URL_QUERY) : null;

        return route('settings.advanced', absolute: false).($query ? '?'.$query : '');
    }
}
