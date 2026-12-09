<?php

use App\Livewire\Security\CloudInitScriptForm;
use App\Livewire\Security\CloudProviderTokenForm;
use App\Livewire\Security\IntegrationTokenForm;
use App\Livewire\Security\PrivateKey\Create as PrivateKeyCreate;
use App\Livewire\Source\Gitea\Create as GiteaCreate;
use App\Livewire\Source\Github\Create as GithubCreate;
use App\Livewire\Source\Gitlab\Create as GitlabCreate;
use App\Livewire\Storage\Create as StorageCreate;
use App\Models\CloudInitScript;
use App\Models\CloudProviderToken;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\Team;
use App\Models\User;
use Illuminate\Filesystem\FilesystemAdapter;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Storage;
use Livewire\Features\SupportTesting\Testable;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    Storage::fake('ssh-keys');
    Storage::fake('ssh-mux');
    Http::fake(['*' => Http::response(['servers' => []], 200)]);

    $this->openedTeam = Team::factory()->create();
    $this->otherTeam = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->openedTeam->members()->attach($this->user->id, ['role' => 'owner']);
    $this->otherTeam->members()->attach($this->user->id, ['role' => 'admin']);

    $this->actingAs($this->user);
    session(['currentTeam' => $this->openedTeam]);
});

/**
 * Each case opens a filled create form, names the action that submits it, and the model that the form creates.
 *
 * @return array<string, array{0: Closure(): Testable, 1: string, 2: class-string}>
 */
function teamCredentialCreateForms(): array
{
    return [
        'private key' => [fn () => Livewire::test(PrivateKeyCreate::class)
            ->set('name', 'deploy key')
            ->set('value', PrivateKey::generateNewKeyPair('ed25519')['private_key']), 'createPrivateKey', PrivateKey::class],
        'cloud provider token' => [fn () => Livewire::test(CloudProviderTokenForm::class)
            ->set('provider', 'hetzner')
            ->set('name', 'hetzner token')
            ->set('token', 'secret-token'), 'addToken', CloudProviderToken::class],
        'integration token' => [fn () => Livewire::test(IntegrationTokenForm::class)
            ->set('provider', 'doppler')
            ->set('name', 'doppler token')
            ->set('token', 'dp.st.secret'), 'addToken', IntegrationToken::class],
        'S3 storage' => [function () {
            $disk = Mockery::mock(FilesystemAdapter::class);
            $disk->allows('files')->andReturn([]);
            Storage::shouldReceive('build')->andReturn($disk);

            return Livewire::test(StorageCreate::class)
                ->set('name', 'backups')
                ->set('description', '')
                ->set('key', 'access-key')
                ->set('secret', 'secret-key')
                ->set('bucket', 'backups')
                ->set('endpoint', 'https://s3.us-east-1.amazonaws.com');
        }, 'submit', S3Storage::class],
        'cloud-init script' => [fn () => Livewire::test(CloudInitScriptForm::class)
            ->set('name', 'init')
            ->set('script', "#cloud-config\npackages: []\n"), 'save', CloudInitScript::class],
        'GitHub source' => [fn () => Livewire::test(GithubCreate::class)
            ->set('name', 'github source'), 'createGitHubApp', GithubApp::class],
        'GitLab source' => [fn () => Livewire::test(GitlabCreate::class)
            ->set('name', 'gitlab source'), 'createGitLabApp', GitlabApp::class],
        'Gitea source' => [fn () => Livewire::test(GiteaCreate::class)
            ->set('name', 'gitea source'), 'createGiteaApp', GiteaApp::class],
    ];
}

dataset('team credential create forms', teamCredentialCreateForms());

it('creates the record in the team that the form was opened for', function (Closure $openForm, string $action, string $model) {
    $openForm()->call($action)->assertHasNoErrors();

    expect($model::query()->where('team_id', $this->openedTeam->id)->count())->toBe(1);
})->with('team credential create forms');

it('creates nothing after the session moved to another team while the form was open', function (Closure $openForm, string $action, string $model) {
    $form = $openForm();

    session(['currentTeam' => $this->otherTeam]);

    $form->call($action)->assertDispatched('error', function (string $event, array $params): bool {
        return collect($params)->contains(fn ($param) => is_string($param) && str_contains($param, 'You switched to another team'));
    });

    expect($model::query()->whereIn('team_id', [$this->openedTeam->id, $this->otherTeam->id])->count())->toBe(0);
})->with('team credential create forms');
