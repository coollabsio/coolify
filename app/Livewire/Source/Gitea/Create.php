<?php

namespace App\Livewire\Source\Gitea;

use App\Actions\Source\CreateGiteaApp;
use App\Livewire\Concerns\CreatesInMountedTeam;
use App\Models\GiteaApp;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Validation\ValidationException;
use Livewire\Component;

class Create extends Component
{
    use AuthorizesRequests;
    use CreatesInMountedTeam;

    /** @var array<string, string> Hosted instances that the provider choice fills in. */
    public const HOSTED_PROVIDERS = CreateGiteaApp::HOSTED_PROVIDERS;

    public string $name;

    public string $provider = 'gitea.com';

    public string $html_url = 'https://gitea.com';

    public string $api_url = 'https://gitea.com/api/v1';

    public string $custom_user = 'git';

    public int $custom_port = 22;

    public bool $is_system_wide = false;

    public ?string $organization = null;

    private bool $shouldDeriveApiUrlAfterHtmlUrlUpdate = false;

    public function mount()
    {
        $this->name = substr(generate_random_name(), 0, 30);
    }

    public function selectProvider(string $provider): void
    {
        $this->provider = $provider;

        if (! isset(self::HOSTED_PROVIDERS[$provider])) {
            return;
        }

        $this->html_url = self::HOSTED_PROVIDERS[$provider];
        $this->api_url = CreateGiteaApp::apiUrlFromHtmlUrl($this->html_url);
        $this->custom_user = 'git';
        $this->custom_port = 22;
    }

    public function updatingHtmlUrl(): void
    {
        $this->shouldDeriveApiUrlAfterHtmlUrlUpdate = blank($this->api_url)
            || $this->api_url === CreateGiteaApp::apiUrlFromHtmlUrl($this->html_url);
    }

    public function updatedHtmlUrl(): void
    {
        if ($this->shouldDeriveApiUrlAfterHtmlUrlUpdate) {
            $this->api_url = CreateGiteaApp::apiUrlFromHtmlUrl($this->html_url);
        }
    }

    public function createGiteaApp()
    {
        try {
            $this->authorize('create', GiteaApp::class);
            $teamId = $this->mountedTeamId();

            $values = CreateGiteaApp::normalize($this->only(CreateGiteaApp::FIELDS));
            $this->html_url = $values['html_url'];
            $this->api_url = $values['api_url'];

            $this->validate(CreateGiteaApp::rules());
            $gitea_app = CreateGiteaApp::run($this->only(CreateGiteaApp::FIELDS), $teamId);

            return redirectRoute($this, 'source.gitea.show', ['gitea_app_uuid' => $gitea_app->uuid]);
        } catch (ValidationException $e) {
            throw $e;
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }
}
