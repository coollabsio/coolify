<?php

namespace App\Livewire\Source\Github;

use App\Actions\Source\CreateGithubApp;
use App\Livewire\Concerns\CreatesInMountedTeam;
use App\Models\GithubApp;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Validation\ValidationException;
use Livewire\Component;

class Create extends Component
{
    use AuthorizesRequests;
    use CreatesInMountedTeam;

    public string $name;

    public ?string $organization = null;

    public string $api_url = 'https://api.github.com';

    public string $html_url = 'https://github.com';

    public string $custom_user = 'git';

    public int $custom_port = 22;

    public bool $is_system_wide = false;

    public bool $use_for_pull_request_previews = true;

    public bool $use_for_github_deployments = true;

    public bool $use_for_github_runners = false;

    private bool $shouldDeriveApiUrlAfterHtmlUrlUpdate = false;

    public function mount()
    {
        $this->name = substr(generate_random_name(), 0, 30);
    }

    public function updatingHtmlUrl(): void
    {
        $this->shouldDeriveApiUrlAfterHtmlUrlUpdate = blank($this->api_url)
            || $this->api_url === githubApiUrlFromHtmlUrlOrNull($this->html_url);
    }

    public function updatedHtmlUrl(): void
    {
        if ($this->shouldDeriveApiUrlAfterHtmlUrlUpdate) {
            $this->api_url = githubApiUrlFromHtmlUrlOrNull($this->html_url) ?? '';
        }
    }

    public function createGitHubApp()
    {
        try {
            $this->authorize('create', GithubApp::class);
            $teamId = $this->mountedTeamId();

            $values = CreateGithubApp::normalize($this->only(CreateGithubApp::FIELDS));
            $this->organization = $values['organization'];
            $this->api_url = $values['api_url'];

            $this->validate(CreateGithubApp::rules($this->use_for_github_runners), CreateGithubApp::messages());
            $github_app = CreateGithubApp::run($this->only(CreateGithubApp::FIELDS), $teamId);

            return redirectRoute($this, 'source.github.show', [
                'github_app_uuid' => $github_app->uuid,
                'previews' => (int) $this->use_for_pull_request_previews,
                'deployments' => (int) $this->use_for_github_deployments,
                'runners' => (int) $this->use_for_github_runners,
            ]);
        } catch (ValidationException $e) {
            throw $e;
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }
}
