<?php

namespace App\Livewire\Source\Gitlab;

use App\Actions\Source\CreateGitlabApp;
use App\Livewire\Concerns\CreatesInMountedTeam;
use App\Models\GitlabApp;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Validation\ValidationException;
use Livewire\Component;

class Create extends Component
{
    use AuthorizesRequests;
    use CreatesInMountedTeam;

    public string $name;

    public string $html_url = 'https://gitlab.com';

    public string $api_url = 'https://gitlab.com/api/v4';

    public string $custom_user = 'git';

    public int $custom_port = 22;

    public bool $is_system_wide = false;

    public ?string $group_name = null;

    private bool $shouldDeriveApiUrlAfterHtmlUrlUpdate = false;

    public function mount()
    {
        $this->name = substr(generate_random_name(), 0, 30);
    }

    public function updatingHtmlUrl(): void
    {
        $this->shouldDeriveApiUrlAfterHtmlUrlUpdate = blank($this->api_url)
            || $this->api_url === CreateGitlabApp::apiUrlFromHtmlUrl($this->html_url);
    }

    public function updatedHtmlUrl(): void
    {
        if ($this->shouldDeriveApiUrlAfterHtmlUrlUpdate) {
            $this->api_url = CreateGitlabApp::apiUrlFromHtmlUrl($this->html_url);
        }
    }

    public function createGitLabApp()
    {
        try {
            $this->authorize('create', GitlabApp::class);
            $teamId = $this->mountedTeamId();

            $values = CreateGitlabApp::normalize($this->only(CreateGitlabApp::FIELDS));
            $this->html_url = $values['html_url'];
            $this->api_url = $values['api_url'];

            $this->validate(CreateGitlabApp::rules());
            $gitlab_app = CreateGitlabApp::run($this->only(CreateGitlabApp::FIELDS), $teamId);

            return redirectRoute($this, 'source.gitlab.show', ['gitlab_app_uuid' => $gitlab_app->uuid]);
        } catch (ValidationException $e) {
            throw $e;
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }
}
