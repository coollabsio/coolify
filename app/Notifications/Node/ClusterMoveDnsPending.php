<?php

namespace App\Notifications\Node;

use App\Models\ClusterMove;
use App\Notifications\CustomEmailNotification;
use App\Notifications\Dto\DiscordMessage;
use App\Notifications\Dto\GotifyMessage;
use App\Notifications\Dto\NtfyMessage;
use App\Notifications\Dto\PushoverMessage;
use App\Notifications\Dto\SlackMessage;
use Illuminate\Notifications\Messages\MailMessage;

/**
 * Domains of a moved resource still reach the cluster only through the forward of the v4 proxy (decision 0041):
 * the delete of the v4 resource waits for DNS, the delete comes soon, or the copied certificates expire soon.
 */
class ClusterMoveDnsPending extends CustomEmailNotification
{
    public const DELETE_POSTPONED = 'delete_postponed';

    public const DELETE_SOON = 'delete_soon';

    public const CERTIFICATES_EXPIRE = 'certificates_expire';

    /** @param  list<string>  $hosts */
    public function __construct(public ClusterMove $move, public string $kind, public array $hosts)
    {
        $this->onQueue('high');
    }

    public function via(object $notifiable): array
    {
        return $notifiable->getEnabledChannels('server_unreachable');
    }

    public function toMail(): MailMessage
    {
        $mail = new MailMessage;
        $mail->subject("Coolify: {$this->title()} ({$this->resourceName()})");
        $mail->view('emails.node-health-changed', ['description' => $this->description(), 'details' => $this->action(), 'url' => $this->url()]);

        return $mail;
    }

    public function toDiscord(): DiscordMessage
    {
        $message = new DiscordMessage(title: ':warning: '.$this->title(), description: $this->description(), color: DiscordMessage::warningColor());
        $message->addField('Action', $this->action());
        $message->addField('Resource', "[{$this->resourceName()}]({$this->url()})");

        return $message;
    }

    public function toTelegram(): array
    {
        return ['message' => "Coolify: {$this->description()}\n{$this->action()}", 'buttons' => [['text' => 'Open resource', 'url' => $this->url()]]];
    }

    public function toPushover(): PushoverMessage
    {
        return new PushoverMessage(title: $this->title(), level: 'warning', message: "{$this->description()}<br/>{$this->action()}", buttons: [['text' => 'Open resource', 'url' => $this->url()]]);
    }

    public function toSlack(): SlackMessage
    {
        return new SlackMessage(title: $this->title(), description: "{$this->description()}\n{$this->action()}\n{$this->url()}", color: SlackMessage::warningColor());
    }

    public function toNtfy(): NtfyMessage
    {
        return new NtfyMessage(title: $this->title(), message: "{$this->description()}\n{$this->action()}", level: 'warning');
    }

    public function toGotify(): GotifyMessage
    {
        return new GotifyMessage(title: $this->title(), message: "{$this->description()}\n{$this->action()}", level: 'warning');
    }

    public function toWebhook(): array
    {
        return [
            'success' => false,
            'message' => $this->title(),
            'event' => 'cluster_move_'.$this->kind,
            'move_uuid' => $this->move->uuid,
            'resource_name' => $this->resourceName(),
            'domains' => $this->hosts,
            'deletes_at' => $this->move->deletesAt()?->toIso8601String(),
            'certificates_expire_at' => $this->move->certificates_expire_at?->toIso8601String(),
            'url' => $this->url(),
        ];
    }

    private function title(): string
    {
        return match ($this->kind) {
            self::DELETE_POSTPONED => 'Moved resource kept until DNS changes',
            self::DELETE_SOON => 'Moved resource is deleted soon',
            default => 'Certificates of moved domains expire soon',
        };
    }

    private function description(): string
    {
        $domains = implode(', ', $this->hosts);
        $deletesAt = $this->move->deletesAt()?->toDateString();

        return match ($this->kind) {
            self::DELETE_POSTPONED => "The domains {$domains} of '{$this->resourceName()}' do not all point to the cluster in DNS yet, and the proxy of the v4 server forwards them. Coolify keeps the stopped v4 resource until DNS changes, at the latest until {$deletesAt}.",
            self::DELETE_SOON => "Coolify deletes the stopped v4 resource '{$this->resourceName()}' on {$deletesAt}. Its domains {$domains} still point to the v4 server, and stop working then.",
            default => "The certificates of {$domains} on the cluster expire on {$this->move->certificates_expire_at?->toDateString()}. The cluster cannot renew them while DNS points to the v4 server.",
        };
    }

    private function action(): string
    {
        return 'Point the DNS records of the domains to the ingress servers of the cluster. When you changed them, click Stop forwarding in Move to cluster of the resource.';
    }

    private function resourceName(): string
    {
        return (string) ($this->move->source?->name ?? $this->move->source_uuid);
    }

    private function url(): string
    {
        $link = $this->move->source?->link();

        return base_url().($link === null ? '' : rtrim((string) parse_url($link, PHP_URL_PATH), '/').'/resource-operations');
    }
}
