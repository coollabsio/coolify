<?php

namespace App\Notifications\Application;

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Notifications\CustomEmailNotification;
use App\Notifications\Dto\DiscordMessage;
use App\Notifications\Dto\GotifyMessage;
use App\Notifications\Dto\NtfyMessage;
use App\Notifications\Dto\PushoverMessage;
use App\Notifications\Dto\SlackMessage;
use App\Traits\IncludesDeploymentCommitDetails;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Notifications\Messages\MailMessage;

class DeploymentSuccess extends CustomEmailNotification
{
    use IncludesDeploymentCommitDetails;

    public Application $application;

    public ?ApplicationPreview $preview = null;

    public string $deployment_uuid;

    public string $application_name;

    public string $project_uuid;

    public string $environment_uuid;

    public string $environment_name;

    public ?string $deployment_url = null;

    public ?string $fqdn;

    public function __construct(Application $application, string $deployment_uuid, ?ApplicationPreview $preview = null, ?ApplicationDeploymentQueue $deployment = null)
    {
        $this->onQueue('high');
        $this->application = $application;
        $this->deployment_uuid = $deployment_uuid;
        $this->preview = $preview;
        $this->application_name = data_get($application, 'name');
        $this->project_uuid = data_get($application, 'environment.project.uuid');
        $this->environment_uuid = data_get($application, 'environment.uuid');
        $this->environment_name = data_get($application, 'environment.name');
        $this->fqdn = $application->publicUrls()[0] ?? null;
        $this->deployment_url = base_url()."/project/{$this->project_uuid}/environment/{$this->environment_uuid}/application/{$this->application->uuid}/deployment/{$this->deployment_uuid}";
        $this->resolveDeploymentCommitDetails($application, $deployment, $preview);
    }

    public function mailResource(object $notifiable): ?Model
    {
        return $this->application;
    }

    public function via(object $notifiable): array
    {
        return $notifiable->getEnabledChannels('deployment_success');
    }

    public function toMail(?object $notifiable = null): MailMessage
    {
        $mail = new MailMessage;
        $pull_request_id = data_get($this->preview, 'pull_request_id', 0);
        $fqdn = $this->fqdn;
        if ($pull_request_id === 0) {
            $mail->subject("Coolify: New version is deployed of {$this->application_name}");
        } else {
            $fqdn = $this->preview->fqdn;
            $mail->subject("Coolify: Pull request #{$pull_request_id} of {$this->application_name} deployed successfully");
        }
        $mail->view('emails.application-deployment-success', [
            'commit' => $this->deploymentCommitDetailsForMail($notifiable),
            'name' => $this->application_name,
            'fqdn' => $fqdn,
            'deployment_url' => $this->deployment_url,
            'pull_request_id' => $pull_request_id,
        ]);

        return $mail;
    }

    public function toDiscord(): DiscordMessage
    {
        if ($this->preview) {
            $message = new DiscordMessage(
                title: ':white_check_mark: Preview deployment successful',
                description: 'Pull request: '.$this->preview->pull_request_id,
                color: DiscordMessage::successColor(),
            );

            if ($this->preview->fqdn) {
                $message->addField('Application', '[Link]('.$this->preview->fqdn.')');
            }

            $message->addField('Project', data_get($this->application, 'environment.project.name'), true);
            $message->addField('Environment', $this->environment_name, true);
            $message->addField('Name', $this->application_name, true);
            $message->addField('Deployment logs', '[Link]('.$this->deployment_url.')');
        } else {
            if ($this->fqdn) {
                $description = '[Open application]('.$this->fqdn.')';
            } else {
                $description = '';
            }
            $message = new DiscordMessage(
                title: ':white_check_mark: New version successfully deployed',
                description: $description,
                color: DiscordMessage::successColor(),
            );
            $message->addField('Project', data_get($this->application, 'environment.project.name'), true);
            $message->addField('Environment', $this->environment_name, true);
            $message->addField('Name', $this->application_name, true);

            $message->addField('Deployment logs', '[Link]('.$this->deployment_url.')');
        }

        return $message;
    }

    public function toTelegram(): array
    {
        if ($this->preview) {
            $message = 'Coolify: New PR'.$this->preview->pull_request_id.' version successfully deployed of '.$this->application_name.'';
            if ($this->preview->fqdn) {
                $buttons[] = [
                    'text' => 'Open Application',
                    'url' => $this->preview->fqdn,
                ];
            }
        } else {
            $message = '✅ New version successfully deployed of '.$this->application_name.'';
            if ($this->fqdn) {
                $buttons[] = [
                    'text' => 'Open Application',
                    'url' => $this->fqdn,
                ];
            }
        }
        $buttons[] = [
            'text' => 'Deployment logs',
            'url' => $this->deployment_url,
        ];

        return [
            'message' => $message,
            'buttons' => [
                ...$buttons,
            ],
        ];
    }

    public function toPushover(): PushoverMessage
    {
        if ($this->preview) {
            $title = "Pull request #{$this->preview->pull_request_id} successfully deployed";
            $message = 'New PR'.$this->preview->pull_request_id.' version successfully deployed of '.$this->application_name.'';
            if ($this->preview->fqdn) {
                $buttons[] = [
                    'text' => 'Open Application',
                    'url' => $this->preview->fqdn,
                ];
            }
        } else {
            $title = 'New version successfully deployed';
            $message = 'New version successfully deployed of '.$this->application_name.'';
            if ($this->fqdn) {
                $buttons[] = [
                    'text' => 'Open Application',
                    'url' => $this->fqdn,
                ];
            }
        }
        $buttons[] = [
            'text' => 'Deployment logs',
            'url' => $this->deployment_url,
        ];

        return new PushoverMessage(
            title: $title,
            level: 'success',
            message: $message,
            buttons: [
                ...$buttons,
            ],
        );
    }

    public function toNtfy(): NtfyMessage
    {
        if ($this->preview) {
            $title = "Pull request #{$this->preview->pull_request_id} successfully deployed";
            $message = 'New PR'.$this->preview->pull_request_id.' version successfully deployed of '.$this->application_name;
            if ($this->preview->fqdn) {
                $buttons[] = [
                    'text' => 'Open Application',
                    'url' => $this->preview->fqdn,
                ];
            }
        } else {
            $title = 'New version successfully deployed';
            $message = 'New version successfully deployed of '.$this->application_name;
            if ($this->fqdn) {
                $buttons[] = [
                    'text' => 'Open Application',
                    'url' => $this->fqdn,
                ];
            }
        }
        $buttons[] = [
            'text' => 'Deployment logs',
            'url' => $this->deployment_url,
        ];

        return new NtfyMessage(
            title: $title,
            message: $message,
            buttons: [
                ...$buttons,
            ],
            level: 'success',
        );
    }

    public function toGotify(): GotifyMessage
    {
        if ($this->preview) {
            $title = "Pull request #{$this->preview->pull_request_id} successfully deployed";
            $message = 'New PR'.$this->preview->pull_request_id.' version successfully deployed of '.$this->application_name;
            if ($this->preview->fqdn) {
                $buttons[] = [
                    'text' => 'Open Application',
                    'url' => $this->preview->fqdn,
                ];
            }
        } else {
            $title = 'New version successfully deployed';
            $message = 'New version successfully deployed of '.$this->application_name;
            if ($this->fqdn) {
                $buttons[] = [
                    'text' => 'Open Application',
                    'url' => $this->fqdn,
                ];
            }
        }
        $buttons[] = [
            'text' => 'Deployment logs',
            'url' => $this->deployment_url,
        ];

        return new GotifyMessage(
            title: $title,
            message: $message,
            buttons: [
                ...$buttons,
            ],
            level: 'success',
        );
    }

    public function toSlack(): SlackMessage
    {
        if ($this->preview) {
            $title = "Pull request #{$this->preview->pull_request_id} successfully deployed";
            $description = "New version successfully deployed for {$this->application_name}";
            if ($this->preview->fqdn) {
                $description .= "\nPreview URL: {$this->preview->fqdn}";
            }
        } else {
            $title = 'New version successfully deployed';
            $description = "New version successfully deployed for {$this->application_name}";
            if ($this->fqdn) {
                $description .= "\nApplication URL: {$this->fqdn}";
            }
        }

        $description .= "\n\n*Project:* ".data_get($this->application, 'environment.project.name');
        $description .= "\n*Environment:* {$this->environment_name}";
        $description .= "\n*<{$this->deployment_url}|Deployment Logs>*";

        return new SlackMessage(
            title: $title,
            description: $description,
            color: SlackMessage::successColor()
        );
    }

    public function toWebhook(): array
    {
        $data = [
            'success' => true,
            'message' => 'New version successfully deployed',
            'event' => 'deployment_success',
            'application_name' => $this->application_name,
            'application_uuid' => $this->application->uuid,
            'deployment_uuid' => $this->deployment_uuid,
            'deployment_url' => $this->deployment_url,
            'project' => data_get($this->application, 'environment.project.name'),
            'environment' => $this->environment_name,
        ];

        if ($this->preview) {
            $data['pull_request_id'] = $this->preview->pull_request_id;
            $data['preview_fqdn'] = $this->preview->fqdn;
        }

        if ($this->fqdn) {
            $data['fqdn'] = $this->fqdn;
        }

        return $data;
    }
}
