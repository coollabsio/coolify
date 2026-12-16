<?php

namespace App\Notifications\VolumeBackup;

use App\Contracts\ThrottledNotification;
use App\Models\NotificationThrottle;
use App\Models\ScheduledVolumeBackup;
use App\Notifications\CustomEmailNotification;
use App\Notifications\Dto\DiscordMessage;
use App\Notifications\Dto\GotifyMessage;
use App\Notifications\Dto\NtfyMessage;
use App\Notifications\Dto\PushoverMessage;
use App\Notifications\Dto\SlackMessage;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Notifications\Messages\MailMessage;

/**
 * With a warning, it goes to the failure channels: then it is sent at most once a day until a run has no warning again.
 * A failed upload is a warning too: the local archive is a usable backup, but the remote copy is missing.
 */
class BackupSuccess extends CustomEmailNotification implements ThrottledNotification
{
    public string $resourceName;

    public string $target;

    public string $frequency;

    public ?string $url = null;

    public function __construct(public ScheduledVolumeBackup $backup, public ?string $warning = null, public bool $uploadFailed = false)
    {
        $this->onQueue('high');
        $resource = $backup->targetResource();
        $this->resourceName = $resource?->name ?? 'Unknown resource';
        $this->target = $backup->targetType().' '.$backup->targetName();
        $this->frequency = $backup->frequency;

        $this->url = $backup->resourceUrl();
    }

    public function throttleSubject(): ?Model
    {
        return $this->warning ? $this->backup : null;
    }

    public function throttleIntervalMinutes(): int
    {
        return NotificationThrottle::FAILURE_REMINDER_INTERVAL_MINUTES;
    }

    public function mailResource(object $notifiable): ?Model
    {
        return $this->backup->targetResource();
    }

    public function mailAbility(): string
    {
        return $this->warning ? 'viewSensitive' : 'view';
    }

    public function via(object $notifiable): array
    {
        return $notifiable->getEnabledChannels($this->warning ? 'backup_failure' : 'backup_success');
    }

    /**
     * @return 'error'|'warning'|'success'
     */
    private function level(): string
    {
        return match (true) {
            $this->uploadFailed => 'error',
            filled($this->warning) => 'warning',
            default => 'success',
        };
    }

    public function title(): string
    {
        return match ($this->level()) {
            'error' => 'Storage backup upload failed',
            'warning' => 'Storage backup succeeded with a warning',
            'success' => 'Storage backup successful',
        };
    }

    public function summary(bool $withWarning = true): string
    {
        $warning = $withWarning ? $this->warning : null;
        if ($this->uploadFailed) {
            return rtrim("Storage backup of {$this->target} ({$this->resourceName}) was created on the server, but the upload to the backup storage failed. The local archive is kept. {$warning}");
        }

        $summary = "Storage backup of {$this->target} ({$this->resourceName}) was successful.";

        return $warning ? $summary." Warning: {$warning}" : $summary;
    }

    public function toMail(): MailMessage
    {
        return $this->mail(withWarning: true);
    }

    public function toMailWithoutOutput(object $notifiable): MailMessage
    {
        return $this->mail(withWarning: false);
    }

    private function mail(bool $withWarning): MailMessage
    {
        $mail = new MailMessage;
        $mail->subject(match ($this->level()) {
            'error' => "Coolify: Storage backup upload failed for {$this->resourceName}",
            'warning' => "Coolify: Storage backup succeeded with a warning for {$this->resourceName}",
            'success' => "Coolify: Storage backup successfully done for {$this->resourceName}",
        });
        $mail->view('emails.volume-backup-result', [
            'summary' => $this->summary($withWarning),
            'frequency' => $this->frequency,
            'url' => $this->url,
        ]);

        return $mail;
    }

    public function toDiscord(): DiscordMessage
    {
        $message = new DiscordMessage(
            title: match ($this->level()) {
                'error' => ':cross_mark: ',
                'warning' => ':warning: ',
                'success' => ':white_check_mark: ',
            }.$this->title(),
            description: $this->summary(),
            color: match ($this->level()) {
                'error' => DiscordMessage::errorColor(),
                'warning' => DiscordMessage::warningColor(),
                'success' => DiscordMessage::successColor(),
            },
        );

        $message->addField('Frequency', $this->frequency, true);
        if ($this->url) {
            $message->addField('Resource', '[Link]('.$this->url.')');
        }

        return $message;
    }

    public function toTelegram(): array
    {
        $data = ['message' => "Coolify: {$this->summary()}\n\nFrequency: {$this->frequency}"];

        if ($this->url) {
            $data['buttons'] = [['text' => 'Open resource in Coolify', 'url' => $this->url]];
        }

        return $data;
    }

    public function toPushover(): PushoverMessage
    {
        return new PushoverMessage(
            title: $this->title(),
            level: $this->level(),
            message: "{$this->summary()}<br/><br/><b>Frequency:</b> {$this->frequency}.",
            buttons: $this->url ? [['text' => 'Open resource in Coolify', 'url' => $this->url]] : [],
        );
    }

    public function toNtfy(): NtfyMessage
    {
        return new NtfyMessage(
            title: $this->warning ? 'Storage backup succeeded with a warning' : 'Storage backup successful',
            level: $this->warning ? 'warning' : 'success',
            message: "{$this->summary()}\n\nFrequency: {$this->frequency}.",
            buttons: $this->url ? [['text' => 'Open resource in Coolify', 'url' => $this->url]] : [],
        );
    }

    public function toGotify(): GotifyMessage
    {
        return new GotifyMessage(
            title: $this->warning ? 'Storage backup succeeded with a warning' : 'Storage backup successful',
            level: $this->warning ? 'warning' : 'success',
            message: "{$this->summary()}\n\nFrequency: {$this->frequency}.",
            buttons: $this->url ? [['text' => 'Open resource in Coolify', 'url' => $this->url]] : [],
        );
    }

    public function toSlack(): SlackMessage
    {
        return new SlackMessage(
            title: $this->title(),
            description: $this->summary()."\n\n*Frequency:* {$this->frequency}".($this->url ? "\n\n<{$this->url}|Open resource in Coolify>" : ''),
            color: match ($this->level()) {
                'error' => SlackMessage::errorColor(),
                'warning' => SlackMessage::warningColor(),
                'success' => SlackMessage::successColor(),
            },
        );
    }

    public function toWebhook(): array
    {
        return [
            'success' => true,
            'message' => $this->title(),
            'event' => 'volume_backup_success',
            'resource_name' => $this->resourceName,
            'storage' => $this->target,
            'frequency' => $this->frequency,
            'warning' => $this->warning,
            'upload_failed' => $this->uploadFailed,
            'url' => $this->url,
        ];
    }
}
