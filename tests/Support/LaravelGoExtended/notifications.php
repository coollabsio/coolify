<?php

use App\Models\InstanceSettings;
use Illuminate\Support\Facades\DB;

return static function (object $f, Closure $get): void {
    $settings = $f->team->emailNotificationSettings;
    $settings->smtp_servers = [['id' => 'secondary', 'name' => 'Backup', 'smtp_port' => 587]];
    $settings->smtp_server_name = 'Primary';
    $settings->save();

    $fields = [
        'email' => ['smtp_from_address' => 'sender@example.test'],
        'discord' => ['discord_webhook_url' => 'https://discord.example.test/events'],
        'slack' => ['slack_webhook_url' => 'https://slack.example.test/events'],
        'telegram' => ['telegram_chat_id' => '123', 'telegram_notifications_backup_failure_thread_id' => '456'],
        'pushover' => ['pushover_user_key' => 'example-user'],
        'ntfy' => ['ntfy_topic' => 'example-topic'],
        'gotify' => ['gotify_url' => 'https://gotify.example.test/'],
        'webhook' => ['webhook_url' => 'https://webhook.example.test/'],
    ];
    foreach ($fields as $channel => $data) {
        $f->team->{$channel.'NotificationSettings'}->update($data);
        $path = '/api/v1/notifications/'.$channel;
        $public = $get($path, 200)->assertJsonPath('team_id', $f->team->id);
        $sensitive = $get($path, 200, 'sensitive');
        foreach ($data as $field => $value) {
            $public->assertJsonMissingPath($field);
            $sensitive->assertJsonPath($field, $value);
        }
    }

    $path = '/api/v1/notifications/email';
    $get($path, 401, 'anonymous');
    $get($path, 403, 'deploy');
    $get($path, 403, 'project');
    $get($path, 200, 'foreign')->assertJsonPath('team_id', $f->other->team->id);
    $get($path, 200, 'member')->assertJsonMissingPath('smtp_servers')->assertJsonMissingPath('smtp_from_address');
    $get($path, 200, 'root')->assertJsonPath('smtp_servers.0.name', 'Backup');

    // PHP stores missing defaults on the first read. Remove the new row again and give back its id,
    // so that Go starts from the same state.
    $effects = [
        'COOLIFY_API_EFFECTS' => 'true',
        'COOLIFY_CACHE_URL' => getenv('LARAVEL_GO_CACHE_URL'),
        'REDIS_PREFIX' => 'laravel_go_reads_',
        'CACHE_PREFIX' => 'cache_',
    ];
    foreach (array_keys($fields) as $channel) {
        $settings = $f->team->fresh()->{$channel.'NotificationSettings'};
        $settings->delete();
        $undo = true;
        $settings::created(function ($created) use (&$undo): void {
            if ($undo) {
                $created->newQuery()->whereKey($created->id)->delete();
                DB::statement("SELECT setval(pg_get_serial_sequence('{$created->getTable()}','id'), {$created->id}, false)");
            }
        });
        $path = '/api/v1/notifications/'.$channel;
        $get($path, 200, 'sensitive', $effects)->assertJsonPath('team_id', $f->team->id)->assertJsonCount(2);
        $undo = false;
        // Go stored the row, so both now read all defaults from it.
        $get($path, 200)->assertJsonPath("backup_failure_{$channel}_notifications", true);
    }

    $path = '/api/v1/settings/email';
    $get($path, 403, 'root');
    $instance = InstanceSettings::findOrFail(0);
    $original = $instance->notification_from_name;
    try {
        $instance->update(['notification_from_name' => 'Instance sender']);
        $get($path, 200, 'instance')->assertJsonMissingPath('notification_from_name');
        $get($path, 200, 'instanceSensitive')
            ->assertJsonPath('notification_from_name', 'Instance sender')
            ->assertJsonMissingPath('smtp_servers');
    } finally {
        $instance->update(['notification_from_name' => $original]);
    }
};
