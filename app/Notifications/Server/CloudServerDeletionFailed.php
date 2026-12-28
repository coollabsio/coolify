<?php

namespace App\Notifications\Server;

use App\Notifications\CustomEmailNotification;
use App\Notifications\Dto\DiscordMessage;
use App\Notifications\Dto\GotifyMessage;
use App\Notifications\Dto\NtfyMessage;
use App\Notifications\Dto\PushoverMessage;
use App\Notifications\Dto\SlackMessage;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Notifications\Messages\MailMessage;

/**
 * A cloud provider other than Hetzner, which has its own notification, did not delete a server.
 */
class CloudServerDeletionFailed extends CustomEmailNotification
{
    private const ADVICE = 'The server is no longer in Coolify, but can still exist and cost money. Please check your account at the provider and delete the server there if needed.';

    public function __construct(public string $provider, public string $cloudServerId, public int $teamId, public string $errorMessage)
    {
        $this->onQueue('high');
    }

    /**
     * The email names records of the whole team, so it goes to the members with access to the whole team.
     */
    public function mailResource(object $notifiable): ?Model
    {
        return $notifiable;
    }

    public function via(object $notifiable): array
    {
        // The event of HetznerDeletionFailed. It always goes to all enabled channels.
        return $notifiable->getEnabledChannels('hetzner_deletion_failure');
    }

    private function title(): string
    {
        return "{$this->provider} Server Deletion Failed";
    }

    private function summary(): string
    {
        return "Failed to delete server {$this->cloudServerId} at {$this->provider}.";
    }

    private function text(): string
    {
        return "{$this->summary()}\n\nError: {$this->errorMessage}\n\n".self::ADVICE;
    }

    public function toMail(): MailMessage
    {
        $mail = new MailMessage;
        $mail->subject("Coolify: [ACTION REQUIRED] Failed to delete server {$this->cloudServerId} at {$this->provider}");
        $mail->view('emails.cloud-server-deletion-failed', [
            'summary' => $this->summary(),
            'errorMessage' => $this->errorMessage,
            'advice' => self::ADVICE,
        ]);

        return $mail;
    }

    public function toDiscord(): DiscordMessage
    {
        return new DiscordMessage(
            title: ":cross_mark: Coolify: [ACTION REQUIRED] {$this->title()}",
            description: "{$this->summary()}\n\n**Error:** {$this->errorMessage}\n\n".self::ADVICE,
            color: DiscordMessage::errorColor(),
        );
    }

    public function toTelegram(): array
    {
        return ['message' => "Coolify: [ACTION REQUIRED] {$this->text()}"];
    }

    public function toPushover(): PushoverMessage
    {
        return new PushoverMessage(title: $this->title(), level: 'error', message: "[ACTION REQUIRED] {$this->text()}");
    }

    public function toNtfy(): NtfyMessage
    {
        return new NtfyMessage(title: $this->title(), level: 'error', message: "[ACTION REQUIRED] {$this->text()}");
    }

    public function toGotify(): GotifyMessage
    {
        return new GotifyMessage(title: $this->title(), level: 'error', message: "[ACTION REQUIRED] {$this->text()}");
    }

    public function toSlack(): SlackMessage
    {
        return new SlackMessage(
            title: "Coolify: [ACTION REQUIRED] {$this->title()}",
            description: $this->text(),
            color: SlackMessage::errorColor()
        );
    }

    public function toWebhook(): array
    {
        return [
            'success' => false,
            'message' => "[ACTION REQUIRED] {$this->summary()} ".self::ADVICE,
            'event' => 'cloud_server_deletion_failed',
            'provider' => $this->provider,
            'cloud_server_id' => $this->cloudServerId,
            'error' => $this->errorMessage,
            'url' => base_url().'/servers',
        ];
    }
}
