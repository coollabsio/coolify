<?php

namespace App\Notifications\Node;

use App\Actions\Node\FailOverNode;
use App\Actions\Node\NotifyNodeReachability;
use App\Models\Node;
use App\Notifications\CustomEmailNotification;
use App\Notifications\Dto\DiscordMessage;
use App\Notifications\Dto\GotifyMessage;
use App\Notifications\Dto\NtfyMessage;
use App\Notifications\Dto\PushoverMessage;
use App\Notifications\Dto\SlackMessage;
use Carbon\CarbonInterval;
use Illuminate\Notifications\Messages\MailMessage;

class Unreachable extends CustomEmailNotification
{
    /** @var list<array{name: string, uuid: string}> The applications on the server when it went offline (decision 0014). */
    public array $applications;

    /** Whether the server was the last online ingress server of its cluster, so the domains of the cluster are down (decision 0019). */
    public bool $ingressDown;

    public function __construct(public Node $node)
    {
        $this->onQueue('high');
        $this->ingressDown = $node->is_ingress && $node->cluster?->hasNoOnlineIngressNode($node) === true;
        $this->applications = $node->workloads()->orderBy('name')->get(['node_workloads.name', 'node_workloads.uuid'])->unique('uuid')->values()
            ->map(fn ($workload): array => ['name' => $workload->name, 'uuid' => $workload->uuid])
            ->all();
    }

    public function via(object $notifiable): array
    {
        return $notifiable->getEnabledChannels('server_unreachable');
    }

    public function toMail(): MailMessage
    {
        $mail = new MailMessage;
        $mail->subject("Coolify: Cluster server ({$this->node->name}) is unreachable.");
        $mail->view('emails.node-health-changed', [
            'description' => $this->description(),
            'url' => $this->url(),
        ]);

        return $mail;
    }

    public function toDiscord(): DiscordMessage
    {
        $message = new DiscordMessage(
            title: ':cross_mark: Cluster server unreachable',
            description: $this->description(),
            color: DiscordMessage::errorColor(),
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
            title: 'Cluster server unreachable',
            level: 'error',
            message: $this->description(),
            buttons: [['text' => 'Open server', 'url' => $this->url()]],
        );
    }

    public function toNtfy(): NtfyMessage
    {
        return new NtfyMessage(
            title: 'Cluster server unreachable',
            message: $this->description(),
            buttons: [['text' => 'Open server', 'url' => $this->url()]],
            level: 'error',
        );
    }

    public function toGotify(): GotifyMessage
    {
        return new GotifyMessage(
            title: 'Cluster server unreachable',
            message: $this->description(),
            buttons: [['text' => 'Open server', 'url' => $this->url()]],
            level: 'error',
        );
    }

    public function toSlack(): SlackMessage
    {
        return new SlackMessage(
            title: 'Cluster server unreachable',
            description: "{$this->description()}\n{$this->url()}",
            color: SlackMessage::errorColor(),
        );
    }

    public function toWebhook(): array
    {
        return [
            'success' => false,
            'message' => 'Cluster server unreachable',
            'event' => 'server_unreachable',
            'server_name' => $this->node->name,
            'server_uuid' => $this->node->uuid,
            'server_type' => 'cluster',
            'url' => $this->url(),
            'affected_applications' => $this->applications,
            'ingress_down' => $this->ingressDown,
        ];
    }

    private function description(): string
    {
        $offline = CarbonInterval::seconds(NotifyNodeReachability::OFFLINE_AFTER_SECONDS)->cascade()->forHumans();
        $description = "Cluster server '{$this->node->name}' has not reported to Coolify for about {$offline}. Check that the machine and the Sentinel service are running.";
        if ($this->applications !== []) {
            $names = array_column(array_slice($this->applications, 0, 10), 'name');
            $more = count($this->applications) - count($names);
            $description .= ' Affected applications: '.implode(', ', $names).($more > 0 ? " and {$more} more" : '')
                .'. '.$this->failoverText().' To recover one now, use Move to another server on its page.';
        }

        return $this->ingressDown ? $description.' '.$this->ingressText() : $description;
    }

    /** Coolify does not move ingress to another server (decision 0019), so the user must do it. */
    private function ingressText(): string
    {
        $cluster = $this->node->cluster?->name ?? 'the cluster';

        return "It was the last online ingress server of cluster '{$cluster}', so the domains of the cluster are down. "
            ."To fix it, open the cluster, and under Servers select Turn on ingress for another server and Turn off ingress for '{$this->node->name}'. "
            .'Coolify updates the DNS records that it manages. Point your other DNS records to the new ingress server.';
    }

    /** What happens next with automatic failover (decision 0039). */
    private function failoverText(): string
    {
        if (! FailOverNode::ENABLED) {
            return 'Coolify does not move them automatically.';
        }
        $cluster = $this->node->cluster;
        if ($cluster === null || $cluster->is_failover_paused || $cluster->nodes()->count() < 2) {
            return 'Automatic failover is off for this cluster, so Coolify does not move them.';
        }
        $seconds = $cluster->failover_delay_seconds;
        $total = CarbonInterval::seconds($cluster->failoverAfterSeconds())->cascade()->forHumans();

        return "If the server stays offline for {$seconds} more seconds (about {$total} after it stopped reporting) and no other server reaches it, Coolify moves the applications with automatic failover and without volume data to other servers, and sends a second notification. Databases and applications with volume data stay.";
    }

    private function url(): string
    {
        return base_url().route('node.show', ['node_uuid' => $this->node->uuid], false);
    }
}
