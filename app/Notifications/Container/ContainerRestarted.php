<?php

namespace App\Notifications\Container;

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

class ContainerRestarted extends CustomEmailNotification implements ThrottledNotification
{
    /**
     * When $restartedResource is set, a restart loop of that resource sends at most one notification per hour.
     */
    public function __construct(public string $name, public Server $server, public ?string $url = null, public ?Model $restartedResource = null)
    {
        $this->onQueue('high');
    }

    public function mailResource(object $notifiable): ?Model
    {
        return $this->restartedResource ?? $this->server;
    }

    public function via(object $notifiable): array
    {
        return $notifiable->getEnabledChannels('status_change');
    }

    public function throttleSubject(): ?Model
    {
        return $this->restartedResource;
    }

    public function throttleIntervalMinutes(): int
    {
        return 60;
    }

    public function toMail(): MailMessage
    {
        $mail = new MailMessage;
        $mail->subject("Coolify: A resource ({$this->name}) has been restarted automatically on {$this->server->name}");
        $mail->view('emails.container-restarted', [
            'containerName' => $this->name,
            'serverName' => $this->server->name,
            'url' => $this->url,
        ]);

        return $mail;
    }

    public function toDiscord(): DiscordMessage
    {
        $message = new DiscordMessage(
            title: ':warning: Resource restarted',
            description: "{$this->name} has been restarted automatically on {$this->server->name}.",
            color: DiscordMessage::infoColor(),
        );

        if ($this->url) {
            $message->addField('Resource', '[Link]('.$this->url.')');
        }

        return $message;
    }

    public function toTelegram(): array
    {
        $message = "Coolify: A resource ({$this->name}) has been restarted automatically on {$this->server->name}";
        $payload = [
            'message' => $message,
        ];
        if ($this->url) {
            $payload['buttons'] = [
                [
                    [
                        'text' => 'Check Proxy in Coolify',
                        'url' => $this->url,
                    ],
                ],
            ];
        }

        return $payload;
    }

    public function toPushover(): PushoverMessage
    {
        $buttons = [];
        if ($this->url) {
            $buttons[] = [
                'text' => 'Check Proxy in Coolify',
                'url' => $this->url,
            ];
        }

        return new PushoverMessage(
            title: 'Resource restarted',
            level: 'warning',
            message: "A resource ({$this->name}) has been restarted automatically on {$this->server->name}",
            buttons: $buttons,
        );
    }

    public function toNtfy(): NtfyMessage
    {
        $buttons = [];
        if ($this->url) {
            $buttons[] = [
                'text' => 'Check Resource in Coolify',
                'url' => $this->url,
            ];
        }

        return new NtfyMessage(
            title: 'Resource restarted',
            message: "A resource ({$this->name}) has been restarted automatically on {$this->server->name}",
            buttons: $buttons,
            level: 'warning',
        );
    }

    public function toGotify(): GotifyMessage
    {
        $buttons = [];
        if ($this->url) {
            $buttons[] = [
                'text' => 'Check Resource in Coolify',
                'url' => $this->url,
            ];
        }

        return new GotifyMessage(
            title: 'Resource restarted',
            message: "A resource ({$this->name}) has been restarted automatically on {$this->server->name}",
            buttons: $buttons,
            level: 'warning',
        );
    }

    public function toSlack(): SlackMessage
    {
        $title = 'Resource restarted';
        $description = "A resource ({$this->name}) has been restarted automatically on {$this->server->name}";

        if ($this->url) {
            $description .= "\n*Resource URL:* {$this->url}";
        }

        return new SlackMessage(
            title: $title,
            description: $description,
            color: SlackMessage::warningColor()
        );
    }

    public function toWebhook(): array
    {
        $data = [
            'success' => true,
            'message' => 'Resource restarted automatically',
            'event' => 'container_restarted',
            'container_name' => $this->name,
            'server_name' => $this->server->name,
            'server_uuid' => $this->server->uuid,
        ];

        if ($this->url) {
            $data['url'] = $this->url;
        }

        return $data;
    }
}
