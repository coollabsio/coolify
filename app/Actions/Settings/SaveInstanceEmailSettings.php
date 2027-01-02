<?php

namespace App\Actions\Settings;

use App\Models\InstanceSettings;
use App\Rules\ValidHostname;
use App\Support\SmtpPresets;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;
use Illuminate\Validation\Rule;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Validation rules and the save step of the Transactional Email settings page. The Livewire page
 * (Livewire\SettingsEmail) and its Svelte version (Web\Settings\EmailController) use them. The rule keys are
 * the field names of both forms (smtpHost, resendApiKey, ...). The caller authorizes the user
 * (InstanceSettingsPolicy::update).
 */
class SaveInstanceEmailSettings
{
    use AsAction;

    /**
     * Save the settings and record the changed field names (never their values).
     */
    public function handle(InstanceSettings $settings): void
    {
        $changedFields = auditChangedFields($settings);
        $settings->save();

        if ($changedFields === []) {
            return;
        }

        auditLog('ui.settings.email.updated', [
            'team_id' => null,
            'resource' => 'instance',
            'section' => 'email',
            'changed_fields' => $changedFields,
        ]);
    }

    /**
     * The rules of every field of the page (the #[Validate] attributes of Livewire\SettingsEmail).
     *
     * @return array<string, mixed>
     */
    public static function fieldRules(): array
    {
        return [
            'smtpEnabled' => ['boolean'],
            'smtpFromAddress' => ['nullable', 'email'],
            'smtpFromName' => ['nullable', 'string'],
            'notificationFromAddress' => ['nullable', 'email'],
            'notificationFromName' => ['nullable', 'string', 'max:255'],
            'smtpHost' => ['nullable', 'string'],
            'smtpPort' => ['nullable', 'numeric', 'min:1', 'max:65535'],
            'smtpEncryption' => ['nullable', 'string', 'in:starttls,tls,none'],
            'smtpUsername' => ['nullable', 'string'],
            'smtpPassword' => ['nullable', 'string'],
            'smtpTimeout' => ['nullable', 'numeric'],
            'smtpEhloDomain' => ['nullable', 'string', new ValidHostname],
            'resendEnabled' => ['boolean'],
            'resendApiKey' => ['nullable', 'string'],
            'resendFromAddress' => ['nullable', 'email'],
            'resendFromName' => ['nullable', 'string'],
            'emailProvider' => ['required', 'in:none,smtp,resend'],
        ];
    }

    /**
     * @return array<string, mixed>
     */
    public static function smtpRules(?string $host): array
    {
        return [
            'smtpEnabled' => 'boolean',
            'smtpServerName' => 'nullable|string|max:255',
            'smtpFromAddress' => 'required|email',
            'smtpFromName' => 'required|string',
            'smtpHost' => 'required|string',
            'smtpPort' => 'required|numeric',
            'smtpEncryption' => 'required|string|in:starttls,tls,none',
            'smtpUsername' => [Rule::requiredIf(SmtpPresets::requiresLogin($host)), 'nullable', 'string'],
            'smtpPassword' => [Rule::requiredIf(SmtpPresets::requiresLogin($host)), 'nullable', 'required_with:smtpUsername', 'string'],
            'smtpTimeout' => 'nullable|numeric',
            'smtpEhloDomain' => ['nullable', 'string', new ValidHostname],
        ];
    }

    /**
     * @return array<string, string>
     */
    public static function smtpMessages(): array
    {
        return [
            'smtpFromAddress.required' => 'From Address is required.',
            'smtpFromAddress.email' => 'Please enter a valid email address.',
            'smtpFromName.required' => 'From Name is required.',
            'smtpHost.required' => 'SMTP Host is required.',
            'smtpPort.required' => 'SMTP Port is required.',
            'smtpPort.numeric' => 'SMTP Port must be a number.',
            'smtpUsername.required' => 'This provider needs a username.',
            'smtpPassword.required' => 'This provider needs a password.',
            'smtpPassword.required_with' => 'Enter the password for this username.',
            'smtpEncryption.required' => 'Encryption type is required.',
        ];
    }

    /**
     * @return array<string, mixed>
     */
    public static function resendRules(bool $enabled): array
    {
        return [
            'resendEnabled' => 'boolean',
            'resendApiKey' => $enabled ? 'required|string' : 'nullable|string',
            'resendFromAddress' => $enabled ? 'required|email' : 'nullable|email',
            'resendFromName' => $enabled ? 'required|string' : 'nullable|string',
        ];
    }

    /**
     * @return array<string, string>
     */
    public static function resendMessages(): array
    {
        return [
            'resendApiKey.required' => 'Resend API Key is required.',
            'resendFromAddress.required' => 'From Address is required.',
            'resendFromAddress.email' => 'Please enter a valid email address.',
            'resendFromName.required' => 'From Name is required.',
        ];
    }

    /**
     * The errors of the enabled provider when its unsaved settings are incomplete, keyed by column name. Settings
     * that did not change are not checked, so an older incomplete provider does not block the other fields.
     *
     * @return array<string, array<int, string>>
     */
    public static function enabledProviderErrors(InstanceSettings $settings): array
    {
        [$rules, $messages] = match (true) {
            (bool) $settings->smtp_enabled => [self::smtpRules($settings->smtp_host), self::smtpMessages()],
            (bool) $settings->resend_enabled => [self::resendRules(true), self::resendMessages()],
            default => [[], []],
        };
        $columns = collect($rules)->keys()->mapWithKeys(fn (string $field): array => [$field => Str::snake($field)]);
        if ($columns->isEmpty() || ! $settings->isDirty($columns->values()->all())) {
            return [];
        }

        $validator = Validator::make($columns->map(fn (string $column): mixed => $settings->getAttribute($column))->all(), $rules, $messages);

        return collect($validator->errors()->messages())->mapWithKeys(fn (array $errors, string $field): array => [Str::snake($field) => $errors])->all();
    }

    /**
     * @return array<string, mixed>
     */
    public static function testEmailRules(bool $usesNotificationSender): array
    {
        return [
            'testEmailAddress' => 'required|email',
            'notificationFromAddress' => $usesNotificationSender ? 'required|email' : 'nullable|email',
            'notificationFromName' => 'nullable|string|max:255',
        ];
    }

    /**
     * @return array<string, string>
     */
    public static function testEmailMessages(): array
    {
        return [
            'notificationFromAddress.required' => 'Notification from address is required to test the notification sender.',
            'testEmailAddress.required' => 'Test email address is required.',
            'testEmailAddress.email' => 'Please enter a valid email address.',
        ];
    }
}
