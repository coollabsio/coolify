<?php

namespace App\Http\Controllers\Web\Notifications;

use App\Actions\Notifications\SaveNotificationSettings;
use App\Actions\Notifications\SendTestNotification;
use App\Http\Controllers\Controller;
use App\Models\NtfyNotificationSettings;
use App\Models\Team;
use App\Rules\SafeWebhookUrl;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) versions of the Discord, Telegram, Slack, Pushover, Ntfy, Gotify, and Webhook notification pages
 * (Livewire\Notifications\*). Every mutation authorizes `update` (the test: `sendTest`) on the settings of the
 * current team, like the Livewire actions, and answers with the page: its `form` prop is the form after the
 * request, as the Livewire properties would be. Like handleError(), a failed action is only an error toast.
 *
 * The secret fields (webhook URLs, tokens, keys, topic IDs) reach the browser only for users who may update the
 * settings, as in Livewire, where those users see them in the password inputs.
 */
class ChannelController extends Controller
{
    /**
     * The fields of each channel besides the enabled switch and the events, in the names of the Livewire properties.
     * Each saves to the snake-case column of its name. `required` is the message of instantSave<Channel>Enabled(); a
     * field without it is optional. `rules` are added to the format rule (`url`: SafeWebhookUrl, else string);
     * `requiredIfEnabled` false drops required_if; `validateOnEnable` also checks the format when the channel is
     * switched; `alwaysRequired` marks the input required in the browser also while the channel is off.
     * `extras` are the other properties of the page (Livewire #[Validate] rules), each saved to its snake-case column;
     * a `secret` one reaches only users who may update the settings, an `int` one is a number.
     */
    private const CHANNELS = [
        'discord' => [
            'name' => 'Discord',
            'description' => 'Send team notifications to a Discord channel through an incoming webhook.',
            'fields' => [
                'discordWebhookUrl' => ['label' => 'Webhook URL', 'helper' => 'Create an incoming webhook in your Discord server settings.', 'wide' => true, 'url' => true, 'required' => 'Discord Webhook URL is required.'],
            ],
            'extras' => [
                'discordPingEnabled' => ['rules' => ['boolean'], 'bool' => true],
                'discordPingText' => ['rules' => ['nullable', 'string', 'max:500']],
            ],
        ],
        'telegram' => [
            'name' => 'Telegram',
            'description' => 'Deliver team notifications through a Telegram bot and chat.',
            'fields' => [
                'telegramToken' => ['label' => 'Bot API token', 'helper' => 'Create a bot with BotFather to obtain this token.', 'autocomplete' => 'new-password', 'required' => 'Telegram Token is required.'],
                'telegramChatId' => ['label' => 'Chat ID', 'helper' => 'Add the bot to your chat, then enter that chat ID.', 'autocomplete' => 'new-password', 'required' => 'Telegram Chat ID is required.'],
            ],
        ],
        'slack' => [
            'name' => 'Slack',
            'description' => 'Send team notifications to Slack through an incoming webhook.',
            'fields' => [
                'slackWebhookUrl' => ['label' => 'Webhook URL', 'helper' => 'Create an incoming webhook in your Slack app settings.', 'wide' => true, 'url' => true, 'required' => 'Slack Webhook URL is required.'],
            ],
        ],
        'pushover' => [
            'name' => 'Pushover',
            'description' => 'Deliver team alerts through your Pushover application.',
            'fields' => [
                'pushoverUserKey' => ['label' => 'User key', 'helper' => 'Find this in the Pushover dashboard.', 'required' => 'Pushover User Key is required.'],
                'pushoverApiToken' => ['label' => 'API token', 'helper' => 'Create an application in Pushover to generate this token.', 'required' => 'Pushover API Token is required.'],
            ],
        ],
        'ntfy' => [
            'name' => 'Ntfy',
            'description' => 'Publish team alerts to a topic on ntfy.sh or your own ntfy server.',
            'fields' => [
                'ntfyUrl' => ['label' => 'Server URL', 'helper' => 'Use https://ntfy.sh or the URL of your own ntfy server. A server on a private network must be allowed in Settings → Advanced.', 'type' => 'text', 'placeholder' => 'https://ntfy.sh', 'url' => true, 'requiredIfEnabled' => false, 'validateOnEnable' => true, 'alwaysRequired' => true, 'required' => 'Ntfy Server URL is required.'],
                'ntfyTopic' => ['label' => 'Topic', 'helper' => 'Letters, numbers, hyphens, and underscores. On a public server, anyone who knows the topic can read it, so pick one that is hard to guess.', 'autocomplete' => 'new-password', 'placeholder' => 'coolify-alerts', 'rules' => ['max:64', 'regex:/\A[a-zA-Z0-9_-]+\z/'], 'requiredIfEnabled' => false, 'validateOnEnable' => true, 'alwaysRequired' => true, 'required' => 'Ntfy Topic is required.', 'messages' => ['regex' => 'Ntfy Topic may only contain letters, numbers, hyphens, and underscores.']],
            ],
            'extras' => [
                'ntfyAuthMethod' => ['rules' => ['string', 'in:none,token,basic']],
                'ntfyToken' => ['rules' => ['nullable', 'string', 'max:255', 'not_regex:/[\x00-\x1F\x7F]/'], 'secret' => true],
                'ntfyUsername' => ['rules' => ['nullable', 'string', 'max:255', 'not_regex:/[\x00-\x1F\x7F]/'], 'secret' => true],
                'ntfyPassword' => ['rules' => ['nullable', 'string', 'max:255', 'not_regex:/[\x00-\x1F\x7F]/'], 'secret' => true],
                'ntfyPrioritySuccessEvents' => ['rules' => ['integer', 'min:1', 'max:5'], 'int' => true],
                'ntfyPriorityInfoEvents' => ['rules' => ['integer', 'min:1', 'max:5'], 'int' => true],
                'ntfyPriorityWarningEvents' => ['rules' => ['integer', 'min:1', 'max:5'], 'int' => true],
                'ntfyPriorityErrorEvents' => ['rules' => ['integer', 'min:1', 'max:5'], 'int' => true],
            ],
        ],
        'gotify' => [
            'name' => 'Gotify',
            'description' => 'Deliver team alerts through your self-hosted Gotify server.',
            'fields' => [
                'gotifyUrl' => ['label' => 'Server URL', 'helper' => 'e.g. https://gotify.example.com', 'type' => 'text', 'url' => true, 'required' => 'Gotify Server URL is required.'],
                'gotifyToken' => ['label' => 'Application token', 'helper' => 'Create an application in your Gotify server to generate this token.', 'required' => 'Gotify Application Token is required.'],
            ],
        ],
        'webhook' => [
            'name' => 'Webhook',
            'description' => 'Send JSON event payloads to your own HTTP endpoint.',
            'fields' => [
                'webhookUrl' => ['label' => 'Webhook URL', 'helper' => 'Coolify sends POST requests to this HTTP or HTTPS endpoint.', 'wide' => true, 'url' => true, 'required' => 'Webhook URL is required.'],
                'webhookAuthorizationHeader' => ['label' => 'Authorization Header', 'helper' => 'Optional. Coolify sends this value in the Authorization header of each request, for example: Bearer your-token.', 'wide' => true, 'placeholder' => 'Bearer your-token', 'requiredIfEnabled' => false, 'rules' => ['max:4096', 'not_regex:/[\r\n]/']],
            ],
        ],
    ];

    /** Telegram topic IDs with a length limit (the #[Validate] attributes of Livewire\Notifications\Telegram). */
    private const LIMITED_THREAD_EVENTS = ['restartLimitReached', 'imageVulnerabilities'];

    public function discord(): Response
    {
        return $this->render('discord');
    }

    public function telegram(): Response
    {
        return $this->render('telegram');
    }

    public function slack(): Response
    {
        return $this->render('slack');
    }

    public function pushover(): Response
    {
        return $this->render('pushover');
    }

    public function ntfy(): Response
    {
        return $this->render('ntfy');
    }

    public function gotify(): Response
    {
        return $this->render('gotify');
    }

    public function webhook(): Response
    {
        return $this->render('webhook');
    }

    /**
     * The Save button and the unsaved bar (Livewire submit()).
     */
    public function save(Request $request, string $channel): Response
    {
        [$team, $settings] = $this->authorizeUpdate($channel);
        $form = $this->submittedForm($request, $channel);

        try {
            $this->saveForm($team, $settings, $channel, $form);
        } catch (\Throwable $e) {
            return $this->failed($request, $channel, $form, $e);
        }

        return $this->saved($request, $channel, $form);
    }

    /**
     * The Enable/Disable button (channel-actions.blade.php: $set of <channel>Enabled, then
     * instantSave<Channel>Enabled()). The form carries the new state. The fields of the channel are required in
     * both directions, then the whole form is saved; on an error the switch returns to its saved state.
     */
    public function toggleEnabled(Request $request, string $channel): Response
    {
        [$team, $settings] = $this->authorizeUpdate($channel);
        $form = $this->submittedForm($request, $channel);

        try {
            $rules = [];
            $messages = [];
            foreach (self::CHANNELS[$channel]['fields'] as $property => $field) {
                if (! isset($field['required'])) {
                    continue;
                }
                $rules[$property] = ['required', ...(($field['validateOnEnable'] ?? false) ? $this->formatRules($field) : [])];
                $messages["{$property}.required"] = $field['required'];
                foreach ($field['messages'] ?? [] as $rule => $message) {
                    $messages["{$property}.{$rule}"] = $message;
                }
            }
            Validator::make($form, $rules, $messages)->validate();
            $this->saveForm($team, $settings, $channel, $form);
        } catch (\Throwable $e) {
            $form[$this->enabledProperty($channel)] = (bool) $settings->refresh()->{$channel.'_enabled'};

            return $this->failed($request, $channel, $form, $e);
        }

        return $this->saved($request, $channel, $form);
    }

    /**
     * The "Critical event mention" listbox of Discord (instantSaveDiscordPingEnabled()).
     */
    public function togglePing(Request $request): Response
    {
        [$team, $settings] = $this->authorizeUpdate('discord');
        $form = $this->submittedForm($request, 'discord');

        try {
            Validator::make($form, ['discordPingEnabled' => 'required'])->validate();
            $this->saveForm($team, $settings, 'discord', $form);
        } catch (\Throwable $e) {
            $form['discordPingEnabled'] = (bool) $settings->refresh()->discord_ping_enabled;

            return $this->failed($request, 'discord', $form, $e);
        }

        return $this->saved($request, 'discord', $form);
    }

    /**
     * An option of an event list (TogglesNotificationEvents::toggleEvent()): flips the event and saves the form.
     */
    public function toggleEvent(Request $request, string $channel): Response
    {
        [$team, $settings] = $this->authorizeUpdate($channel);
        $property = $request->input('property');
        abort_unless(is_string($property) && in_array($property, NotificationPage::eventProperties($channel), true), 404);

        $form = $this->submittedForm($request, $channel);
        $form[$property] = ! ($form[$property] ?? false);

        try {
            $this->saveForm($team, $settings, $channel, $form);
        } catch (\Throwable $e) {
            $form[$property] = ! $form[$property];
            $settings->refresh();

            return $this->failed($request, $channel, $form, $e);
        }

        return $this->saved($request, $channel, $form);
    }

    /**
     * The "Send test" button (sendTestNotification()). It sends with the saved settings; the form is not saved.
     */
    public function test(Request $request, string $channel): Response
    {
        [$team, $settings] = $this->settings($channel);
        $this->authorize('sendTest', $settings);
        $form = $this->submittedForm($request, $channel);

        try {
            $result = SendTestNotification::run($team, $settings, $channel);
        } catch (\Throwable $e) {
            return $this->failed($request, $channel, $form, $e);
        }
        NotificationPage::flashToast($result['event'], $result['messages']);

        return $this->render($channel, $form, $request);
    }

    /**
     * Livewire saveModel(): validate every field (the #[Validate] attributes), save, and refresh the session.
     *
     * @param  array<string, mixed>  $form
     */
    private function saveForm(Team $team, Model $settings, string $channel, array $form): void
    {
        Validator::make($form, $this->rules($channel))->validate();

        foreach (array_keys($this->rules($channel)) as $property) {
            $settings->setAttribute(Str::snake($property), $form[$property]);
        }
        if ($settings instanceof NtfyNotificationSettings) {
            $settings->clearUnusedCredentials();
        }
        SaveNotificationSettings::run($settings, $team, $channel);
        refreshSession();
    }

    /**
     * @return array<string, list<mixed>>
     */
    private function rules(string $channel): array
    {
        $rules = [$this->enabledProperty($channel) => ['boolean']];
        foreach (self::CHANNELS[$channel]['fields'] as $property => $field) {
            $requiredIf = ($field['requiredIfEnabled'] ?? true) ? ["required_if:{$this->enabledProperty($channel)},true"] : [];
            $rules[$property] = [...$requiredIf, 'nullable', ...$this->formatRules($field)];
        }
        foreach (self::CHANNELS[$channel]['extras'] ?? [] as $property => $extra) {
            $rules[$property] = $extra['rules'];
        }
        foreach (NotificationPage::eventProperties($channel) as $property) {
            $rules[$property] = ['boolean'];
        }
        foreach ($this->threadProperties($channel) as $event => $property) {
            $rules[$property] = in_array($event, self::LIMITED_THREAD_EVENTS, true) ? ['nullable', 'string', 'max:255'] : ['nullable', 'string'];
        }

        return $rules;
    }

    /**
     * The rules of the value of a field (without required).
     *
     * @param  array<string, mixed>  $field
     * @return list<mixed>
     */
    private function formatRules(array $field): array
    {
        return [($field['url'] ?? false) ? new SafeWebhookUrl : 'string', ...($field['rules'] ?? [])];
    }

    /**
     * The topic ID property of each Telegram event, for example telegramNotificationsDeploymentSuccessThreadId.
     *
     * @return array<string, string>
     */
    private function threadProperties(string $channel): array
    {
        if ($channel !== 'telegram') {
            return [];
        }
        $properties = [];
        foreach (NotificationPage::EVENT_GROUPS as $events) {
            foreach (array_keys($events) as $event) {
                $properties[$event] = 'telegramNotifications'.Str::studly($event).'ThreadId';
            }
        }

        return $properties;
    }

    private function enabledProperty(string $channel): string
    {
        return $channel.'Enabled';
    }

    /**
     * The submitted form, with only the properties of the channel. A missing field is null (a missing switch false),
     * so that the validation rejects it as Livewire would reject a wrongly typed property.
     *
     * @return array<string, mixed>
     */
    private function submittedForm(Request $request, string $channel): array
    {
        $form = [];
        foreach (array_keys($this->rules($channel)) as $property) {
            $value = $request->input($property);
            $form[$property] = is_string($value) && $value === '' ? null : $value;
        }

        return $form;
    }

    /**
     * The form as Livewire syncData() fills it. Users who may not update the settings get no secret.
     *
     * @return array<string, mixed>
     */
    private function savedForm(Model $settings, string $channel): array
    {
        $canUpdate = auth()->user()->can('update', $settings);
        $form = [$this->enabledProperty($channel) => (bool) $settings->{$channel.'_enabled'}];
        foreach (array_keys(self::CHANNELS[$channel]['fields']) as $property) {
            $form[$property] = $canUpdate ? $settings->getAttribute(Str::snake($property)) : null;
        }
        foreach (self::CHANNELS[$channel]['extras'] ?? [] as $property => $extra) {
            $value = $settings->getAttribute(Str::snake($property));
            $form[$property] = match (true) {
                ($extra['secret'] ?? false) && ! $canUpdate => null,
                $extra['bool'] ?? false => (bool) $value,
                $extra['int'] ?? false => (int) $value,
                default => $value,
            };
        }
        if ($channel === 'ntfy') {
            $form['ntfyAuthMethod'] ??= 'basic';
        }
        foreach ($this->threadProperties($channel) as $property) {
            $form[$property] = $canUpdate ? $settings->getAttribute(Str::snake($property)) : null;
        }

        return [...$form, ...NotificationPage::savedEvents($settings, $channel)];
    }

    /**
     * @return array{0: Team, 1: Model}
     */
    private function settings(string $channel): array
    {
        $team = auth()->user()->currentTeam();
        $settings = $team->{$channel.'NotificationSettings'};
        $this->authorize('view', $settings);

        return [$team, $settings];
    }

    /**
     * @return array{0: Team, 1: Model}
     */
    private function authorizeUpdate(string $channel): array
    {
        [$team, $settings] = $this->settings($channel);
        $this->authorize('update', $settings);

        return [$team, $settings];
    }

    /**
     * @param  array<string, mixed>  $form
     */
    private function saved(Request $request, string $channel, array $form): Response
    {
        NotificationPage::flashToast('success', ['Settings saved.']);

        return $this->render($channel, $form, $request);
    }

    /**
     * handleError(): the message of the exception as an error toast.
     *
     * @param  array<string, mixed>  $form
     */
    private function failed(Request $request, string $channel, array $form, \Throwable $e): Response
    {
        NotificationPage::flashToast('error', [e($e->getMessage())]);

        return $this->render($channel, $form, $request);
    }

    /**
     * @param  array<string, mixed>|null  $form  the form after a request; null shows the saved settings
     */
    private function render(string $channel, ?array $form = null, ?Request $request = null): Response
    {
        [, $settings] = $this->settings($channel);
        $settings->refresh();
        if ($request !== null) {
            NotificationPage::resolveUrl($request, "notifications.{$channel}");
        }
        $user = auth()->user();
        $definition = self::CHANNELS[$channel];
        // The event lists show the saved events (event-grid.blade.php reads the settings model).
        $form = [...($form ?? $this->savedForm($settings, $channel)), ...NotificationPage::savedEvents($settings, $channel)];

        return Inertia::render('Notifications/Channel', [
            'title' => "{$definition['name']} Notifications | Coolify",
            'channel' => $channel,
            'name' => $definition['name'],
            'description' => $definition['description'],
            'enabledProperty' => $this->enabledProperty($channel),
            'fields' => collect($definition['fields'])->map(fn (array $field, string $property): array => [
                'property' => $property,
                'label' => $field['label'],
                'helper' => $field['helper'],
                'wide' => $field['wide'] ?? false,
                'autocomplete' => $field['autocomplete'] ?? null,
                'type' => $field['type'] ?? 'password',
                'placeholder' => $field['placeholder'] ?? null,
                'required' => isset($field['required']),
                'alwaysRequired' => $field['alwaysRequired'] ?? false,
            ])->values()->all(),
            'form' => $form,
            'eventGroups' => NotificationPage::eventGroups($settings, $channel),
            'threadProperties' => (object) $this->threadProperties($channel),
            'canUpdate' => $user->can('update', $settings),
            'canSendTest' => $user->can('sendTest', $settings),
            'searchItems' => NotificationPage::searchItems(),
            'urls' => [
                'save' => route('notifications.channel.save', $channel, absolute: false),
                'enabled' => route('notifications.channel.enabled', $channel, absolute: false),
                'event' => route('notifications.channel.event', $channel, absolute: false),
                'test' => route('notifications.channel.test', $channel, absolute: false),
                'ping' => $channel === 'discord' ? route('notifications.discord.ping', absolute: false) : null,
            ],
        ]);
    }
}
