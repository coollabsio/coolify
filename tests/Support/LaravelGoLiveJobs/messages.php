<?php

use App\Jobs\SendMessageToDiscordJob;
use App\Jobs\SendMessageToGotifyJob;
use App\Jobs\SendMessageToNtfyJob;
use App\Jobs\SendMessageToPushoverJob;
use App\Jobs\SendMessageToSlackJob;
use App\Jobs\SendMessageToTelegramJob;
use App\Jobs\SendWebhookJob;
use App\Models\DiscordNotificationSettings;
use App\Models\GotifyNotificationSettings;
use App\Models\InstanceSettings;
use App\Models\PushoverNotificationSettings;
use App\Models\SlackNotificationSettings;
use App\Models\Team;
use App\Models\TelegramNotificationSettings;
use App\Models\User;
use App\Models\WebhookNotificationSettings;
use Illuminate\Support\Facades\DB;

$settings = [
    'Discord' => DiscordNotificationSettings::class, 'Gotify' => GotifyNotificationSettings::class, 'Pushover' => PushoverNotificationSettings::class,
    'Slack' => SlackNotificationSettings::class, 'Telegram' => TelegramNotificationSettings::class, 'Webhook' => WebhookNotificationSettings::class,
];
$buttons = [['text' => 'Öpen "it"', 'url' => 'https://coolify.example.com/a?b=1&c=2'], ['text' => 'Local', 'url' => 'http://localhost/x'], ['url' => 'https://c.example.com'], ['text' => 'Fourth', 'url' => 'https://d.example.com']];
$card = ['title' => 'Backup <failed> é', 'message' => "Line 1\nLine 2 / <b>", 'buttons' => $buttons, 'level' => 'error'];
$jobs = [
    'Discord' => [SendMessageToDiscordJob::class, [
        'message' => ['title' => 'Titel é', 'description' => 'a/b <c>', 'color' => 16740191, 'isCritical' => true, 'pingText' => '<@&42>', 'fields' => [['name' => 'Projekt', 'value' => 'shop', 'inline' => true]]],
        'webhookUrl' => 'https://discord.com/api/webhooks/1/secret',
    ]],
    'Slack' => [SendMessageToSlackJob::class, ['message' => ['title' => 'Titel', 'description' => '*bold* é', 'color' => '#ff0000'], 'webhookUrl' => 'https://hooks.slack.com/services/T/B/secret']],
    'Webhook' => [SendWebhookJob::class, ['payload' => ['success' => false, 'message' => 'a/b é', 'list' => [], 'nested' => ['x' => null, 'y' => 1.5]], 'webhookUrl' => 'https://hooks.customer.net/x?token=secret', 'authorizationHeader' => 'Bearer t']],
    'Gotify' => [SendMessageToGotifyJob::class, ['message' => $card, 'url' => 'https://gotify.customer.net/base//', 'token' => 'app-token']],
    'Pushover' => [SendMessageToPushoverJob::class, ['message' => $card, 'token' => 'tok', 'user' => 'usr']],
    'Telegram' => [SendMessageToTelegramJob::class, ['text' => "Hallo é\n/ <b>", 'buttons' => $buttons, 'token' => " 12:abc\n", 'chatId' => ' -100 ', 'threadId' => '7']],
    'Ntfy' => [SendMessageToNtfyJob::class, ['message' => $card, 'ntfyUrl' => 'https://ntfy.customer.net/', 'ntfyTopic' => 'alerts', 'ntfyToken' => 'tk_1']],
];
$ok = [['match' => 'POST ', 'body' => ['id' => 'one']]];

$cases = [];
foreach ($jobs as $channel => [$job, $args]) {
    $args += isset($settings[$channel]) ? ['settings' => ['model' => class_basename($settings[$channel]), 'id' => 500]] : [];
    $reply = fn (int $status, array|string $body = ['message' => 'secret body']): array => [['match' => 'POST ', 'status' => $status, 'body' => $body]];
    $table = isset($settings[$channel]) ? (new $settings[$channel])->getTable() : null;
    $failed = fn (int $count) => fn () => DB::table($table)->where('id', 500)->update(['failure_count' => $count]);
    $sent = fn (array $result) => expect($result['outside']['http'][0])->not->toHaveKey('unmatched');

    $cases["$channel: sends the message"] = ['job' => $job, 'args' => $args, 'http' => $ok, 'outcome' => 'done', 'check' => $sent];
    $cases["$channel: tries again after a server error"] = ['job' => $job, 'args' => $args, 'http' => $reply(503), 'outcome' => 'retried', 'check' => fn (array $result) => expect($result['retry after'])->toBe(10)];
    $cases["$channel: tries again after a refused connection"] = ['job' => $job, 'args' => $args, 'http' => [['match' => 'POST ', 'error' => 'connect']], 'outcome' => 'retried'];
    $cases["$channel: ignores a rejected message"] = ['job' => $job, 'args' => $args, 'http' => $reply(422, ['message' => 'too long']), 'outcome' => $channel === 'Ntfy' ? 'retried' : 'done'];
    if ($table === null) {
        continue;
    }
    // The reply that means wrong settings.
    $wrong = match ($channel) {
        'Pushover' => $reply(400, ['token' => 'invalid', 'errors' => ['application token is invalid']]),
        'Telegram' => $reply(400, ['description' => 'Bad Request: Chat not found']),
        'Slack' => $reply(410, 'channel_is_archived'),
        default => $reply(404),
    };
    $cases["$channel: sends without settings"] = ['job' => $job, 'args' => ['settings' => null] + $args, 'http' => $wrong, 'outcome' => 'done'];
    $cases["$channel: resets the failures after a success"] = ['job' => $job, 'args' => $args, 'before' => $failed(2), 'http' => $ok, 'outcome' => 'done', 'check' => fn (array $result) => expect($result['rows'][$table]['changed'][500]['failure_count'][1])->toBe(0)];
    $cases["$channel: counts a configuration error"] = ['job' => $job, 'args' => $args, 'http' => $wrong, 'outcome' => 'done', 'check' => fn (array $result) => expect($result['rows'][$table]['changed'][500]['failure_count'][1])->toBe(1)];
    $cases["$channel: turns the channel off after three configuration errors"] = [
        'job' => $job, 'args' => $args, 'before' => $failed(2), 'http' => $wrong, 'outcome' => 'done',
        'check' => fn (array $result) => expect($result['rows'][$table]['changed'][500])->toHaveKey(strtolower($channel).'_enabled')
            ->and($result['rows']['audit_events']['added'] ?? $result['rows']['audit_events'])->not->toBeEmpty()
            ->and(json_encode($result['queued']))->toContain('were disabled after 3'),
    ];
    $cases["$channel: counts for a channel that is off"] = ['job' => $job, 'args' => $args, 'before' => fn () => DB::table($table)->where('id', 500)->update(['failure_count' => 6, strtolower($channel).'_enabled' => false]), 'http' => $wrong, 'outcome' => 'done'];
}
foreach (['Discord' => 'webhookUrl', 'Slack' => 'webhookUrl', 'Webhook' => 'webhookUrl', 'Gotify' => 'url', 'Ntfy' => 'ntfyUrl'] as $channel => $argument) {
    foreach (['http://127.0.0.1:8000/x', 'http://169.254.169.254/latest', 'ftp://files.customer.net/x', 'http://missing.invalid/x', 'not a url'] as $url) {
        $cases["$channel: does not send to $url"] = ['job' => $jobs[$channel][0], 'args' => [$argument => $url] + $jobs[$channel][1], 'http' => $ok, 'outcome' => 'done', 'check' => fn (array $result) => expect($result['outside']['http'])->toBe([])];
    }
}

$resend = function (): void {
    putenv('RESEND_BASE_URL=http://api.resend.com');
    InstanceSettings::find(0)->update(['resend_enabled' => true, 'resend_api_key' => 're_1', 'resend_from_address' => 'coolify@instance.net', 'resend_from_name' => 'My "Coolify"', 'fqdn' => 'https://coolify.instance.net']);
    DB::table('discord_notification_settings')->where('id', 500)->update(['failure_count' => 2]);
};

return [
    'seed' => function () use ($settings) {
        InstanceSettings::forceCreate(['id' => 0, 'public_ipv4' => '203.0.113.9']);
        Team::factory()->create(['id' => 0])->webhookNotificationSettings->update(['webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/root']);
        $team = Team::factory()->create(['id' => 30]);
        $team->slackNotificationSettings->update(['slack_enabled' => true, 'slack_webhook_url' => 'https://hooks.slack.com/services/a']);
        $team->webhookNotificationSettings->update(['webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/team']);
        foreach (['owner', 'admin', 'member'] as $role) {
            $team->members()->attach(User::factory()->create(['email' => "$role@team.net"]), ['role' => $role]);
        }
        foreach ($settings as $channel => $class) {
            $enabled = strtolower($channel).'_enabled';
            DB::table((new $class)->getTable())->where('team_id', 30)->update(['id' => 500, $enabled => true]);
        }
    },

    // These jobs must change nothing.
    'idle' => array_values(preg_grep('/: does not send to /', array_keys($cases))),
    'cases' => $cases + [
        'Slack: sends to Mattermost' => ['job' => SendMessageToSlackJob::class, 'args' => ['webhookUrl' => 'https://chat.customer.net/hooks/1'] + $jobs['Slack'][1], 'http' => $ok, 'outcome' => 'done'],
        'Ntfy: signs in with a password' => ['job' => SendMessageToNtfyJob::class, 'args' => ['ntfyToken' => null, 'ntfyUsername' => 'me', 'ntfyPassword' => 'pässword'] + $jobs['Ntfy'][1], 'http' => $ok, 'outcome' => 'done'],
        'Ntfy: shortens a long message' => ['job' => SendMessageToNtfyJob::class, 'args' => ['message' => ['message' => str_repeat('é€', 1500), 'customPriority' => 1, 'buttons' => [], 'title' => 't', 'level' => 'info'], 'ntfyToken' => null] + $jobs['Ntfy'][1], 'http' => $ok, 'outcome' => 'done'],
        'Telegram: sends links when a button is refused' => [
            'job' => SendMessageToTelegramJob::class, 'args' => $jobs['Telegram'][1], 'outcome' => 'done',
            'http' => [['match' => 'reply_markup', 'status' => 400, 'body' => ['description' => 'Bad Request: inline keyboard button URL is invalid']], ['match' => 'POST ', 'body' => ['ok' => true]]],
            'check' => fn (array $result) => expect($result['outside']['http'])->toHaveCount(2),
        ],
        'Telegram: sends without buttons and thread' => ['job' => SendMessageToTelegramJob::class, 'args' => ['text' => 'x', 'buttons' => [], 'token' => 't', 'chatId' => '1'], 'http' => $ok, 'outcome' => 'done'],
        'emails the admins through Resend when a channel is turned off' => [
            'job' => SendMessageToDiscordJob::class, 'args' => $jobs['Discord'][1] + ['settings' => ['model' => 'DiscordNotificationSettings', 'id' => 500]], 'before' => $resend, 'env' => ['RESEND_BASE_URL' => 'http://api.resend.com'], 'outcome' => 'done',
            'http' => [['match' => 'discord.com', 'status' => 401], ...$ok],
            'check' => fn (array $result) => expect($result['outside']['http'])->toHaveCount(3)->and(json_encode($result['outside']['http'][1]))->toContain('owner@team.net', 'My \\\\\"Coolify'),
        ],
        'keeps the job when Resend refuses the email about a channel' => [
            'job' => SendMessageToDiscordJob::class, 'args' => $jobs['Discord'][1] + ['settings' => ['model' => 'DiscordNotificationSettings', 'id' => 500]], 'before' => $resend, 'env' => ['RESEND_BASE_URL' => 'http://api.resend.com'], 'outcome' => 'done',
            'http' => [['match' => 'discord.com', 'status' => 401], ['match' => 'resend', 'status' => 401, 'body' => ['statusCode' => 401, 'name' => 'validation_error', 'message' => 'API key is invalid']]],
            'check' => fn (array $result) => expect($result['outside']['http'])->toHaveCount(2),
        ],
        'tells only the team when the instance has no root team notifications' => [
            'job' => SendWebhookJob::class, 'args' => $jobs['Webhook'][1] + ['settings' => ['model' => 'WebhookNotificationSettings', 'id' => 500]], 'http' => [['match' => 'POST ', 'status' => 410]], 'outcome' => 'done',
            'before' => fn () => [DB::table('webhook_notification_settings')->where('id', 500)->update(['failure_count' => 2]), DB::table('webhook_notification_settings')->where('team_id', 0)->update(['webhook_enabled' => false])],
        ],
    ],
];
