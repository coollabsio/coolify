<?php

use App\Http\Controllers\Web\Notifications\NotificationPage;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;

/** @param array<string, mixed> $values columns with plain values for the encrypted ones */
function notificationRow(string $channel, string $team, array $values): void
{
    $class = 'App\\Models\\'.ucfirst($channel).'NotificationSettings';
    $casts = (new $class)->getCasts();
    foreach ($values as $column => $value) {
        if ($value !== null && ($casts[$column] ?? null) === 'encrypted') {
            $values[$column] = Crypt::encryptString($value);
        }
    }
    $values === [] || DB::table("{$channel}_notification_settings")->where('team_id', DB::table('teams')->where('name', $team)->value('id'))->update($values);
}

/** @return array<string, mixed> a form of a channel page with every event on, without the fields in $without */
function channelForm(string $channel, array $values = [], array $without = []): array
{
    $threads = [];
    foreach ($channel === 'telegram' ? NotificationPage::EVENT_GROUPS : [] as $events) {
        foreach (array_keys($events) as $event) {
            $threads['telegramNotifications'.ucfirst($event).'ThreadId'] = null;
        }
    }

    return Arr::except([...CHANNEL_FORMS[$channel], ...$threads, ...array_fill_keys(NotificationPage::eventProperties($channel), true), ...$values], $without);
}

const CHANNEL_FORMS = [
    'discord' => ['discordEnabled' => true, 'discordWebhookUrl' => 'https://discord.sslip.io/new', 'discordPingEnabled' => false, 'discordPingText' => null],
    'telegram' => ['telegramEnabled' => true, 'telegramToken' => 'new', 'telegramChatId' => '56'],
    'slack' => ['slackEnabled' => true, 'slackWebhookUrl' => 'https://slack.sslip.io/new'],
    'pushover' => ['pushoverEnabled' => true, 'pushoverUserKey' => 'new', 'pushoverApiToken' => 'new'],
    'ntfy' => ['ntfyEnabled' => true, 'ntfyUrl' => 'https://ntfy.sh', 'ntfyTopic' => 'alerts', 'ntfyAuthMethod' => 'token', 'ntfyToken' => 'tk', 'ntfyUsername' => 'u', 'ntfyPassword' => 'p',
        'ntfyPrioritySuccessEvents' => 1, 'ntfyPriorityInfoEvents' => '3', 'ntfyPriorityWarningEvents' => 4, 'ntfyPriorityErrorEvents' => 5],
    'gotify' => ['gotifyEnabled' => true, 'gotifyUrl' => 'https://gotify.sslip.io', 'gotifyToken' => 'new'],
    'webhook' => ['webhookEnabled' => true, 'webhookUrl' => 'https://hooks.sslip.io/new', 'webhookAuthorizationHeader' => null],
];

const CHANNEL_ROWS = [
    'discord' => ['discord_enabled' => true, 'discord_webhook_url' => 'https://discord.example.com/hook', 'discord_ping_text' => '<@1>', 'discord_ping_enabled' => true],
    'telegram' => ['telegram_enabled' => true, 'telegram_token' => ' 1:token ', 'telegram_chat_id' => '55', 'telegram_notifications_deployment_success_thread_id' => '7'],
    'slack' => ['slack_enabled' => true, 'slack_webhook_url' => 'https://slack.example.com/hook'],
    'pushover' => ['pushover_enabled' => true, 'pushover_user_key' => 'user', 'pushover_api_token' => 'token'],
    'ntfy' => ['ntfy_enabled' => true, 'ntfy_url' => 'https://ntfy.sh', 'ntfy_topic' => 'alerts', 'ntfy_auth_method' => 'basic', 'ntfy_username' => 'user', 'ntfy_password' => 'pass'],
    'gotify' => ['gotify_enabled' => true, 'gotify_url' => 'https://gotify.sslip.io', 'gotify_token' => 'token'],
    'webhook' => ['webhook_enabled' => true, 'webhook_url' => 'https://hooks.sslip.io/a', 'webhook_authorization_header' => 'Bearer x'],
];

describe('notification channels', function () {
    it('show the settings', function (string $user, string $channel) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $channel) {
            notificationRow($channel, 'Bakery', CHANNEL_ROWS[$channel]);
            $browser->login($user);
            $browser->visit("/notifications/$channel");
        });
    })->with(['owner', 'member'])->with(array_keys(CHANNEL_ROWS));

    it('are closed for users without a grant on the team', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $user === 'guest' || $browser->login($user);
            $browser->get('/notifications/slack?ui=svelte');
            inertiaForm($browser, '/notifications/slack', channelForm('slack'));
            inertiaForm($browser, '/notifications/email', page: '/notifications/email');
        });
    })->with(['granted', 'guest']);

    it('refuse changes of members', function (string $action) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($action) {
            $browser->login('member');
            inertiaForm($browser, "/notifications/$action", channelForm('discord'), page: '/notifications/discord');
        });
    })->with(['discord', 'discord/enabled', 'discord/event', 'discord/test', 'discord/ping', 'email', 'email/instant-save', 'email/commit-details', 'email/event', 'email/test',
        'email/smtp-server/switch', 'email/smtp-server/add', 'email/smtp-server/rename', 'email/smtp-server/delete']);

    it('save', function (string $channel, array $values = [], bool $saved = true, string $action = '', array $without = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($channel, $values, $saved, $action, $without) {
            notificationRow($channel, 'Bakery', $saved ? CHANNEL_ROWS[$channel] : []);
            $browser->login('owner');
            inertiaForm($browser, "/notifications/$channel$action", channelForm($channel, $values, $without), page: "/notifications/$channel");
        });
    })->with([
        ['discord'], ['discord', [], false], ['discord', ['discordEnabled' => false, 'discordWebhookUrl' => '']], ['discord', ['discordWebhookUrl' => null]], ['discord', ['discordWebhookUrl' => 'http://127.0.0.1/x']],
        ['discord', ['discordWebhookUrl' => ['x'], 'discordPingText' => str_repeat('x', 501), 'discordPingEnabled' => 'x']], ['discord', [], true, '', ['discordEnabled', 'statusChangeDiscordNotifications']],
        ['discord', ['discordEnabled' => false], true, '/enabled'], ['discord', ['discordEnabled' => false, 'discordWebhookUrl' => null], true, '/enabled'], ['discord', ['discordEnabled' => 'x'], false, '/enabled'],
        ['discord', ['discordPingEnabled' => true], true, '/ping'], ['discord', ['discordPingEnabled' => null], true, '/ping'], ['discord', ['discordPingEnabled' => false, 'discordWebhookUrl' => 'x'], true, '/ping'],
        ['discord', ['property' => 'statusChangeDiscordNotifications'], true, '/event'], ['discord', ['property' => 'x'], true, '/event'], ['discord', [], true, '/event'],
        ['discord', ['property' => 'statusChangeDiscordNotifications', 'discordWebhookUrl' => 'x'], true, '/event'],
        ['telegram'], ['telegram', ['telegramNotificationsRestartLimitReachedThreadId' => str_repeat('1', 256), 'telegramNotificationsServerPatchThreadId' => '12']], ['telegram', ['telegramNotificationsServerPatchThreadId' => '12']],
        ['telegram', ['telegramToken' => null], true, '/enabled'], ['slack'], ['slack', ['slackWebhookUrl' => 'ftp://x.sslip.io']], ['slack', ['slackWebhookUrl' => null], true, '/enabled'],
        ['pushover'], ['pushover', ['pushoverUserKey' => null, 'pushoverApiToken' => null], true, '/enabled'], ['pushover', ['pushoverUserKey' => null]],
        ['ntfy'], ['ntfy', ['ntfyAuthMethod' => 'none']], ['ntfy', ['ntfyAuthMethod' => 'basic']], ['ntfy', ['ntfyAuthMethod' => 'x', 'ntfyToken' => "a\tb", 'ntfyTopic' => 'a b', 'ntfyPriorityInfoEvents' => 6, 'ntfyPriorityErrorEvents' => 'x']],
        ['ntfy', ['ntfyTopic' => 'a b', 'ntfyUrl' => 'http://10.0.0.1'], true, '/enabled'], ['ntfy', ['ntfyTopic' => null, 'ntfyUrl' => null], true, '/enabled'], ['ntfy', ['ntfyTopic' => null, 'ntfyUrl' => null]],
        ['gotify'], ['gotify', ['gotifyToken' => null]], ['webhook'], ['webhook', ['webhookAuthorizationHeader' => "a\nb"]], ['webhook', ['webhookAuthorizationHeader' => 'Bearer y', 'webhookEnabled' => false]],
        ['webhook', ['webhookUrl' => null], true, '/enabled'],
    ]);

    it('send a test', function (string $channel, array $http = [], array $row = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($channel, $http, $row) {
            notificationRow($channel, 'Bakery', [...CHANNEL_ROWS[$channel], ...$row]);
            $browser->login('owner');
            $browser->outside(http: $http);
            foreach ([1, 2] as $try) {
                inertiaForm($browser, "/notifications/$channel/test", channelForm($channel), page: "/notifications/$channel");
            }
        });
    })->with([
        ['discord'], ['slack'], ['pushover'], ['ntfy'], ['gotify'], ['webhook'], ['slack', [], ['slack_enabled' => false]],
        ['telegram', [['match' => 'telegram.org', 'body' => ['ok' => true]]]], ['telegram', [['match' => 'telegram.org', 'status' => 401, 'body' => ['ok' => false]]]],
        ['telegram', [['match' => 'telegram.org', 'status' => 400, 'body' => ['description' => 'Bad Request: <chat> not found']]]], ['telegram', [['match' => 'telegram.org', 'status' => 500, 'body' => 'x']]],
        ['telegram', [['match' => 'telegram.org', 'status' => 400, 'body' => ['description' => 'Bad Request: inline keyboard button URL is invalid']]]],
        ['telegram', [['match' => 'telegram.org', 'error' => 'connect']]], ['telegram', [], ['telegram_token' => null, 'telegram_chat_id' => null]],
    ]);
});

const TEAM_EMAIL_FORM = [...EMAIL_FORM, 'smtpHost' => 'mail.sslip.io', 'useInstanceEmailSettings' => false, 'deploymentCommitDetailsEmailNotifications' => true, 'testEmailAddress' => 'to@example.com',
    'deploymentSuccessEmailNotifications' => true, 'serverPatchEmailNotifications' => 'on'];

/** The email settings of a team with secrets and two saved servers. */
function teamEmailRow(array $values = []): void
{
    DB::table('email_notification_settings')->where('team_id', DB::table('teams')->where('name', 'Bakery')->value('id'))->update([...emailRow(), 'use_instance_email_settings' => false, ...$values]);
}

describe('notification email', function () {
    it('shows the settings', function (string $user, ?array $row) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $row) {
            $row === null || teamEmailRow($row);
            $browser->login($user);
            $browser->visit('/notifications/email');
        });
    })->with(['owner', 'member'])->with([[null], [[]], [['use_instance_email_settings' => true, 'smtp_enabled' => false, 'smtp_server_name' => 'First']]]);

    it('saves', function (string $action, array $form = [], bool $saved = true, string $user = 'owner') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($action, $form, $saved, $user) {
            $saved && teamEmailRow();
            $browser->login($user);
            inertiaForm($browser, "/notifications/email$action", [...TEAM_EMAIL_FORM, ...$form], page: '/notifications/email');
        });
    })->with([
        ['', ['smtpUsername' => 'u', 'smtpPassword' => 'p']], ['', ['smtpUsername' => 'u']], ['', [], false], ['', ['smtpHost' => 'one.example.com']], ['', ['smtpHost' => '127.0.0.1']], ['', ['smtpHost' => 'no.invalid']],
        ['', ['smtpHost' => 'a b']], ['', ['smtpHost' => '169.254.169.254']], ['', ['smtpHost' => 'smtp.gmail.com']], ['', ['smtpPort' => null, 'select' => true]], ['', ['smtpPort' => null]],
        ['', ['isNewSmtpServer' => true, 'smtpServerName' => 'New']], ['', ['emailProvider' => 'resend', 'resendApiKey' => 'k', 'resendFromAddress' => 'r@example.com', 'resendFromName' => 'R']],
        ['', ['emailProvider' => 'resend']], ['', ['emailProvider' => 'none']], ['', ['emailProvider' => 'x']], ['', ['useInstanceEmailSettings' => true]], ['', ['smtpEhloDomain' => 'a b', 'useInstanceEmailSettings' => true]],
        ['', ['testEmailAddress' => 'x', 'smtpPort' => '70000']], ['/instant-save', ['useInstanceEmailSettings' => true]], ['/instant-save', ['smtpHost' => '127.0.0.1']],
        ['/commit-details'], ['/commit-details', ['smtpPort' => 'x']], ['/event', ['property' => 'serverPatchEmailNotifications']], ['/event', ['property' => 'x']],
        ['/event', ['property' => 'serverPatchEmailNotifications', 'smtpHost' => '127.0.0.1']],
        ['/smtp-server/switch', ['id' => 'server-2']], ['/smtp-server/switch', ['id' => 'active', 'isNewSmtpServer' => true]], ['/smtp-server/switch', ['id' => 'x']],
        ['/smtp-server/add', ['name' => 'New', 'template' => 'sendgrid']], ['/smtp-server/add', ['name' => 'New']], ['/smtp-server/add'], ['/smtp-server/add', ['name' => 'New', 'template' => 'x', 'isNewSmtpServer' => true]],
        ['/smtp-server/rename', ['name' => 'Renamed <b>']], ['/smtp-server/rename'], ['/smtp-server/delete'], ['/smtp-server/delete', [], false],
    ]);

    it('explains a refused host to an instance admin', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->login('root');
            inertiaForm($browser, '/notifications/email', [...TEAM_EMAIL_FORM, 'smtpHost' => '127.0.0.1']);
        });
    });

    it('sends a test', function (array $row, array $form = [], array $http = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($row, $form, $http) {
            teamEmailRow($row);
            $browser->login('owner');
            $browser->outside(http: $http);
            foreach ([1, 2] as $try) {
                inertiaForm($browser, '/notifications/email/test', [...TEAM_EMAIL_FORM, ...$form], page: '/notifications/email');
            }
        });
    })->with([
        'sent' => [fn () => ['smtp_enabled' => false, 'resend_enabled' => true, 'resend_api_key' => Crypt::encryptString('k'), 'resend_from_address' => Crypt::encryptString('r@example.com')], [], [['match' => 'resend.com', 'body' => ['id' => '1']]]],
        'refused' => [fn () => ['smtp_enabled' => false, 'resend_enabled' => true, 'resend_api_key' => Crypt::encryptString('k'), 'resend_from_address' => Crypt::encryptString('r@example.com')], [], [['match' => 'resend.com', 'status' => 403, 'body' => ['statusCode' => 403, 'name' => 'x', 'message' => 'No']]]],
        'local host' => [fn () => ['smtp_host' => Crypt::encryptString('127.0.0.1')], []], 'no address' => [fn () => [], ['testEmailAddress' => null]], 'wrong address' => [fn () => [], ['testEmailAddress' => 'x']],
        'no provider of the instance' => [fn () => ['use_instance_email_settings' => true], []],
    ]);
});
