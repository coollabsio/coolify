<?php

namespace App\Livewire\Source\Gitlab;

use App\Actions\Source\DeleteGitSource;
use App\Actions\Source\SaveGitlabApp;
use App\Actions\Source\TestGitOAuthSourceConnection;
use App\Models\GitlabApp;
use App\Models\PrivateKey;
use App\Support\GitSourceSetupState;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Facades\Gate;
use Livewire\Component;

class Change extends Component
{
    use AuthorizesRequests;

    public string $webhook_endpoint = '';

    public string $custom_webhook_endpoint = '';

    public bool $use_custom_webhook_endpoint = false;

    public ?string $ipv4 = null;

    public ?string $ipv6 = null;

    public ?string $fqdn = null;

    public $parameters;

    public ?GitlabApp $gitlab_app = null;

    public string $name;

    public string $apiUrl;

    public string $htmlUrl;

    public string $customUser;

    public int $customPort;

    public ?string $clientId = null;

    public ?string $clientSecretInput = null;

    public ?string $webhookToken = null;

    public ?string $groupName = null;

    public bool $isSystemWide;

    public ?int $privateKeyId = null;

    public $applications;

    public $privateKeys;

    public bool $isConnected = false;

    public ?string $redirectUri = null;

    public ?string $oauthState = null;

    private bool $shouldDeriveApiUrlAfterHtmlUrlUpdate = false;

    protected function rules(): array
    {
        return [
            ...SaveGitlabApp::rules($this->gitlab_app),
            'webhook_endpoint' => ['required', 'string', 'url'],
            'custom_webhook_endpoint' => ['nullable', 'string', 'url'],
            'use_custom_webhook_endpoint' => ['required', 'bool'],
        ];
    }

    public function updatingHtmlUrl(): void
    {
        $this->shouldDeriveApiUrlAfterHtmlUrlUpdate = blank($this->apiUrl)
            || $this->apiUrl === rtrim($this->htmlUrl, '/').'/api/v4';
    }

    public function updatedHtmlUrl(): void
    {
        if ($this->shouldDeriveApiUrlAfterHtmlUrlUpdate) {
            $this->apiUrl = rtrim($this->htmlUrl, '/').'/api/v4';
        }
    }

    public function updatedWebhookEndpoint(): void
    {
        $this->persistRedirectUriFromEndpoint();
    }

    public function updatedUseCustomWebhookEndpoint(): void
    {
        $this->persistRedirectUriFromEndpoint();
    }

    public function updatedCustomWebhookEndpoint(): void
    {
        $this->persistRedirectUriFromEndpoint();
    }

    private function persistRedirectUriFromEndpoint(): void
    {
        $this->refreshRedirectUri();

        if (! $this->gitlab_app || blank($this->redirectUri)) {
            return;
        }

        try {
            $this->authorize('update', $this->gitlab_app);
            if ($this->gitlab_app->redirect_uri !== $this->redirectUri) {
                $this->gitlab_app->redirect_uri = $this->redirectUri;
                $this->gitlab_app->save();
            }
        } catch (\Throwable) {
            // Keep the live redirect URI even if the user cannot persist yet.
        }
    }

    public function mount()
    {
        try {
            $gitlab_app_uuid = request()->gitlab_app_uuid;
            $this->gitlab_app = GitlabApp::where(function ($query) {
                $query->where('team_id', currentTeam()->id)->orWhere('is_system_wide', true);
            })->whereUuid($gitlab_app_uuid)->firstOrFail();

            $this->privateKeys = PrivateKey::ownedByCurrentTeamCached();
            $this->applications = $this->gitlab_app->applications()->whereRelation('environment.project.team', 'id', currentTeam()->id)->get();

            $settings = instanceSettings();

            $this->syncData(false);

            $this->isConnected = $this->gitlab_app->isConnected();
            $this->fqdn = $settings->fqdn;

            if ($settings->public_ipv4) {
                $this->ipv4 = 'http://'.$settings->public_ipv4.':'.config('app.port');
            }
            if ($settings->public_ipv6) {
                $this->ipv6 = 'http://'.formatHostForUrl($settings->public_ipv6).':'.config('app.port');
            }

            $this->parameters = get_route_parameters();

            if (isCloud() && ! isDev()) {
                $this->webhook_endpoint = config('app.url');
            } else {
                $this->webhook_endpoint = $this->fqdn ?? $this->ipv4 ?? $this->ipv6 ?? config('app.url') ?? '';
            }

            // Prefer a previously saved redirect base when it matches one of the selectable endpoints
            // or when it differs (restore custom mode for self-hosted / tunnel setups).
            $savedRedirect = $this->gitlab_app->redirect_uri;
            if (filled($savedRedirect)) {
                $savedBase = rtrim(str($savedRedirect)->before('/webhooks/source/gitlab/redirect')->toString(), '/');
                $known = collect([$this->fqdn, $this->ipv4, $this->ipv6, config('app.url')])
                    ->filter()
                    ->map(fn ($url) => rtrim((string) $url, '/'));

                if ($known->contains($savedBase)) {
                    $this->webhook_endpoint = $savedBase;
                    $this->use_custom_webhook_endpoint = false;
                } elseif (! (isCloud() && ! isDev()) && filled($savedBase)) {
                    $this->use_custom_webhook_endpoint = true;
                    $this->custom_webhook_endpoint = $savedBase;
                }
            }

            $this->refreshRedirectUri();

            $this->oauthState = GitSourceSetupState::gitlab($this->gitlab_app, GitlabApp::CLONE_SCOPE);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function refreshRedirectUri(): void
    {
        $base = $this->resolvePublicBaseUrl();
        $this->redirectUri = $base === ''
            ? ''
            : $base.'/webhooks/source/gitlab/redirect';
    }

    public function resolvePublicBaseUrl(): string
    {
        if ($this->use_custom_webhook_endpoint && filled($this->custom_webhook_endpoint)) {
            return rtrim($this->custom_webhook_endpoint, '/');
        }

        return rtrim($this->webhook_endpoint ?: (config('app.url') ?? ''), '/');
    }

    private function syncData(bool $toModel = false): void
    {
        if ($toModel) {
            $this->refreshRedirectUri();
            SaveGitlabApp::run($this->gitlab_app, $this->only(SaveGitlabApp::FIELDS), $this->redirectUri);
        } else {
            $this->name = $this->gitlab_app->name;
            $this->apiUrl = $this->gitlab_app->api_url;
            $this->htmlUrl = $this->gitlab_app->html_url;
            $this->customUser = $this->gitlab_app->custom_user;
            $this->customPort = $this->gitlab_app->custom_port;
            $this->clientId = $this->gitlab_app->client_id;
            if (Gate::allows('update', $this->gitlab_app)) {
                $this->clientSecretInput = $this->gitlab_app->client_secret;
                $this->webhookToken = $this->gitlab_app->webhook_token;
            }
            $this->groupName = $this->gitlab_app->group_name;
            $this->isSystemWide = $this->gitlab_app->is_system_wide;
            $this->privateKeyId = $this->gitlab_app->private_key_id;
        }
    }

    private function authorizeSystemWideChange(): void
    {
        if ($this->isSystemWide && ! $this->gitlab_app->is_system_wide) {
            $this->authorize('makeSystemWide', GitlabApp::class);
        }
    }

    public function submit()
    {
        try {
            $this->authorize('update', $this->gitlab_app);
            $this->authorizeSystemWideChange();

            $this->validate();

            $this->syncData(true);
            $this->dispatch('success', 'GitLab App updated.');
            $this->dispatch('name-changed', uuid: $this->gitlab_app->uuid, name: $this->gitlab_app->name);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function instantSave()
    {
        try {
            $this->authorize('update', $this->gitlab_app);
            $this->authorizeSystemWideChange();

            $this->validateOnly('isSystemWide');

            $this->gitlab_app->is_system_wide = $this->isSystemWide;
            $this->gitlab_app->save();
            $this->dispatch('success', 'GitLab App updated.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Replaces both tokens, for example after GitLab revoked them.
     */
    public function reconnect()
    {
        try {
            $this->authorize('update', $this->gitlab_app);

            // The callback exchanges the code with the saved values, so unsaved form values must not be used here.
            return redirect()->away(gitlabAuthorizationUrl(
                $this->gitlab_app->html_url,
                $this->gitlab_app->client_id,
                $this->gitlab_app->redirect_uri,
                GitlabApp::CLONE_SCOPE,
                GitSourceSetupState::gitlab($this->gitlab_app, GitlabApp::CLONE_SCOPE, renewMainToken: true),
            ));
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function testConnection()
    {
        try {
            $this->authorize('update', $this->gitlab_app);

            [$type, $message] = TestGitOAuthSourceConnection::run($this->gitlab_app);
            $this->dispatch($type, $message);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function delete()
    {
        try {
            $this->authorize('delete', $this->gitlab_app);

            if ($error = DeleteGitSource::run($this->gitlab_app)) {
                $this->dispatch('error', $error);

                return;
            }
            // Clear so post-delete Livewire re-render / modal $refresh does not re-run
            // @can and canGate checks against a deleted model (null team_id TypeError).
            $this->gitlab_app = null;

            return redirectRoute($this, 'source.all');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * The clone token comes first. The callback continues with the main token when the source has none,
     * so a source is never connected without a clone token.
     */
    public function getOAuthUrl(): string
    {
        $this->refreshRedirectUri();
        $this->oauthState ??= GitSourceSetupState::gitlab($this->gitlab_app, GitlabApp::CLONE_SCOPE);

        return gitlabAuthorizationUrl($this->htmlUrl, $this->clientId, $this->redirectUri, GitlabApp::CLONE_SCOPE, $this->oauthState);
    }
}
