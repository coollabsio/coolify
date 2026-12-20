<?php

namespace App\Http\Controllers\Web\Notifications;

use App\Actions\Notifications\SaveNotificationSettings;
use App\Http\Controllers\Controller;
use App\Models\EmailNotificationSettings;
use App\Models\Team;
use App\Notifications\Test;
use App\Rules\SafeSmtpHost;
use App\Rules\ValidHostname;
use App\Support\SmtpPresets;
use Illuminate\Database\UniqueConstraintViolationException;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the email notification page (Livewire\Notifications\Email with ManagesSmtpServers).
 * Every mutation authorizes `update` (the test email: `sendTest`) on the email settings of the current team, like
 * the Livewire actions, and answers with the page. Like handleError(), a failed action is only an error toast.
 *
 * The SMTP password and the Resend API key reach the browser only for users who may update the settings, as in
 * Livewire, where those users see them in the password inputs.
 */
class EmailController extends Controller
{
    /** The text fields of the form, in the names of the Livewire properties. */
    private const TEXT_FIELDS = [
        'smtpServerName', 'smtpFromAddress', 'smtpFromName', 'smtpHost', 'smtpPort', 'smtpEncryption', 'smtpUsername',
        'smtpPassword', 'smtpTimeout', 'smtpEhloDomain', 'resendApiKey', 'resendFromAddress', 'resendFromName',
        'emailProvider', 'testEmailAddress',
    ];

    /** The switches of the form besides the events. */
    private const BOOLEAN_FIELDS = ['useInstanceEmailSettings', 'deploymentCommitDetailsEmailNotifications'];

    /**
     * The event lists of livewire/notifications/email.blade.php: id => [label, [event => label]].
     */
    private const EVENT_GROUPS = [
        'deployment-email-events' => ['Deployments', ['deploymentSuccess' => 'Deployment success', 'deploymentFailure' => 'Deployment failure']],
        'resource-email-events' => ['Resources', ['statusChange' => 'Resource status changes', 'restartLimitReached' => 'Restart limit reached', 'imageVulnerabilities' => 'Image vulnerabilities']],
        'backup-email-events' => ['Backups', ['backupSuccess' => 'Backup success', 'backupFailure' => 'Backup failure']],
        'scheduled-task-email-events' => ['Scheduled tasks', ['scheduledTaskSuccess' => 'Scheduled task success', 'scheduledTaskFailure' => 'Scheduled task failure']],
        'server-email-events' => ['Server', [
            'dockerCleanupSuccess' => 'Docker cleanup success',
            'dockerCleanupFailure' => 'Docker cleanup failure',
            'serverDiskUsage' => 'Server disk usage',
            'serverReachable' => 'Server reachable',
            'serverUnreachable' => 'Server unreachable',
            'serverPatch' => 'Server patching',
            'serverAutoUpdate' => 'Automatic security updates',
            'traefikOutdated' => 'Traefik proxy outdated',
        ]],
    ];

    public function show(): Response
    {
        return $this->render();
    }

    /**
     * submit() of the Livewire page (the unsaved bar). With `select`, selectEmailProvider() (the provider listbox):
     * when a required field of the selected provider is empty, nothing is saved and no error is shown.
     */
    public function save(Request $request): Response
    {
        [$team, $settings] = $this->authorizeUpdate();
        $form = $this->submittedForm($request);
        [$smtpEnabled, $resendEnabled] = [(bool) $settings->smtp_enabled, (bool) $settings->resend_enabled];

        try {
            if (! $form['useInstanceEmailSettings']) {
                $smtpEnabled = $form['emailProvider'] === 'smtp';
                $resendEnabled = $form['emailProvider'] === 'resend';
                if ($smtpEnabled) {
                    $this->validateSmtp($settings, $form);
                } elseif ($resendEnabled) {
                    $this->validateResend($form, true);
                }
            }
        } catch (ValidationException $e) {
            if ($request->boolean('select')) {
                return $this->render($form, $request, $request->boolean('isNewSmtpServer'));
            }

            return $this->failed($request, $form, $e);
        }

        try {
            $this->saveForm($team, $settings, $form, $smtpEnabled, $resendEnabled, $request->boolean('isNewSmtpServer'));
        } catch (\Throwable $e) {
            return $this->failed($request, $form, $e);
        }

        return $this->saved($request);
    }

    /**
     * The "Email service" listbox (instantSave() without a provider): both providers are turned off, and the form is saved.
     */
    public function instantSave(Request $request): Response
    {
        [$team, $settings] = $this->authorizeUpdate();
        $form = $this->submittedForm($request);

        try {
            $this->saveForm($team, $settings, $form, false, false, $request->boolean('isNewSmtpServer'));
        } catch (\Throwable $e) {
            return $this->failed($request, $form, $e);
        }

        return $this->saved($request);
    }

    /**
     * The "Include commit details" checkbox (instantSaveDeploymentCommitDetails()); on an error it returns to the saved state.
     */
    public function commitDetails(Request $request): Response
    {
        [$team, $settings] = $this->authorizeUpdate();
        $form = $this->submittedForm($request);

        try {
            $this->saveForm($team, $settings, $form, (bool) $settings->smtp_enabled, (bool) $settings->resend_enabled, $request->boolean('isNewSmtpServer'));
        } catch (\Throwable $e) {
            $form['deploymentCommitDetailsEmailNotifications'] = (bool) $settings->refresh()->deployment_commit_details_email_notifications;

            return $this->failed($request, $form, $e);
        }

        return $this->saved($request);
    }

    /**
     * An option of an event list (TogglesNotificationEvents::toggleEvent()): flips the event and saves the form.
     */
    public function toggleEvent(Request $request): Response
    {
        [$team, $settings] = $this->authorizeUpdate();
        $property = $request->input('property');
        abort_unless(is_string($property) && in_array($property, NotificationPage::eventProperties('email'), true), 404);

        $form = $this->submittedForm($request);
        $form[$property] = ! $form[$property];

        try {
            $this->saveForm($team, $settings, $form, (bool) $settings->smtp_enabled, (bool) $settings->resend_enabled, $request->boolean('isNewSmtpServer'));
        } catch (\Throwable $e) {
            $form[$property] = ! $form[$property];
            $settings->refresh();

            return $this->failed($request, $form, $e);
        }

        return $this->saved($request);
    }

    /**
     * sendTestEmail(): sends a test email with the saved settings, at most once every 10 seconds for the team.
     */
    public function test(Request $request): Response
    {
        [$team, $settings] = $this->settings();
        $this->authorize('sendTest', $settings);
        $form = $this->submittedForm($request);

        try {
            Validator::make($form, ['testEmailAddress' => 'required|email'], [
                'testEmailAddress.required' => 'Test email address is required.',
                'testEmailAddress.email' => 'Please enter a valid email address.',
            ])->validate();

            $executed = RateLimiter::attempt(
                'test-email:'.$team->id,
                0,
                fn () => $team->notifyNow(new Test($form['testEmailAddress'], 'email')),
                10,
            );
            if (! $executed) {
                throw new \Exception('Too many messages sent!');
            }
        } catch (\Throwable $e) {
            return $this->failed($request, $form, $e);
        }
        NotificationPage::flashToast('success', ['Test Email sent.']);

        return $this->render($form, $request, $request->boolean('isNewSmtpServer'));
    }

    /**
     * switchSmtpServer() of ManagesSmtpServers: use a saved SMTP server. Unsaved changes on the page are dropped.
     */
    public function switchServer(Request $request): Response
    {
        [$team, $settings] = $this->authorizeUpdate();
        $id = $request->input('id');
        if (! is_string($id) || $id === 'active') {
            return $this->render($this->submittedForm($request), $request, $request->boolean('isNewSmtpServer'));
        }
        if (! $settings->switchToSmtpServer($id)) {
            return $this->failed($request, $this->submittedForm($request), new \Exception('This SMTP server does not exist anymore. Reload the page.'));
        }
        $this->saveSettings($team, $settings);
        NotificationPage::flashToast('success', [e('Switched to SMTP server '.$settings->smtpServerName().'.')]);

        return $this->render(null, $request);
    }

    /**
     * addSmtpServer() of ManagesSmtpServers: a new server with the fields of the selected template or empty fields.
     * Nothing is saved yet; the next save keeps the server in use and saves the new one.
     */
    public function addServer(Request $request): Response
    {
        $this->authorizeUpdate();
        $form = $this->submittedForm($request);
        try {
            $validated = Validator::make(
                ['newSmtpServerName' => $request->input('name'), 'newSmtpServerTemplate' => $request->input('template')],
                [
                    'newSmtpServerName' => 'required|string|max:255',
                    'newSmtpServerTemplate' => ['nullable', Rule::in(array_keys(SmtpPresets::PRESETS))],
                ],
                ['newSmtpServerName.required' => 'Server name is required.'],
            )->validate();
        } catch (\Throwable $e) {
            return $this->failed($request, $form, $e);
        }
        $preset = SmtpPresets::PRESETS[$validated['newSmtpServerTemplate'] ?? ''] ?? null;

        return $this->render([
            ...$form,
            'smtpServerName' => $validated['newSmtpServerName'],
            'smtpHost' => $preset['host'] ?? null,
            'smtpPort' => isset($preset['port']) ? (string) $preset['port'] : null,
            'smtpEncryption' => $preset['encryption'] ?? 'starttls',
            'smtpUsername' => $preset['username'] ?? null,
            'smtpPassword' => null,
            'smtpTimeout' => null,
            'smtpEhloDomain' => null,
        ], $request, isNewSmtpServer: true);
    }

    /**
     * renameSmtpServer() of ManagesSmtpServers: only the name of the server in use is saved; the client keeps the
     * other unsaved changes.
     */
    public function renameServer(Request $request): Response
    {
        [$team, $settings] = $this->authorizeUpdate();
        $form = $this->submittedForm($request);
        try {
            $name = Validator::make(
                ['renamedSmtpServerName' => $request->input('name')],
                ['renamedSmtpServerName' => 'required|string|max:255'],
                ['renamedSmtpServerName.required' => 'Server name is required.'],
            )->validate()['renamedSmtpServerName'];

            $settings->smtp_server_name = $name;
            $this->saveSettings($team, $settings);
        } catch (\Throwable $e) {
            return $this->failed($request, $form, $e);
        }
        $form['smtpServerName'] = $name;
        NotificationPage::flashToast('success', ['SMTP server renamed.']);

        return $this->render($form, $request);
    }

    /**
     * deleteSmtpServer() of ManagesSmtpServers: delete the server in use and use the next saved server.
     */
    public function deleteServer(Request $request): Response
    {
        [$team, $settings] = $this->authorizeUpdate();
        $name = $settings->smtpServerName();
        if (! $settings->deleteActiveSmtpServer()) {
            return $this->failed($request, $this->submittedForm($request), new \Exception('This is the only SMTP server. To stop using SMTP, select another provider.'));
        }
        $this->saveSettings($team, $settings);
        NotificationPage::flashToast('success', [e('SMTP server '.$name.' deleted. Now using '.$settings->smtpServerName().'.')]);

        return $this->render(null, $request);
    }

    /**
     * Livewire saveModel(): syncData(true) validates every field, copies the form to the settings, and saves.
     *
     * @param  array<string, mixed>  $form
     */
    private function saveForm(Team $team, EmailNotificationSettings $settings, array $form, bool $smtpEnabled, bool $resendEnabled, bool $isNewSmtpServer): void
    {
        Validator::make([...$form, 'smtpEnabled' => $smtpEnabled, 'resendEnabled' => $resendEnabled], $this->fieldRules())->validate();
        Validator::make($form, ['smtpEhloDomain' => ['nullable', 'string', new ValidHostname]])->validate();
        if ($form['smtpHost'] !== $settings->smtp_host) {
            Validator::make($form, ['smtpHost' => ['nullable', 'string', new SafeSmtpHost]])->validate();
        }

        $settings->smtp_enabled = $smtpEnabled;
        if ($isNewSmtpServer) {
            $settings->keepActiveSmtpServer();
        }
        $settings->smtp_server_name = $form['smtpServerName'];
        $settings->smtp_from_address = $form['smtpFromAddress'];
        $settings->smtp_from_name = $form['smtpFromName'];
        $settings->smtp_host = $form['smtpHost'];
        $settings->smtp_port = $form['smtpPort'];
        $settings->smtp_encryption = $form['smtpEncryption'];
        $settings->smtp_username = $form['smtpUsername'];
        $settings->smtp_password = $form['smtpPassword'];
        $settings->smtp_timeout = $form['smtpTimeout'];
        $settings->smtp_ehlo_domain = $form['smtpEhloDomain'];

        $settings->resend_enabled = $resendEnabled;
        $settings->resend_api_key = $form['resendApiKey'];
        $settings->resend_from_address = $form['resendFromAddress'];
        $settings->resend_from_name = $form['resendFromName'];

        $settings->use_instance_email_settings = $form['useInstanceEmailSettings'];
        $settings->deployment_commit_details_email_notifications = $form['deploymentCommitDetailsEmailNotifications'];
        foreach (NotificationPage::eventProperties('email') as $property) {
            $settings->setAttribute(Str::snake($property), $form[$property]);
        }
        $this->saveSettings($team, $settings);
    }

    /**
     * saveEmailSettings(): never record the secret columns in the audit log.
     */
    private function saveSettings(Team $team, EmailNotificationSettings $settings): void
    {
        SaveNotificationSettings::run($settings, $team, 'email', ['smtp_password', 'resend_api_key']);
    }

    /**
     * The #[Validate] attributes of Livewire\Notifications\Email.
     *
     * @return array<string, list<string>>
     */
    private function fieldRules(): array
    {
        return [
            'smtpEnabled' => ['boolean'],
            'smtpFromAddress' => ['nullable', 'email'],
            'smtpFromName' => ['nullable', 'string'],
            'smtpHost' => ['nullable', 'string'],
            'smtpPort' => ['nullable', 'numeric', 'min:1', 'max:65535'],
            'smtpEncryption' => ['nullable', 'string', 'in:starttls,tls,none'],
            'smtpUsername' => ['nullable', 'string'],
            'smtpPassword' => ['nullable', 'string'],
            'smtpTimeout' => ['nullable', 'numeric'],
            'smtpEhloDomain' => ['nullable', 'string'],
            'resendEnabled' => ['boolean'],
            'resendApiKey' => ['nullable', 'string'],
            'resendFromAddress' => ['nullable', 'email'],
            'resendFromName' => ['nullable', 'string'],
            'emailProvider' => ['required', 'in:none,smtp,resend'],
            'useInstanceEmailSettings' => ['boolean'],
            'deploymentCommitDetailsEmailNotifications' => ['boolean'],
            ...array_fill_keys(NotificationPage::eventProperties('email'), ['boolean']),
            'testEmailAddress' => ['nullable', 'email'],
        ];
    }

    /**
     * validateSmtpSettings(). A stored host is checked again at send time, so an unchanged host must not block saving.
     *
     * @param  array<string, mixed>  $form
     *
     * @throws ValidationException
     */
    private function validateSmtp(EmailNotificationSettings $settings, array $form): void
    {
        Validator::make($form, [
            'smtpServerName' => 'nullable|string|max:255',
            'smtpFromAddress' => 'required|email',
            'smtpFromName' => 'required|string',
            'smtpHost' => $form['smtpHost'] === $settings->smtp_host ? ['required', 'string'] : ['required', 'string', new SafeSmtpHost],
            'smtpPort' => 'required|numeric',
            'smtpEncryption' => 'required|string|in:starttls,tls,none',
            'smtpUsername' => [Rule::requiredIf(SmtpPresets::requiresLogin($form['smtpHost'])), 'nullable', 'string'],
            'smtpPassword' => [Rule::requiredIf(SmtpPresets::requiresLogin($form['smtpHost'])), 'nullable', 'required_with:smtpUsername', 'string'],
            'smtpTimeout' => 'nullable|numeric',
            'smtpEhloDomain' => ['nullable', 'string', new ValidHostname],
        ], [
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
        ])->validate();
    }

    /**
     * validateResendSettings().
     *
     * @param  array<string, mixed>  $form
     *
     * @throws ValidationException
     */
    private function validateResend(array $form, bool $enabled): void
    {
        Validator::make($form, [
            'resendApiKey' => $enabled ? 'required|string' : 'nullable|string',
            'resendFromAddress' => $enabled ? 'required|email' : 'nullable|email',
            'resendFromName' => $enabled ? 'required|string' : 'nullable|string',
        ], [
            'resendApiKey.required' => 'Resend API Key is required.',
            'resendFromAddress.required' => 'From Address is required.',
            'resendFromAddress.email' => 'Please enter a valid email address.',
            'resendFromName.required' => 'From Name is required.',
        ])->validate();
    }

    /**
     * The submitted fields with the types of the Livewire properties. A text field that is not a string fails
     * validation like a wrongly typed Livewire value.
     *
     * @return array<string, mixed>
     */
    private function submittedForm(Request $request): array
    {
        $form = [];
        foreach (self::TEXT_FIELDS as $field) {
            $value = $request->input($field);
            $form[$field] = is_scalar($value) || $value === null ? ($value === null || $value === '' ? null : (string) $value) : $value;
        }
        $form['emailProvider'] ??= 'none';
        foreach ([...self::BOOLEAN_FIELDS, ...NotificationPage::eventProperties('email')] as $field) {
            $form[$field] = filter_var($request->input($field), FILTER_VALIDATE_BOOLEAN);
        }

        return $form;
    }

    /**
     * The form as Livewire syncData() fills it. Users who may not update the settings get no secret.
     *
     * @return array<string, mixed>
     */
    private function savedForm(EmailNotificationSettings $settings): array
    {
        $canUpdate = auth()->user()->can('update', $settings);
        $form = [
            'smtpServerName' => $settings->smtp_server_name,
            'smtpFromAddress' => $settings->smtp_from_address,
            'smtpFromName' => $settings->smtp_from_name,
            'smtpHost' => $settings->smtp_host,
            'smtpPort' => $settings->smtp_port === null ? null : (string) $settings->smtp_port,
            'smtpEncryption' => $settings->smtp_encryption,
            'smtpUsername' => $settings->smtp_username,
            'smtpPassword' => $canUpdate ? $settings->smtp_password : null,
            'smtpTimeout' => $settings->smtp_timeout === null ? null : (string) $settings->smtp_timeout,
            'smtpEhloDomain' => $settings->smtp_ehlo_domain,
            'resendApiKey' => $canUpdate ? $settings->resend_api_key : null,
            'resendFromAddress' => $settings->resend_from_address,
            'resendFromName' => $settings->resend_from_name,
            'emailProvider' => enabled_email_provider($settings) ?? 'none',
            'testEmailAddress' => auth()->user()->email,
            'useInstanceEmailSettings' => (bool) $settings->use_instance_email_settings,
            'deploymentCommitDetailsEmailNotifications' => (bool) $settings->deployment_commit_details_email_notifications,
        ];

        return [...$form, ...NotificationPage::savedEvents($settings, 'email')];
    }

    /**
     * @return array{0: Team, 1: EmailNotificationSettings}
     */
    private function settings(): array
    {
        $team = auth()->user()->currentTeam();
        $settings = $team->emailNotificationSettings;
        $this->authorize('view', $settings);

        return [$team, $settings];
    }

    /**
     * @return array{0: Team, 1: EmailNotificationSettings}
     */
    private function authorizeUpdate(): array
    {
        [$team, $settings] = $this->settings();
        $this->authorize('update', $settings);

        return [$team, $settings];
    }

    private function saved(Request $request): Response
    {
        NotificationPage::flashToast('success', ['Email notifications settings updated.']);

        return $this->render(null, $request);
    }

    /**
     * handleError(): the message of the exception as an error toast. The form keeps the values of the user.
     *
     * @param  array<string, mixed>  $form
     */
    private function failed(Request $request, array $form, \Throwable $e): Response
    {
        $message = $e instanceof UniqueConstraintViolationException ? 'Duplicate entry found. Please use a different name.' : $e->getMessage();
        NotificationPage::flashToast('error', [e($message)]);

        return $this->render($form, $request, $request->boolean('isNewSmtpServer'), failed: true);
    }

    /**
     * @param  array<string, mixed>|null  $form  the form after a request; null shows the saved settings
     */
    private function render(?array $form = null, ?Request $request = null, bool $isNewSmtpServer = false, bool $failed = false): Response
    {
        [$team, $settings] = $this->settings();
        $settings->refresh();
        if ($request !== null) {
            NotificationPage::resolveUrl($request, 'notifications.email');
        }
        $user = auth()->user();
        $form ??= $this->savedForm($settings);
        $canSendTest = $user->isAdminFromSession() && $user->can('sendTest', $settings);

        return Inertia::render('Notifications/Email', [
            'title' => 'Notifications | Coolify',
            'form' => $form,
            'isNewSmtpServer' => $isNewSmtpServer,
            'failed' => $failed,
            'activeEmailProvider' => enabled_email_provider($settings) ?? 'none',
            'providerLabels' => email_provider_labels(),
            'isCloud' => isCloud(),
            'canUpdate' => $user->can('update', $settings),
            'eventGroups' => collect(self::EVENT_GROUPS)->map(fn (array $group, string $id): array => [
                'id' => $id,
                'label' => $group[0],
                'events' => collect($group[1])->map(fn (string $label, string $event): array => [
                    'key' => $event,
                    'property' => NotificationPage::eventProperty($event, 'email'),
                    'label' => $label,
                    'enabled' => (bool) $form[NotificationPage::eventProperty($event, 'email')],
                ])->values()->all(),
            ])->values()->all(),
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
                'enabled' => $canSendTest && $team->isNotificationEnabled('email'),
                'disabledTitle' => $canSendTest ? 'Save an email provider first.' : 'Only admins can send a test email.',
            ],
            'searchItems' => NotificationPage::searchItems(),
            'urls' => [
                'save' => route('notifications.email.save', absolute: false),
                'instantSave' => route('notifications.email.instant-save', absolute: false),
                'commitDetails' => route('notifications.email.commit-details', absolute: false),
                'event' => route('notifications.email.event', absolute: false),
                'test' => route('notifications.email.test', absolute: false),
                'switchServer' => route('notifications.email.smtp-server.switch', absolute: false),
                'addServer' => route('notifications.email.smtp-server.add', absolute: false),
                'renameServer' => route('notifications.email.smtp-server.rename', absolute: false),
                'deleteServer' => route('notifications.email.smtp-server.delete', absolute: false),
            ],
        ]);
    }
}
