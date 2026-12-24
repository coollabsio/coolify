<?php

namespace App\Notifications\Node;

use App\Models\Node;
use App\Notifications\CustomEmailNotification;
use App\Notifications\Dto\DiscordMessage;
use App\Notifications\Dto\GotifyMessage;
use App\Notifications\Dto\NtfyMessage;
use App\Notifications\Dto\PushoverMessage;
use App\Notifications\Dto\SlackMessage;
use Illuminate\Notifications\Messages\MailMessage;

/**
 * The result of an automatic failover of an offline cluster server (decision 0039), or the notice
 * that Coolify paused it because other servers still reach the server. Uses the channels of the
 * `server_unreachable` event.
 */
class Failover extends CustomEmailNotification
{
    /**
     * @param  list<array{name: string, target: string}>  $moved
     * @param  list<array{name: string, reason: string}>  $needsYou
     */
    public function __construct(public Node $node, public bool $paused, public array $moved = [], public array $needsYou = [])
    {
        $this->onQueue('high');
    }

    public static function paused(Node $node): self
    {
        return new self($node, true);
    }

    /**
     * @param  list<array{name: string, target: string}>  $moved
     * @param  list<array{name: string, reason: string}>  $needsYou
     */
    public static function finished(Node $node, array $moved, array $needsYou): self
    {
        return new self($node, false, $moved, $needsYou);
    }

    public function via(object $notifiable): array
    {
        return $notifiable->getEnabledChannels('server_unreachable');
    }

    public function toMail(): MailMessage
    {
        $mail = new MailMessage;
        $mail->subject("Coolify: {$this->title()} ({$this->node->name})");
        $mail->view('emails.node-health-changed', [
            'description' => $this->description(),
            'url' => $this->url(),
        ]);

        return $mail;
    }

    public function toDiscord(): DiscordMessage
    {
        $message = new DiscordMessage(
            title: ($this->isSuccess() ? ':white_check_mark: ' : ':warning: ').$this->title(),
            description: $this->description(),
            color: $this->isSuccess() ? DiscordMessage::successColor() : DiscordMessage::errorColor(),
        );
        $message->addField('Server', "[{$this->node->name}]({$this->url()})");

        return $message;
    }

    public function toTelegram(): array
    {
        return [
            'message' => "Coolify: {$this->description()}",
            'buttons' => [
                ['text' => 'Open server', 'url' => $this->url()],
            ],
        ];
    }

    public function toPushover(): PushoverMessage
    {
        return new PushoverMessage(
            title: $this->title(),
            level: $this->isSuccess() ? 'success' : 'error',
            message: $this->description(),
            buttons: [['text' => 'Open server', 'url' => $this->url()]],
        );
    }

    public function toNtfy(): NtfyMessage
    {
        return new NtfyMessage(
            title: $this->title(),
            message: $this->description(),
            buttons: [['text' => 'Open server', 'url' => $this->url()]],
            level: $this->isSuccess() ? 'success' : 'error',
        );
    }

    public function toGotify(): GotifyMessage
    {
        return new GotifyMessage(
            title: $this->title(),
            message: $this->description(),
            buttons: [['text' => 'Open server', 'url' => $this->url()]],
            level: $this->isSuccess() ? 'success' : 'error',
        );
    }

    public function toSlack(): SlackMessage
    {
        return new SlackMessage(
            title: $this->title(),
            description: "{$this->description()}\n{$this->url()}",
            color: $this->isSuccess() ? SlackMessage::successColor() : SlackMessage::errorColor(),
        );
    }

    public function toWebhook(): array
    {
        return [
            'success' => $this->isSuccess(),
            'message' => $this->title(),
            'event' => $this->paused ? 'server_failover_paused' : 'server_failover_finished',
            'server_name' => $this->node->name,
            'server_uuid' => $this->node->uuid,
            'server_type' => 'cluster',
            'url' => $this->url(),
            'moved' => $this->moved,
            'needs_you' => $this->needsYou,
        ];
    }

    private function isSuccess(): bool
    {
        return ! $this->paused && $this->needsYou === [];
    }

    private function title(): string
    {
        return $this->paused ? 'Automatic failover paused' : 'Automatic failover finished';
    }

    private function description(): string
    {
        if ($this->paused) {
            return "Coolify lost the connection to cluster server '{$this->node->name}', but other servers of the cluster still reach it. "
                .'Automatic failover is paused, because the applications probably still run there. Check the Sentinel service and the network between the server and Coolify.';
        }
        $parts = ["Cluster server '{$this->node->name}' is offline."];
        if ($this->moved !== []) {
            $parts[] = 'Coolify moved '.count($this->moved).' '.str('resource')->plural(count($this->moved)).' to other servers: '
                .implode(', ', array_map(fn (array $item): string => "{$item['name']} (to {$item['target']})", $this->moved)).'.';
        }
        if ($this->needsYou !== []) {
            $parts[] = count($this->needsYou).' '.(count($this->needsYou) === 1 ? 'resource needs' : 'resources need').' you: '
                .implode(' ', array_map(fn (array $item): string => "{$item['name']}: {$item['reason']}", $this->needsYou))
                .' Resources with volume data run again when the server comes back. To move another one, use Move to another server on its page.';
        }

        return implode(' ', $parts);
    }

    private function url(): string
    {
        return base_url().route('node.show', ['node_uuid' => $this->node->uuid], false);
    }
}
