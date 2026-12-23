<?php

namespace App\Http\Controllers\Web\Settings;

use App\Actions\Settings\SaveInstanceEmailSettings;
use App\Http\Controllers\Controller;
use App\Models\InstanceSettings;
use App\Notifications\TransactionalEmails\Test;
use App\Support\SmtpPresets;
use Illuminate\Database\UniqueConstraintViolationException;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the Transactional Email settings page (Livewire\SettingsEmail with
 * ManagesSmtpServers). Like its mount(), only an instance admin opens it; every mutation authorizes `update` on the
 * instance settings, like the Livewire actions. Each mutation answers with the page itself (with a toast) instead
 * of a redirect back, like StorageController.
 *
 * The SMTP password and the Resend API key never go to the browser. The form sends them only when the user typed in
 * the field; otherwise the saved value is used, also for validation.
 */
class EmailController extends Controller
{
    /** The text fields of the form, in the names of the Livewire properties. */
    private const TEXT_FIELDS = [
        'smtpFromAddress', 'smtpFromName', 'notificationFromAddress', 'notificationFromName', 'smtpHost', 'smtpPort',
        'smtpEncryption', 'smtpUsername', 'smtpTimeout', 'smtpEhloDomain', 'resendFromAddress', 'resendFromName',
        'smtpServerName',
    ];

    /** Secret fields: column => form field. */
    private const SECRET_FIELDS = ['smtp_password' => 'smtpPassword', 'resend_api_key' => 'resendApiKey'];

    /**
     * @param  bool  $failed  the action failed: the form keeps the values of the user
     */
    public function show(bool $failed = false): Response|RedirectResponse
    {
        if (! isInstanceAdmin()) {
            return redirect()->route('dashboard');
        }
        $settings = instanceSettings();
        $user = auth()->user();
        $canSendTest = is_transactional_emails_enabled() && $user->isAdminFromSession();

        $props = [
            'title' => 'Transactional Email | Coolify',
            'form' => [
                'emailProvider' => enabled_email_provider($settings) ?? 'none',
                'smtpServerName' => $settings->smtp_server_name,
                'smtpFromAddress' => $settings->smtp_from_address,
                'smtpFromName' => $settings->smtp_from_name,
                'smtpHost' => $settings->smtp_host,
                'smtpPort' => $settings->smtp_port === null ? null : (string) $settings->smtp_port,
                'smtpEncryption' => $settings->smtp_encryption,
                'smtpUsername' => $settings->smtp_username,
                'smtpTimeout' => $settings->smtp_timeout === null ? null : (string) $settings->smtp_timeout,
                'smtpEhloDomain' => $settings->smtp_ehlo_domain,
                'notificationFromAddress' => $settings->notification_from_address,
                'notificationFromName' => $settings->notification_from_name,
                'resendFromAddress' => $settings->resend_from_address,
                'resendFromName' => $settings->resend_from_name,
            ],
            // Only whether a secret is saved, never its value.
            'savedSecrets' => [
                'smtpPassword' => filled($settings->smtp_password),
                'resendApiKey' => filled($settings->resend_api_key),
            ],
            'activeEmailProvider' => enabled_email_provider($settings) ?? 'none',
            'providerLabels' => email_provider_labels(),
            'activeSmtpServerName' => $settings->smtpServerName(),
            'smtpServerOptions' => [
                ['value' => 'active', 'label' => $settings->smtpServerName()],
                ...collect($settings->savedSmtpServers())->map(fn (array $server): array => ['value' => (string) $server['id'], 'label' => (string) $server['name']])->all(),
            ],
            'smtpPresets' => collect(SmtpPresets::PRESETS)->map(fn (array $preset, string $key): array => [
                'value' => $key,
                'label' => $preset['label'],
                'host' => $preset['host'],
                'port' => (string) $preset['port'],
                'encryption' => $preset['encryption'],
                'username' => $preset['username'] ?? null,
            ])->values()->all(),
            'sendTest' => [
                'enabled' => $canSendTest,
                'disabledTitle' => is_transactional_emails_enabled() ? 'Only admins can send a test email.' : 'Save an email provider first.',
                'recipient' => $user->email,
            ],
            'urls' => [
                'save' => route('settings.email.save', absolute: false),
                'test' => route('settings.email.test', absolute: false),
                'switchServer' => route('settings.email.smtp-server.switch', absolute: false),
                'addServer' => route('settings.email.smtp-server.add', absolute: false),
                'renameServer' => route('settings.email.smtp-server.rename', absolute: false),
                'deleteServer' => route('settings.email.smtp-server.delete', absolute: false),
            ],
            'failed' => $failed,
        ];

        return Inertia::render('Settings/Email', $props);
    }

    /**
     * submit() of the Livewire page (Save, the unsaved bar). With `select`, selectEmailProvider() (the provider
     * listbox): when a required field of the selected provider is empty, nothing is saved and no error is shown.
     */
    public function save(Request $request): Response|RedirectResponse
    {
        $settings = $this->authorizeSettings();
        $isNewSmtpServer = $request->boolean('isNewSmtpServer');
        $data = $this->input($request, $settings, $isNewSmtpServer);

        $data['smtpEnabled'] = $data['emailProvider'] === 'smtp';
        $data['resendEnabled'] = $data['emailProvider'] === 'resend';

        try {
            $this->validateEnabledProvider($data);
        } catch (ValidationException $e) {
            if ($request->boolean('select')) {
                return $this->page($request);
            }

            return $this->failed($request, $e);
        }

        try {
            Validator::make($data, SaveInstanceEmailSettings::fieldRules())->validate();
        } catch (ValidationException $e) {
            return $this->failed($request, $e);
        }

        $settings->smtp_enabled = $data['smtpEnabled'];
        $this->fillSmtpServer($settings, $data, $isNewSmtpServer);
        $settings->notification_from_address = $data['notificationFromAddress'];
        $settings->notification_from_name = $data['notificationFromName'];
        $settings->resend_enabled = $data['resendEnabled'];
        $settings->resend_api_key = $data['resendApiKey'];
        $settings->resend_from_address = $data['resendFromAddress'];
        $settings->resend_from_name = $data['resendFromName'];
        SaveInstanceEmailSettings::run($settings);

        return $this->respond($request, 'success', 'Transactional email settings updated.');
    }

    /**
     * sendTestEmail() of the Livewire page: saves the sender on the page, then sends the test email to the given
     * address, at most once every 10 seconds for the team.
     */
    public function test(Request $request): Response|RedirectResponse
    {
        $settings = $this->authorizeSettings();
        $data = $this->input($request, $settings, $request->boolean('isNewSmtpServer'));
        $usesNotificationSender = $request->boolean('testUsesNotificationSender');
        $data['testEmailAddress'] = is_string($request->input('testEmailAddress')) ? $request->input('testEmailAddress') : null;
        $team = auth()->user()->currentTeam();

        try {
            Validator::make($data, SaveInstanceEmailSettings::testEmailRules($usesNotificationSender), SaveInstanceEmailSettings::testEmailMessages())->validate();

            // Send with the sender on the page, so that a changed sender can be tested before Save.
            if ($settings->resend_enabled) {
                Validator::make([...$data, 'resendEnabled' => true], SaveInstanceEmailSettings::resendRules(true), SaveInstanceEmailSettings::resendMessages())->validate();
                $settings->resend_from_address = $data['resendFromAddress'];
                $settings->resend_from_name = $data['resendFromName'];
            } else {
                Validator::make($data, SaveInstanceEmailSettings::smtpRules($data['smtpHost']), SaveInstanceEmailSettings::smtpMessages())->validate();
                $settings->smtp_from_address = $data['smtpFromAddress'];
                $settings->smtp_from_name = $data['smtpFromName'];
            }
            $settings->notification_from_address = $data['notificationFromAddress'];
            $settings->notification_from_name = $data['notificationFromName'];
            SaveInstanceEmailSettings::run($settings);

            $executed = RateLimiter::attempt(
                'test-email:'.$team->id,
                0,
                fn () => $team->notifyNow(new Test($data['testEmailAddress'], usesNotificationSender: $usesNotificationSender)),
                10,
            );
            if (! $executed) {
                throw new \Exception('Too many messages sent!');
            }
        } catch (\Throwable $e) {
            return $this->failed($request, $e);
        }

        return $this->respond($request, 'success', 'Test Email sent.');
    }

    /**
     * switchSmtpServer() of ManagesSmtpServers: use a saved SMTP server. Unsaved changes on the page are dropped.
     */
    public function switchServer(Request $request): Response|RedirectResponse
    {
        $settings = $this->authorizeSettings();
        $id = $request->input('id');
        if (! is_string($id) || $id === 'active') {
            return $this->page($request);
        }
        if (! $settings->switchToSmtpServer($id)) {
            return $this->respond($request, 'error', 'This SMTP server does not exist anymore. Reload the page.', failed: true);
        }
        SaveInstanceEmailSettings::run($settings);

        return $this->respond($request, 'success', 'Switched to SMTP server '.$settings->smtpServerName().'.');
    }

    /**
     * addSmtpServer() of ManagesSmtpServers: checks the name and the template of a new server. Nothing is saved;
     * the browser then fills the fields of the template, and the next save keeps the server in use.
     */
    public function addServer(Request $request): Response|RedirectResponse
    {
        $this->authorizeSettings();
        try {
            Validator::make(
                ['newSmtpServerName' => $request->input('name'), 'newSmtpServerTemplate' => $request->input('template')],
                [
                    'newSmtpServerName' => 'required|string|max:255',
                    'newSmtpServerTemplate' => ['nullable', Rule::in(array_keys(SmtpPresets::PRESETS))],
                ],
                ['newSmtpServerName.required' => 'Server name is required.'],
            )->validate();
        } catch (ValidationException $e) {
            return $this->failed($request, $e);
        }

        return $this->page($request, failed: false);
    }

    /**
     * renameSmtpServer() of ManagesSmtpServers: only the name of the server in use is saved.
     */
    public function renameServer(Request $request): Response|RedirectResponse
    {
        $settings = $this->authorizeSettings();
        try {
            $name = Validator::make(
                ['renamedSmtpServerName' => $request->input('name')],
                ['renamedSmtpServerName' => 'required|string|max:255'],
                ['renamedSmtpServerName.required' => 'Server name is required.'],
            )->validate()['renamedSmtpServerName'];
        } catch (ValidationException $e) {
            return $this->failed($request, $e);
        }

        $settings->smtp_server_name = $name;
        SaveInstanceEmailSettings::run($settings);

        return $this->respond($request, 'success', 'SMTP server renamed.');
    }

    /**
     * deleteSmtpServer() of ManagesSmtpServers: delete the server in use and use the next saved server.
     */
    public function deleteServer(Request $request): Response|RedirectResponse
    {
        $settings = $this->authorizeSettings();
        $name = $settings->smtpServerName();
        if (! $settings->deleteActiveSmtpServer()) {
            return $this->respond($request, 'error', 'This is the only SMTP server. To stop using SMTP, select another provider.', failed: true);
        }
        SaveInstanceEmailSettings::run($settings);

        return $this->respond($request, 'success', 'SMTP server '.$name.' deleted. Now using '.$settings->smtpServerName().'.');
    }

    /**
     * @param  array<string, mixed>  $data
     *
     * @throws ValidationException
     */
    private function validateEnabledProvider(array $data): void
    {
        if ($data['smtpEnabled']) {
            Validator::make($data, SaveInstanceEmailSettings::smtpRules($data['smtpHost']), SaveInstanceEmailSettings::smtpMessages())->validate();
        } elseif ($data['resendEnabled']) {
            Validator::make($data, SaveInstanceEmailSettings::resendRules(true), SaveInstanceEmailSettings::resendMessages())->validate();
        }
    }

    /**
     * fillSmtpServerSettings() of ManagesSmtpServers. A new server first keeps the server in use in the saved list.
     *
     * @param  array<string, mixed>  $data
     */
    private function fillSmtpServer(InstanceSettings $settings, array $data, bool $isNewSmtpServer): void
    {
        if ($isNewSmtpServer) {
            $settings->keepActiveSmtpServer();
        }

        $settings->smtp_server_name = $data['smtpServerName'];
        $settings->smtp_from_address = $data['smtpFromAddress'];
        $settings->smtp_from_name = $data['smtpFromName'];
        $settings->smtp_host = $data['smtpHost'];
        $settings->smtp_port = $data['smtpPort'];
        $settings->smtp_encryption = $data['smtpEncryption'];
        $settings->smtp_username = $data['smtpUsername'];
        $settings->smtp_password = $data['smtpPassword'];
        $settings->smtp_timeout = $data['smtpTimeout'];
        $settings->smtp_ehlo_domain = $data['smtpEhloDomain'];
    }

    private function authorizeSettings(): InstanceSettings
    {
        abort_unless(isInstanceAdmin(), 403);
        $settings = instanceSettings();
        $this->authorize('update', $settings);

        return $settings;
    }

    /**
     * The submitted fields. A text field that is not a string fails validation like a wrongly typed Livewire value.
     * A secret that the form did not send keeps its saved value; a new SMTP server starts without a password.
     *
     * @return array<string, mixed>
     */
    private function input(Request $request, InstanceSettings $settings, bool $isNewSmtpServer): array
    {
        $data = [];
        foreach (self::TEXT_FIELDS as $field) {
            $value = $request->input($field);
            $data[$field] = is_scalar($value) || $value === null ? ($value === null || $value === '' ? null : (string) $value) : $value;
        }
        foreach (self::SECRET_FIELDS as $column => $field) {
            if ($request->has($field)) {
                $value = $request->input($field);
                $data[$field] = $value === '' ? null : $value;
            } else {
                $data[$field] = $column === 'smtp_password' && $isNewSmtpServer ? null : $settings->{$column};
            }
        }
        $provider = $request->input('emailProvider');
        $data['emailProvider'] = is_string($provider) ? $provider : null;
        $data['emailProvider'] = in_array($data['emailProvider'], ['none', 'smtp', 'resend'], true) ? $data['emailProvider'] : 'none';

        return $data;
    }

    /**
     * Every action of the Livewire page catches its errors with handleError(): a validation error is only an
     * error toast, without field errors.
     */
    private function failed(Request $request, \Throwable $e): Response|RedirectResponse
    {
        return $this->respond($request, 'error', $this->errorMessage($e), true);
    }

    /**
     * The message of handleError().
     */
    private function errorMessage(\Throwable $e): string
    {
        if ($e instanceof UniqueConstraintViolationException) {
            return 'Duplicate entry found. Please use a different name.';
        }

        return $e->getMessage();
    }

    /**
     * The toast of a Livewire dispatch('success'|'error', $message): the title is the type, the message the description.
     */
    private function respond(Request $request, string $type, string $message, bool $failed = false): Response|RedirectResponse
    {
        Inertia::flash('toast', ['type' => $type, 'title' => ucfirst($type), 'description' => e($message)]);

        return $this->page($request, $failed);
    }

    private function page(Request $request, bool $failed = true): Response|RedirectResponse
    {
        Inertia::resolveUrlUsing(fn (): string => $this->pageUrl($request));

        return $this->show($failed);
    }

    /**
     * The page URL with the query of the page that sent the form (for example ?ui=svelte).
     */
    private function pageUrl(Request $request): string
    {
        $referer = (string) $request->headers->get('referer');
        $query = parse_url($referer, PHP_URL_HOST) === $request->getHost() ? parse_url($referer, PHP_URL_QUERY) : null;

        return route('settings.email', absolute: false).($query ? '?'.$query : '');
    }
}
