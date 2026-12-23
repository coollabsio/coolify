<?php

namespace App\Livewire;

use App\Actions\Settings\SaveOauthSetting;
use App\Models\InstanceSettings;
use App\Models\OauthSetting;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Validation\ValidationException;
use Livewire\Component;
use Livewire\Features\SupportRedirects\Redirector;

class SettingsOauth extends Component
{
    use AuthorizesRequests;

    public InstanceSettings $settings;

    public $oauth_settings_map;

    public ?string $selectedProvider = null;

    public bool $disable_registration_when_oauth_enabled = false;

    protected function rules(): array
    {
        return $this->validationRules();
    }

    private function validationRules(?string $provider = null): array
    {
        $rules = OauthSetting::all()->reduce(function ($carry, $setting) use ($provider) {
            if ($provider !== null && $setting->provider !== $provider) {
                return $carry;
            }

            $carry = [...$carry, ...SaveOauthSetting::rules($setting->provider, "oauth_settings_map.$setting->provider.")];

            return $carry;
        }, []);

        if ($provider === null) {
            $rules['disable_registration_when_oauth_enabled'] = 'boolean';
        }

        return $rules;
    }

    public function mount(?string $provider = null): ?Redirector
    {
        if (! isInstanceAdmin()) {
            return redirect()->route('dashboard');
        }

        $this->settings = instanceSettings();
        $this->selectedProvider = $provider;
        $this->disable_registration_when_oauth_enabled = (bool) $this->settings->disable_registration_when_oauth_enabled;
        $this->oauth_settings_map = OauthSetting::all()
            ->sortBy(fn (OauthSetting $setting): string => $setting->isOidc() ? '' : $setting->provider)
            ->reduce(function ($carry, $setting) {
                $carry[$setting->provider] = $this->oauthSettingToArray($setting);

                return $carry;
            }, []);

        if ($this->selectedProvider !== null && ! array_key_exists($this->selectedProvider, $this->oauth_settings_map)) {
            abort(404);
        }

        return null;
    }

    private function updateOauthSettings(?string $provider = null): void
    {
        $this->validate($this->validationRules($provider));

        if ($provider) {
            $oauthData = $this->oauth_settings_map[$provider];
            $oauth = OauthSetting::find($oauthData['id']);

            if (! $oauth) {
                throw new \Exception('OAuth setting for '.$provider.' not found. It may have been deleted.');
            }

            SaveOauthSetting::run($oauth, $oauthData);

            $this->oauth_settings_map[$provider] = $this->oauthSettingToArray($oauth);

            $this->dispatch('success', 'OAuth settings for '.$oauth->provider.' updated successfully!');

            return;
        }

        $errors = [];
        foreach (array_values($this->oauth_settings_map) as $settingData) {
            $oauth = OauthSetting::find($settingData['id']);

            if (! $oauth) {
                $errors[] = "OAuth setting for provider '{$settingData['provider']}' not found. It may have been deleted.";

                continue;
            }

            SaveOauthSetting::fill($oauth, $settingData);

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
            $this->oauth_settings_map[$oauth->provider] = $this->oauthSettingToArray($oauth);
        }

        instanceSettings()->update([
            'disable_registration_when_oauth_enabled' => $this->disable_registration_when_oauth_enabled,
        ]);
        auditLog('ui.instance.authentication.updated', [
            'team_id' => null,
            'resource' => 'instance',
            'changed_fields' => ['disable_registration_when_oauth_enabled'],
        ]);

        if (! empty($errors)) {
            $this->dispatch('error', implode('<br/>', $errors));
        }
    }

    private function oauthSettingToArray(OauthSetting $setting): array
    {
        return SaveOauthSetting::toArray($setting);
    }

    public function providerLabel(string $provider): string
    {
        return SaveOauthSetting::label($provider);
    }

    public function instantSave(string $provider)
    {
        $this->authorize('update', instanceSettings());

        try {
            $this->updateOauthSettings($provider);
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    public function toggleProvider(string $provider)
    {
        $this->authorize('update', instanceSettings());

        try {
            if (! array_key_exists($provider, $this->oauth_settings_map)) {
                abort(404);
            }

            if (! (bool) $this->oauth_settings_map[$provider]['enabled']) {
                $this->validateProviderCanBeEnabled($provider);
            }

            $this->oauth_settings_map[$provider]['enabled'] = ! (bool) $this->oauth_settings_map[$provider]['enabled'];
            $this->updateOauthSettings($provider);
        } catch (\Exception $e) {
            $oauth = OauthSetting::where('provider', $provider)->first();
            if ($oauth) {
                $this->oauth_settings_map[$provider] = $this->oauthSettingToArray($oauth);
            }

            return handleError($e, $this);
        }
    }

    private function validateProviderCanBeEnabled(string $provider): void
    {
        $this->validate($this->validationRules($provider));

        $oauth = OauthSetting::find($this->oauth_settings_map[$provider]['id']);
        if (! $oauth) {
            throw new \Exception('OAuth setting for '.$provider.' not found. It may have been deleted.');
        }

        SaveOauthSetting::fill($oauth, [
            ...$this->oauth_settings_map[$provider],
            'enabled' => true,
        ]);

        if (! $oauth->couldBeEnabled()) {
            throw new \Exception('OAuth settings are not complete for '.$oauth->provider.'.<br/>Please fill in all required fields.');
        }

        if ($oauth->isOidc() && ! in_array('openid', $oauth->scopeList(), true)) {
            throw new \Exception("OIDC scopes must include 'openid'.");
        }
    }

    public function saveRegistrationPolicy(): void
    {
        $this->authorize('update', instanceSettings());
        $this->validate([
            'disable_registration_when_oauth_enabled' => 'boolean',
        ]);

        instanceSettings()->update([
            'disable_registration_when_oauth_enabled' => $this->disable_registration_when_oauth_enabled,
        ]);
        auditLog('ui.instance.authentication.updated', [
            'team_id' => null,
            'resource' => 'instance',
            'changed_fields' => ['disable_registration_when_oauth_enabled'],
        ]);

        $this->dispatch('success', 'Authentication settings updated successfully!');
    }

    public function submit(): void
    {
        $this->authorize('update', instanceSettings());

        try {
            $this->updateOauthSettings($this->selectedProvider);

            if ($this->selectedProvider === null) {
                $this->dispatch('success', 'Instance settings updated successfully!');
            }
        } catch (ValidationException $e) {
            throw $e;
        } catch (\Exception $e) {
            if ($this->selectedProvider !== null) {
                $oauth = OauthSetting::where('provider', $this->selectedProvider)->first();
                if ($oauth) {
                    $this->oauth_settings_map[$this->selectedProvider] = $this->oauthSettingToArray($oauth);
                }
            }

            handleError($e, $this);
        }
    }
}
