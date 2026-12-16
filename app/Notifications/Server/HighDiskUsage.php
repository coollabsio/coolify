<?php

namespace App\Notifications\Server;

use App\Contracts\ThrottledNotification;
use App\Models\Server;
use App\Notifications\CustomEmailNotification;
use App\Notifications\Dto\DiscordMessage;
use App\Notifications\Dto\GotifyMessage;
use App\Notifications\Dto\NtfyMessage;
use App\Notifications\Dto\PushoverMessage;
use App\Notifications\Dto\SlackMessage;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Notifications\Messages\MailMessage;

class HighDiskUsage extends CustomEmailNotification implements ThrottledNotification
{
    /**
     * Percentage points below the threshold that disk usage must reach before a new spike alerts
     * again, so usage that moves around the threshold does not send an alert on every change.
     */
    public const RECOVERY_MARGIN = 5;

    public static function hasRecovered(int|float $diskUsage, int|float $threshold): bool
    {
        return $diskUsage <= $threshold - self::RECOVERY_MARGIN;
    }

    public function __construct(public Server $server, public int $disk_usage, public int $server_disk_usage_notification_threshold)
    {
        $this->onQueue('high');
    }

    public function mailResource(object $notifiable): ?Model
    {
        return $this->server;
    }

    public function via(object $notifiable): array
    {
        return $notifiable->getEnabledChannels('server_disk_usage');
    }

    public function throttleSubject(): ?Model
    {
        return $this->server;
    }

    public function throttleIntervalMinutes(): int
    {
        return max(1, (int) data_get($this->server, 'settings.server_disk_usage_notification_interval_hours', 24)) * 60;
    }

    public function toMail(): MailMessage
    {
        $mail = new MailMessage;
        $mail->subject("Coolify: Server ({$this->server->name}) high disk usage detected!");
        $mail->view('emails.high-disk-usage', [
            'name' => $this->server->name,
            'disk_usage' => $this->disk_usage,
            'threshold' => $this->server_disk_usage_notification_threshold,
        ]);

        return $mail;
    }

    public function toDiscord(): DiscordMessage
    {
        $message = new DiscordMessage(
            title: ':cross_mark: High disk usage detected',
            description: "Server '{$this->server->name}' high disk usage detected!",
            color: DiscordMessage::errorColor(),
            isCritical: true,
        );

        $message->addField('Disk usage', "{$this->disk_usage}%", true);
        $message->addField('Threshold', "{$this->server_disk_usage_notification_threshold}%", true);
        $message->addField('What to do?', '[Link](https://coolify.io/docs/knowledge-base/server/automated-cleanup)', true);
        $message->addField('Change Settings', '[Threshold]('.base_url().'/server/'.$this->server->uuid.'#advanced) | [Notification]('.base_url().'/notifications/discord)');

        return $message;
    }

    public function toTelegram(): array
    {
        return [
            'message' => "Coolify: Server '{$this->server->name}' high disk usage detected!\nDisk usage: {$this->disk_usage}%. Threshold: {$this->server_disk_usage_notification_threshold}%.\nPlease cleanup your disk to prevent data-loss.\nHere are some tips: https://coolify.io/docs/knowledge-base/server/automated-cleanup.",
        ];
    }

    public function toPushover(): PushoverMessage
    {
        return new PushoverMessage(
            title: 'High disk usage detected',
            level: 'warning',
            message: "Server '{$this->server->name}' high disk usage detected!<br/><br/><b>Disk usage:</b> {$this->disk_usage}%.<br/><b>Threshold:</b> {$this->server_disk_usage_notification_threshold}%.<br/>Please cleanup your disk to prevent data-loss.",
            buttons: [
                'Change settings' => base_url().'/server/'.$this->server->uuid.'#advanced',
                'Tips for cleanup' => 'https://coolify.io/docs/knowledge-base/server/automated-cleanup',
            ],
        );
    }

    public function toNtfy(): NtfyMessage
    {
        return new NtfyMessage(
            title: 'High disk usage detected',
            level: 'warning',
            message: "Server '{$this->server->name}' high disk usage detected!\n\nDisk usage: {$this->disk_usage}%.\nThreshold: {$this->server_disk_usage_notification_threshold}%.\nPlease cleanup your disk to prevent data-loss.",
            buttons: [
                [
                    'text' => 'Change settings',
                    'url' => base_url().'/server/'.$this->server->uuid.'#advanced',
                ],
                [
                    'text' => 'Tips for cleanup',
                    'url' => 'https://coolify.io/docs/knowledge-base/server/automated-cleanup',
                ],
            ],
        );
    }

    public function toGotify(): GotifyMessage
    {
        return new GotifyMessage(
            title: 'High disk usage detected',
            level: 'warning',
            message: "Server '{$this->server->name}' high disk usage detected!\n\nDisk usage: {$this->disk_usage}%.\nThreshold: {$this->server_disk_usage_notification_threshold}%.\nPlease cleanup your disk to prevent data-loss.",
            buttons: [
                [
                    'text' => 'Change settings',
                    'url' => base_url().'/server/'.$this->server->uuid.'#advanced',
                ],
                [
                    'text' => 'Tips for cleanup',
                    'url' => 'https://coolify.io/docs/knowledge-base/server/automated-cleanup',
                ],
            ],
        );
    }

    public function toSlack(): SlackMessage
    {
        $description = "Server '{$this->server->name}' high disk usage detected!\n";
        $description .= "Disk usage: {$this->disk_usage}%\n";
        $description .= "Threshold: {$this->server_disk_usage_notification_threshold}%\n\n";
        $description .= "Please cleanup your disk to prevent data-loss.\n";
        $description .= "Tips for cleanup: https://coolify.io/docs/knowledge-base/server/automated-cleanup\n";
        $description .= "Change settings:\n";
        $description .= '- Threshold: '.base_url().'/server/'.$this->server->uuid."#advanced\n";
        $description .= '- Notifications: '.base_url().'/notifications/slack';

        return new SlackMessage(
            title: 'High disk usage detected',
            description: $description,
            color: SlackMessage::errorColor()
        );
    }

    public function toWebhook(): array
    {
        return [
            'success' => false,
            'message' => 'High disk usage detected',
            'event' => 'high_disk_usage',
            'server_name' => $this->server->name,
            'server_uuid' => $this->server->uuid,
            'disk_usage' => $this->disk_usage,
            'threshold' => $this->server_disk_usage_notification_threshold,
            'url' => base_url().'/server/'.$this->server->uuid,
        ];
    }
}
