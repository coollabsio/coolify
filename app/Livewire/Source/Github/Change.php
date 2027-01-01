<?php

namespace App\Livewire\Source\Github;

use App\Actions\Source\CheckGithubAppPermissions;
use App\Actions\Source\DeleteGitSource;
use App\Actions\Source\GithubAppToast;
use App\Actions\Source\SaveGithubApp;
use App\Actions\Source\SyncGithubAppName;
use App\Actions\Source\TestGithubAppConnection;
use App\Models\GithubApp;
use App\Models\PrivateKey;
use App\Support\GitSourceSetupState;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Arr;
use Illuminate\Validation\ValidationException;
use Livewire\Attributes\Locked;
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

    public ?bool $default_permissions = true;

    public ?bool $preview_deployment_permissions = true;

    public ?bool $deployment_status_permissions = true;

    public ?bool $administration = false;

    public ?bool $github_runners = false;

    public $parameters;

    public ?GithubApp $github_app = null;

    // Explicit properties
    public string $name;

    public ?string $organization = null;

    public string $apiUrl;

    public string $htmlUrl;

    public string $customUser;

    public int $customPort;

    public ?int $appId = null;

    public ?int $installationId = null;

    public ?string $clientId = null;

    public ?string $clientSecret = null;

    public ?string $webhookSecret = null;

    public bool $isSystemWide;

    public ?int $privateKeyId = null;

    public ?string $contents = null;

    public ?string $metadata = null;

    public ?string $pullRequests = null;

    public $applications;

    public $privateKeys;

    #[Locked]
    public string $manifestState = '';

    public string $activeTab = 'general';

    public bool $isConnected = false;

    private bool $shouldDeriveApiUrlAfterHtmlUrlUpdate = false;

    protected function rules(): array
    {
        return [
            ...SaveGithubApp::rules($this->github_app),
            'webhook_endpoint' => ['required', 'string', 'url'],
            'custom_webhook_endpoint' => ['nullable', 'string', 'url'],
            'use_custom_webhook_endpoint' => ['required', 'bool'],
        ];
    }

    public function updatingHtmlUrl(): void
    {
        $this->shouldDeriveApiUrlAfterHtmlUrlUpdate = blank($this->apiUrl)
            || $this->apiUrl === githubApiUrlFromHtmlUrlOrNull($this->htmlUrl);
    }

    public function updatedHtmlUrl(): void
    {
        if ($this->shouldDeriveApiUrlAfterHtmlUrlUpdate) {
            $this->apiUrl = githubApiUrlFromHtmlUrlOrNull($this->htmlUrl) ?? '';
        }
    }

    /**
     * Sync data between component properties and model
     *
     * @param  bool  $toModel  If true, sync FROM properties TO model and save it. If false, sync FROM model TO properties.
     */
    private function syncData(bool $toModel = false): void
    {
        if ($toModel) {
            // Sync TO model and save (the callers normalize the URL fields first)
            SaveGithubApp::run($this->github_app, $this->only(SaveGithubApp::FIELDS));
        } else {
            // Sync FROM model (on load/refresh)
            $this->name = $this->github_app->name;
            $this->organization = $this->github_app->organization;
            $this->apiUrl = $this->github_app->api_url;
            $this->htmlUrl = $this->github_app->html_url;
            $this->customUser = $this->github_app->custom_user;
            $this->customPort = $this->github_app->custom_port;
            $this->appId = $this->github_app->app_id;
            $this->installationId = $this->github_app->installation_id;
            $this->clientId = $this->github_app->client_id;
            $canUpdate = auth()->user()->can('update', $this->github_app);
            $this->clientSecret = $canUpdate ? $this->github_app->client_secret : null;
            $this->webhookSecret = $canUpdate ? $this->github_app->webhook_secret : null;
            $this->isSystemWide = $this->github_app->is_system_wide;
            $this->privateKeyId = $this->github_app->private_key_id;
            $this->contents = $this->github_app->contents;
            $this->metadata = $this->github_app->metadata;
            $this->pullRequests = $this->github_app->pull_requests;
        }
    }

    public function checkPermissions()
    {
        try {
            $this->authorize('update', $this->github_app);

            [$type, $message] = CheckGithubAppPermissions::run($this->github_app);
            if ($type === 'error') {
                $this->dispatch('error', $message);

                return;
            }
            $this->syncData(false);
            $this->isConnected = $this->github_app->isConnected();
            $this->name = str($this->github_app->name)->kebab();

            $this->dispatch('success', $message);
        } catch (\Throwable $e) {
            // Provide better error message for unsupported key formats
            if ($unsupportedKey = GithubAppToast::unsupportedKey($e)) {
                $this->dispatch('error', $unsupportedKey);

                return;
            }

            return handleError($e, $this);
        }
    }

    public function testConnection()
    {
        try {
            $this->authorize('update', $this->github_app);

            [$type, $message] = TestGithubAppConnection::run($this->github_app);
            $this->dispatch($type, $message);
        } catch (\Throwable $e) {
            if ($unsupportedKey = GithubAppToast::unsupportedKey($e)) {
                $this->dispatch('error', $unsupportedKey);

                return;
            }

            return handleError($e, $this);
        }
    }

    public function mount()
    {
        try {
            $github_app_uuid = request()->github_app_uuid;
            $this->github_app = GithubApp::ownedByCurrentTeam()->whereUuid($github_app_uuid)->firstOrFail();
            $this->authorize('view', $this->github_app);
            $this->privateKeys = PrivateKey::ownedByCurrentTeamCached();

            $this->applications = $this->github_app->applications()->whereRelation('environment.project.team', 'id', currentTeam()->id)->get();
            $settings = instanceSettings();

            // Sync data from model to properties
            $this->syncData(false);
            if (! $this->github_app->app_id) {
                $this->preview_deployment_permissions = request()->boolean('previews', true);
                $this->deployment_status_permissions = request()->boolean('deployments', true);
                $this->github_runners = filled($this->github_app->organization) && request()->boolean('runners');
            }
            $this->isConnected = $this->github_app->isConnected();

            // Override name with kebab case for display
            $this->name = str($this->github_app->name)->kebab();
            $this->fqdn = $settings->fqdn;
            if (auth()->user()->can('update', $this->github_app)) {
                $this->manifestState = GitSourceSetupState::github($this->github_app, 'manifest');
            }

            // On cloud, the instance IPs are the addresses of the Coolify hosts. Do not send them to the browser.
            if (! isCloud()) {
                if ($settings->public_ipv4) {
                    $this->ipv4 = 'http://'.$settings->public_ipv4.':'.config('app.port');
                }
                if ($settings->public_ipv6) {
                    $this->ipv6 = 'http://'.formatHostForUrl($settings->public_ipv6).':'.config('app.port');
                }
            }
            if ($this->github_app->installation_id && session('from')) {
                $source_id = data_get(session('from'), 'source_id');
                if (! $source_id || $this->github_app->id !== $source_id) {
                    session()->forget('from');
                } else {
                    $parameters = data_get(session('from'), 'parameters');
                    $back = data_get(session('from'), 'back');
                    $environment_uuid = data_get($parameters, 'environment_uuid');
                    $project_uuid = data_get($parameters, 'project_uuid');
                    $type = data_get($parameters, 'type');
                    $destination = data_get($parameters, 'destination');
                    session()->forget('from');
                    // The page that opens shows the message of the GitHub callback.
                    session()->keep(['error', 'success']);

                    return redirect()->route($back, [
                        'environment_uuid' => $environment_uuid,
                        'project_uuid' => $project_uuid,
                        'type' => $type,
                        'destination' => $destination,
                    ]);
                }
            }
            $this->parameters = get_route_parameters();
            $routeName = request()->route()?->getName();
            if ($routeName === 'source.github.permissions') {
                $this->activeTab = 'permissions';
            } elseif ($routeName === 'source.github.resources') {
                $this->activeTab = 'resources';
            } elseif ($routeName === 'source.github.danger') {
                $this->activeTab = 'danger';
            } else {
                $this->activeTab = 'general';
            }
            if (isCloud() && ! isDev()) {
                $this->webhook_endpoint = config('app.url');
            } else {
                $this->webhook_endpoint = $this->fqdn ?? $this->ipv4 ?? $this->ipv6 ?? config('app.url') ?? '';
                $this->is_system_wide = $this->github_app->is_system_wide;
            }
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Whether GitHub can reach one of the instance endpoints. APP_URL stays http://localhost on a default install.
     */
    public function hasPublicWebhookEndpoint(): bool
    {
        return GitSourceSetupState::hasPublicWebhookEndpoint($this->fqdn, $this->ipv4, $this->ipv6);
    }

    public function getGithubAppNameUpdatePath()
    {
        return $this->github_app->settingsUrl();
    }

    public function updateGithubAppName()
    {
        try {
            $this->authorize('update', $this->github_app);

            [$type, $message, $name] = SyncGithubAppName::run($this->github_app, $this->appId, $this->privateKeyId);
            if ($name !== null) {
                $this->name = $name;
            }
            $this->dispatch($type, $message);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Trim the organization and derive a blank API URL from the HTML URL, before validation.
     */
    private function normalizeUrlFields(): void
    {
        $values = SaveGithubApp::normalize($this->only(['organization', 'apiUrl', 'htmlUrl']));
        $this->organization = $values['organization'];
        $this->apiUrl = $values['apiUrl'];
    }

    private function authorizeSystemWideChange(): void
    {
        if ($this->isSystemWide && ! $this->github_app->is_system_wide) {
            $this->authorize('makeSystemWide', GithubApp::class);
        }
    }

    public function submit()
    {
        try {
            $this->authorize('update', $this->github_app);
            $this->authorizeSystemWideChange();

            $this->normalizeUrlFields();
            $this->validate();

            $this->syncData(true);
            $this->isConnected = $this->github_app->isConnected();
            $this->dispatch('name-changed', uuid: $this->github_app->uuid, name: $this->github_app->name);
            $this->dispatch('success', 'Github App updated.');
        } catch (ValidationException $e) {
            throw $e;
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function createGithubAppManually()
    {
        $this->authorize('update', $this->github_app);

        $this->github_app->app_id = 1234567890;
        $this->github_app->installation_id = 1234567890;
        $this->github_app->save();

        // Redirect to avoid Livewire morphing issues when view structure changes
        return redirect()->route('source.github.show', ['github_app_uuid' => $this->github_app->uuid])
            ->with('success', 'Github App updated. You can now configure the details.');
    }

    public function instantSave()
    {
        try {
            $this->authorize('update', $this->github_app);
            $this->authorizeSystemWideChange();

            $this->normalizeUrlFields();
            $this->validate(Arr::only($this->rules(), ['organization', 'apiUrl', 'htmlUrl', 'privateKeyId']));

            $this->syncData(true);
            $this->isConnected = $this->github_app->isConnected();
            $this->dispatch('success', 'Github App updated.');
        } catch (ValidationException $e) {
            throw $e;
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function delete()
    {
        try {
            $this->authorize('delete', $this->github_app);

            if ($error = DeleteGitSource::run($this->github_app)) {
                $this->dispatch('error', $error);

                return;
            }
            // Clear so post-delete Livewire re-render / modal $refresh does not re-run
            // @can and canGate checks against a deleted model (null team_id TypeError).
            $this->github_app = null;

            return redirectRoute($this, 'source.all');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * After a delete, the confirmation modal refreshes the component before the redirect runs.
     */
    public function render()
    {
        if (! $this->github_app) {
            return '<div></div>';
        }

        return view('livewire.source.github.change');
    }
}
