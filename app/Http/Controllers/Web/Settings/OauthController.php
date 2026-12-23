<?php

namespace App\Http\Controllers\Web\Settings;

use App\Actions\Settings\SaveOauthSetting;
use App\Http\Controllers\Controller;
use App\Models\InstanceSettings;
use App\Models\OauthSetting;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the Authentication settings page (Livewire\SettingsOauth), with and without a
 * provider in the URL. Like its mount(), only an instance admin opens it; every mutation authorizes `update` on the
 * instance settings, like the Livewire actions. Each mutation answers with the page itself (with a toast).
 *
 * Client secrets never go to the browser. The form sends a client secret only when the user typed in the field;
 * otherwise the saved secret is used. The form and the field errors use the keys of the Livewire page
 * (oauth_settings_map.<provider>.<field>), so the validation messages are the same.
 */
class OauthController extends Controller
{
    /** The fields of a provider that the form sends. */
    private const FIELDS = [
        'enabled', 'client_id', 'client_secret', 'redirect_uri', 'tenant', 'base_url', 'custom_label', 'scopes',
        'allow_registration', 'auto_join_root_team', 'require_email_verified', 'use_pkce', 'clock_skew_seconds',
    ];

    /**
     * @param  array<string, string>  $errors  the field errors of a failed action
     * @param  string|null  $resetProvider  after an action: the provider whose form fields take the saved values ('*' for all)
     */
    public function show(?string $provider = null, array $errors = [], ?string $resetProvider = null): Response|RedirectResponse
    {
        if (! isInstanceAdmin()) {
            return redirect()->route('dashboard');
        }
        $settings = instanceSettings();
        $oauthSettings = $this->oauthSettings();

        if ($provider !== null && ! $oauthSettings->has($provider)) {
            abort(404);
        }

        $props = [
            'title' => 'Authentication | Coolify',
            'selectedProvider' => $provider,
            'disableRegistrationWhenOauthEnabled' => (bool) $settings->disable_registration_when_oauth_enabled,
            'providers' => $oauthSettings->map(fn (OauthSetting $setting): array => [
                ...collect(SaveOauthSetting::toArray($setting))->except(['id', 'client_secret'])->all(),
                'clock_skew_seconds' => (string) ($setting->clock_skew_seconds ?? 60),
                'hasSecret' => filled($setting->client_secret),
                'defaultRedirectUri' => oauth_default_redirect_uri($setting->provider),
                'iconUrl' => asset('svgs/'.$setting->provider.'.svg'),
                'toggleUrl' => route('settings.oauth.toggle', $setting->provider, absolute: false),
            ])->values()->all(),
            'urls' => [
                'save' => route('settings.oauth.save', absolute: false),
                'registration' => route('settings.oauth.registration', absolute: false),
            ],
            'resetProvider' => $resetProvider,
        ];
        if ($errors !== []) {
            $props['errors'] = $errors;
        }

        return Inertia::render('Settings/Oauth', $props);
    }

    /**
     * saveRegistrationPolicy() of the Livewire page (the instant-save checkbox).
     */
    public function registration(Request $request): Response|RedirectResponse
    {
        $settings = $this->authorizeSettings();
        $input = ['disable_registration_when_oauth_enabled' => $request->input('disable_registration_when_oauth_enabled')];
        try {
            Validator::make($input, ['disable_registration_when_oauth_enabled' => 'boolean'])->validate();
        } catch (ValidationException $e) {
            return $this->failedValidation($request, $e);
        }

        $settings->update(['disable_registration_when_oauth_enabled' => (bool) $input['disable_registration_when_oauth_enabled']]);
        $this->auditRegistrationPolicy();

        return $this->respond($request, 'success', 'Authentication settings updated successfully!');
    }

    /**
     * toggleProvider() of the Livewire page (Enable / Disable of a provider). It saves the fields of the provider too.
     */
    public function toggle(Request $request, string $provider): Response|RedirectResponse
    {
        $this->authorizeSettings();
        $oauth = $this->oauthSettings()->get($provider) ?? abort(404);
        $data = $this->providerInput($request, $oauth);

        try {
            Validator::make(['oauth_settings_map' => [$provider => $data]], SaveOauthSetting::rules($provider, "oauth_settings_map.$provider."))->validate();

            $wasEnabled = (bool) $oauth->enabled;
            if (! $wasEnabled) {
                $check = new OauthSetting;
                $check->provider = $oauth->provider;
                SaveOauthSetting::fill($check, [...$data, 'enabled' => true]);
                if (! $check->couldBeEnabled()) {
                    throw new \Exception('OAuth settings are not complete for '.$oauth->provider.'.<br/>Please fill in all required fields.');
                }
                if ($check->isOidc() && ! in_array('openid', $check->scopeList(), true)) {
                    throw new \Exception("OIDC scopes must include 'openid'.");
                }
            }

            SaveOauthSetting::run($oauth, [...$data, 'enabled' => ! $wasEnabled]);
        } catch (\Exception $e) {
            return $this->respond($request, 'error', $e->getMessage(), $provider);
        }

        return $this->respond($request, 'success', 'OAuth settings for '.$oauth->provider.' updated successfully!', $provider);
    }

    /**
     * submit() of the Livewire page (Save). On /settings/oauth/{provider} it saves only that provider; otherwise
     * every provider and the registration policy, turning off a provider that cannot be on.
     */
    public function save(Request $request): Response|RedirectResponse
    {
        $settings = $this->authorizeSettings();
        $oauthSettings = $this->oauthSettings();
        $selected = $request->input('selectedProvider');
        $selected = is_string($selected) && $oauthSettings->has($selected) ? $selected : null;
        $targets = $selected === null ? $oauthSettings : $oauthSettings->only([$selected]);

        $map = $targets->map(fn (OauthSetting $oauth): array => $this->providerInput($request, $oauth))->all();
        $input = ['oauth_settings_map' => $map];
        $rules = $targets->keys()->reduce(fn (array $carry, string $provider): array => [...$carry, ...SaveOauthSetting::rules($provider, "oauth_settings_map.$provider.")], []);
        if ($selected === null) {
            $input['disable_registration_when_oauth_enabled'] = $request->input('disable_registration_when_oauth_enabled');
            $rules['disable_registration_when_oauth_enabled'] = 'boolean';
        }

        try {
            Validator::make($input, $rules)->validate();
        } catch (ValidationException $e) {
            return $this->failedValidation($request, $e);
        }

        if ($selected !== null) {
            $oauth = $targets->get($selected);
            try {
                SaveOauthSetting::run($oauth, $map[$selected]);
            } catch (\Exception $e) {
                return $this->respond($request, 'error', $e->getMessage(), $selected);
            }

            return $this->respond($request, 'success', 'OAuth settings for '.$oauth->provider.' updated successfully!', $selected);
        }

        $errors = [];
        foreach ($targets as $provider => $oauth) {
            SaveOauthSetting::fill($oauth, $map[$provider]);

            if ($oauth->enabled && ! $oauth->couldBeEnabled()) {
                $oauth->enabled = false;
                $errors[] = "OAuth settings are incomplete for '{$oauth->provider}'. Required fields are missing. The provider has been disabled.";
            }

            if ($oauth->enabled && $oauth->isOidc() && ! in_array('openid', $oauth->scopeList(), true)) {
                $oauth->enabled = false;
                $errors[] = "OIDC scopes must include 'openid'. The provider has been disabled.";
            }

            $oauth->save();
            SaveOauthSetting::audit($oauth, 'updated');
        }

        $settings->update(['disable_registration_when_oauth_enabled' => (bool) $input['disable_registration_when_oauth_enabled']]);
        $this->auditRegistrationPolicy();

        // Livewire dispatches the error toast first, then the success toast.
        $toasts = [];
        if ($errors !== []) {
            $toasts[] = ['type' => 'error', 'title' => 'Error', 'description' => implode('<br/>', array_map('e', $errors))];
        }
        $toasts[] = ['type' => 'success', 'title' => 'Success', 'description' => e('Instance settings updated successfully!')];
        Inertia::flash('toasts', $toasts);

        return $this->page($request, resetProvider: '*');
    }

    /**
     * @return Collection<string, OauthSetting> keyed by provider, OpenID Connect first, then by name (Livewire order)
     */
    private function oauthSettings(): Collection
    {
        return OauthSetting::all()
            ->sortBy(fn (OauthSetting $setting): string => $setting->isOidc() ? '' : $setting->provider)
            ->keyBy('provider')
            // A base collection: Eloquent's only() filters by primary key, not by these keys.
            ->toBase();
    }

    /**
     * The submitted fields of one provider. Without a submitted client secret, the saved secret is used.
     *
     * @return array<string, mixed>
     */
    private function providerInput(Request $request, OauthSetting $oauth): array
    {
        $submitted = $request->input("oauth_settings_map.{$oauth->provider}");
        $submitted = is_array($submitted) ? $submitted : [];
        $saved = SaveOauthSetting::toArray($oauth);

        $data = [];
        foreach (self::FIELDS as $field) {
            $data[$field] = array_key_exists($field, $submitted) ? $submitted[$field] : $saved[$field];
        }

        return $data;
    }

    private function auditRegistrationPolicy(): void
    {
        auditLog('ui.instance.authentication.updated', [
            'team_id' => null,
            'resource' => 'instance',
            'changed_fields' => ['disable_registration_when_oauth_enabled'],
        ]);
    }

    private function authorizeSettings(): InstanceSettings
    {
        abort_unless(isInstanceAdmin(), 403);
        $settings = instanceSettings();
        $this->authorize('update', $settings);

        return $settings;
    }

    /**
     * Livewire shows a validation error below its field, without a toast.
     */
    private function failedValidation(Request $request, ValidationException $e): Response|RedirectResponse
    {
        return $this->page($request, collect($e->errors())->map(fn (array $messages): string => $messages[0])->all());
    }

    /**
     * The toast of a Livewire dispatch('success'|'error', $message): the title is the type, the message the
     * description. The messages can hold <br/>, which the Livewire toast shows as a line break.
     */
    private function respond(Request $request, string $type, string $message, ?string $resetProvider = null): Response|RedirectResponse
    {
        Inertia::flash('toast', ['type' => $type, 'title' => ucfirst($type), 'description' => str_replace(e('<br/>'), '<br/>', e($message))]);

        return $this->page($request, resetProvider: $resetProvider);
    }

    /**
     * @param  array<string, string>  $errors
     */
    private function page(Request $request, array $errors = [], ?string $resetProvider = null): Response|RedirectResponse
    {
        Inertia::resolveUrlUsing(fn (): string => $this->pageUrl($request));
        $selected = $request->input('selectedProvider');

        return $this->show(is_string($selected) && $selected !== '' ? $selected : null, $errors, $resetProvider);
    }

    /**
     * The page URL with the query of the page that sent the form (for example ?ui=svelte).
     */
    private function pageUrl(Request $request): string
    {
        $referer = (string) $request->headers->get('referer');
        $path = parse_url($referer, PHP_URL_HOST) === $request->getHost() ? (string) parse_url($referer, PHP_URL_PATH) : '';
        $query = $path !== '' ? parse_url($referer, PHP_URL_QUERY) : null;
        $selected = $request->input('selectedProvider');
        $url = is_string($selected) && $selected !== '' && $this->oauthSettings()->has($selected)
            ? route('settings.oauth.provider', $selected, absolute: false)
            : route('settings.oauth', absolute: false);

        return $url.($query ? '?'.$query : '');
    }
}
