<?php

use App\Models\DiscordNotificationSettings;
use App\Models\EmailNotificationSettings;
use App\Models\GotifyNotificationSettings;
use App\Models\InstanceSettings;
use App\Models\NtfyNotificationSettings;
use App\Models\PushoverNotificationSettings;
use App\Models\SlackNotificationSettings;
use App\Models\TelegramNotificationSettings;
use App\Models\WebhookNotificationSettings;
use Tests\Support\LaravelGoWrites\Support\Calls;

const TEAM_NOTIFICATION_CHANNELS = [
    'email' => EmailNotificationSettings::class, 'discord' => DiscordNotificationSettings::class,
    'slack' => SlackNotificationSettings::class, 'telegram' => TelegramNotificationSettings::class,
    'pushover' => PushoverNotificationSettings::class, 'ntfy' => NtfyNotificationSettings::class,
    'gotify' => GotifyNotificationSettings::class, 'webhook' => WebhookNotificationSettings::class,
];

return [
    'fixtures' => function (object $f): void {
        $f->instanceAdmin->teams()->attach($f->team, ['role' => 'admin']);
        $f->tokens['instanceInStore'] = $f->instanceAdmin->createToken('instanceInStore', ['root'], teamId: $f->team->id)->plainTextToken;
        // Fields that the API does not list: an ordinary change resets the count and keeps the servers.
        $f->team->discordNotificationSettings->forceFill(['failure_count' => 2])->saveQuietly();
        $f->team->emailNotificationSettings->forceFill(['failure_count' => 2, 'smtp_servers' => [['id' => '1', 'name' => 'Old']]])->saveQuietly();
    },
    'run' => function (object $f, Calls $call): void {
        $value = fn (string $field): mixed => match (true) {
            str_ends_with($field, '_url') => 'https://hooks.example.com/a?b=c',
            str_ends_with($field, '_address') => 'someone@example.com',
            str_ends_with($field, '_thread_id') => '42',
            str_starts_with($field, 'ntfy_priority') => 4,
            $field === 'ntfy_auth_method' => 'basic',
            $field === 'ntfy_topic' => 'my-topic_1',
            $field === 'smtp_port' => 587,
            $field === 'smtp_timeout' => '30',
            $field === 'smtp_encryption' => 'tls',
            $field === 'smtp_host', $field === 'smtp_ehlo_domain' => 'mail.example.com',
            preg_match('/(_enabled|_notifications|_settings)$/', $field) === 1 => true,
            default => " text <b>\"ü\"</b> of $field ",
        };
        foreach (TEAM_NOTIFICATION_CHANNELS as $channel => $model) {
            $path = "/api/v1/notifications/$channel";
            $fields = array_values(array_diff((new $model)->getFillable(), ['team_id']));
            $full = array_combine($fields, array_map($value, $fields));
            $event = "status_change_{$channel}_notifications";

            foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403] as $role => $status) {
                $call('PATCH', $path, [$event => true], $status, $role);
            }
            foreach ([null, [], '[]', '{', '0'] as $body) {
                $call('PATCH', $path, $body, 400);
            }
            $call('PATCH', $path, [1, 2], 422);
            $call('PATCH', $path, '"text"', 422);
            $call('PATCH', $path, ['team_id' => 0, 'failure_count' => 9, 'x' => ['y' => 1], $event => false], 422);
            $call('PATCH', $path, array_fill_keys($fields, null), 422);
            $call('PATCH', $path, array_fill_keys(array_diff($fields, ['smtp_ehlo_domain']), ['a' => 1]) + ['id' => 1], 422);
            $call('PATCH', $path, array_fill_keys($fields, 7), 422);
            $call('PATCH', $path, array_fill_keys($fields, str_repeat('ü', 1001)), 422);

            $call('PATCH', $path, $full);
            $call('PATCH', $path, $full);
            $call('PATCH', $path, array_reverse($full), 200, 'write');
            $call('PATCH', "$path?$event=1&unknown=2", [$event => false], 200, 'write');
            $call('PATCH', $path, [$event => 'true'], 422);
            $call('PATCH', $path, [$event => '1'], 200, 'foreign');

            // A team without a row gets one, also when the change is then refused.
            $model::query()->where('team_id', $f->team->id)->delete();
            $call('PATCH', $path, [$event => true], 403, 'member');
            $model::query()->where('team_id', $f->team->id)->delete();
            $call('PATCH', $path, $full);
        }

        // Stored credentials do not follow a new server URL.
        foreach (['ntfy' => 'ntfy_token', 'gotify' => 'gotify_token'] as $channel => $token) {
            $path = "/api/v1/notifications/$channel";
            $call('PATCH', $path, ["{$channel}_url" => 'https://one.example.com']);
            $call('PATCH', $path, [$token => 'new']);
            $call('PATCH', $path, ["{$channel}_url" => 'https://one.example.com']);
            $call('PATCH', $path, ["{$channel}_url" => 'https://two.example.com', $token => 'newer']);
            $call('PATCH', $path, ["{$channel}_url" => null]);
            $call('PATCH', $path, [$token => "a\nb"], 422);
        }
        $call('PATCH', '/api/v1/notifications/webhook', ['webhook_authorization_header' => "Bearer a\r\nX: y"], 422);
        $call('PATCH', '/api/v1/notifications/ntfy', ['ntfy_topic' => 'a b', 'ntfy_auth_method' => 'oauth', 'ntfy_priority_info_events' => 6], 422);

        // Targets inside the network
        $urls = ['http://localhost/x', 'http://127.0.0.1', 'http://10.1.2.3/', 'http://169.254.169.254/latest', 'http://[::1]/', 'ftp://example.com/', 'https://a.local', 'https://no.such.invalid', 'https://example.com./', 'https://{a}.com', 'nothing'];
        $hosts = ['localhost', '127.0.0.1', '10.1.2.3', '169.254.169.254', '[::1]', 'fe80::1', 'a.local', 'no.such.invalid', 'mail.example.com.', 'a b', '100.100.100.200', ' MAIL.example.com '];
        $check = function (string $role) use ($call, $urls, $hosts): void {
            foreach ($urls as $url) {
                $call('PATCH', '/api/v1/notifications/slack', ['slack_webhook_url' => $url], 422, $role);
            }
            foreach ($hosts as $host) {
                $allowed = in_array($host, ['10.1.2.3', 'a.local', 'mail.example.com.', ' MAIL.example.com '], true);
                $call('PATCH', '/api/v1/notifications/email', ['smtp_host' => $host], $allowed ? 200 : 422, $role);
            }
        };
        $check('root');
        $check('instanceInStore');
        InstanceSettings::query()->find(0)->update(['webhook_allowed_internal_hosts' => ['10.0.0.0/8', 'localhost'], 'webhook_allow_localhost' => true]);
        $call('PATCH', '/api/v1/notifications/slack', ['slack_webhook_url' => 'http://10.1.2.3/']);
        $call('PATCH', '/api/v1/notifications/slack', ['slack_webhook_url' => 'http://localhost/x']);
        $call('PATCH', '/api/v1/notifications/email', ['smtp_host' => 'localhost']);
    },
];
