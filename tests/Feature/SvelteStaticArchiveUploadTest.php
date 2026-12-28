<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use App\Support\StaticSiteArchive;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Http\UploadedFile;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Once;
use Illuminate\Support\Str;

uses(RefreshDatabase::class);

/**
 * The static site upload of the Svelte UI: "Static Site (Upload)" of the new-resource page
 * (ResourceCreateController, flow static-archive) and the "Site archive" upload of the General page
 * (StaticArchiveVersionController). The archive goes to the route upload.static-archive first, as the browser sends it.
 */
beforeEach(function () {
    Storage::fake();
    Queue::fake();
    Team::factory()->create(['id' => 0]);
    InstanceSettings::forceCreate(['id' => 0]);

    $this->team = Team::factory()->create();
    $this->owner = User::factory()->create();
    $this->team->members()->attach($this->owner, ['role' => 'owner']);
    $this->member = User::factory()->create();
    $this->team->members()->attach($this->member, ['role' => 'member']);

    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->destination = StandaloneDocker::firstOrCreate(['server_id' => $server->id, 'network' => 'coolify'], ['uuid' => (string) Str::uuid(), 'name' => 'docker']);
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);
});

function staticSiteArchiveFile(string $html): UploadedFile
{
    $directory = sys_get_temp_dir().'/static-archive-'.Str::random(8);
    mkdir($directory);
    $tar = new PharData("{$directory}/site.tar");
    $tar->addFromString('index.html', $html);
    $tar->compress(Phar::GZ);

    return new UploadedFile("{$directory}/site.tar.gz", 'site.tar.gz', 'application/gzip', null, true);
}

/** Uploads an archive in one chunk, like window.uploadInChunks, and answers the upload ID. */
function uploadStaticSiteArchive(mixed $test, User $user, Team $team, string $html, array $fields = []): string
{
    $uploadId = (string) Str::uuid();
    $file = staticSiteArchiveFile($html);
    $test->actingAs($user)->withSession(['currentTeam' => $team])
        ->post('/upload/static-archive', [...$fields, 'dzuuid' => $uploadId, 'dzchunkindex' => 0, 'dztotalfilesize' => $file->getSize(),
            'dzchunksize' => 10_000_000, 'dztotalchunkcount' => 1, 'dzchunkbyteoffset' => 0, 'file' => $file], ['Accept' => 'application/json'])
        ->assertCreated();

    return $uploadId;
}

function staticSiteCreateUrl(Project $project, Environment $environment, string $path = '/new/application'): string
{
    return "/project/{$project->uuid}/environment/{$environment->uuid}{$path}";
}

function archiveSiteUrl(Application $application, string $path): string
{
    return "/project/{$application->environment->project->uuid}/environment/{$application->environment->uuid}/application/{$application->uuid}{$path}";
}

it('creates a static site from an uploaded archive and opens its deployment', function () {
    $uploadId = uploadStaticSiteArchive($this, $this->owner, $this->team, '<h1>v1</h1>');

    $response = $this->actingAs($this->owner)->withSession(['currentTeam' => $this->team])
        ->postJson(staticSiteCreateUrl($this->project, $this->environment), ['flow' => 'static-archive', 'uploadId' => $uploadId, 'destination' => $this->destination->uuid])
        ->assertOk();

    $application = Application::query()->where('environment_id', $this->environment->id)->sole();
    expect($application->is_archive_source)->toBeTrue()
        ->and($application->build_pack)->toBe('static')
        ->and($application->git_commit_sha)->toMatch('/^[0-9a-f]{40}$/');
    $deployment = ApplicationDeploymentQueue::query()->where('application_id', $application->id)->sole();
    expect($deployment->commit)->toBe($application->git_commit_sha)
        ->and($response->json('redirect'))->toEndWith("/application/{$application->uuid}/deployment/{$deployment->deployment_uuid}");
});

it('shows an error and creates nothing for an upload that is not staged', function () {
    $this->actingAs($this->owner)->withSession(['currentTeam' => $this->team])
        ->postJson(staticSiteCreateUrl($this->project, $this->environment), ['flow' => 'static-archive', 'uploadId' => (string) Str::uuid(), 'destination' => $this->destination->uuid])
        ->assertStatus(422)
        ->assertJsonPath('toast.description', 'The upload was not found or has expired. Upload the archive again.');

    expect(Application::query()->count())->toBe(0);
});

it('refuses the static site creation to a member', function () {
    $this->actingAs($this->member)->withSession(['currentTeam' => $this->team])
        ->postJson(staticSiteCreateUrl($this->project, $this->environment), ['flow' => 'static-archive', 'uploadId' => (string) Str::uuid(), 'destination' => $this->destination->uuid])
        ->assertForbidden();
    $this->actingAs($this->member)->withSession(['currentTeam' => $this->team])
        ->postJson(staticSiteCreateUrl($this->project, $this->environment, '/new/static-archive/prepare-s3'))
        ->assertForbidden();

    expect(Application::query()->count())->toBe(0);
});

it('answers an error for a presigned upload when the instance has no upload storage', function () {
    $this->actingAs($this->owner)->withSession(['currentTeam' => $this->team])
        ->postJson(staticSiteCreateUrl($this->project, $this->environment, '/new/static-archive/prepare-s3'))
        ->assertStatus(422)
        ->assertJsonPath('toast.description', 'This instance has no upload storage. Upload the archive to Coolify instead.');
});

it('deploys a new version of an archive site from the General page', function () {
    $application = StaticSiteArchive::createApplication($this->environment, $this->destination);
    $uploadId = uploadStaticSiteArchive($this, $this->owner, $this->team, '<h1>v2</h1>', ['application_uuid' => $application->uuid]);

    $response = $this->actingAs($this->owner)->withSession(['currentTeam' => $this->team])
        ->postJson(archiveSiteUrl($application, '/general/archive/deploy'), ['uploadId' => $uploadId])
        ->assertOk();

    $deployment = ApplicationDeploymentQueue::query()->where('application_id', $application->id)->sole();
    expect($application->refresh()->git_commit_sha)->toBe($deployment->commit)
        ->and($response->json('redirect'))->toEndWith("/deployment/{$deployment->deployment_uuid}");
});

it('refuses a new version to a member and to another team', function () {
    $application = StaticSiteArchive::createApplication($this->environment, $this->destination);
    $otherTeam = Team::factory()->create();
    $otherOwner = User::factory()->create();
    $otherTeam->members()->attach($otherOwner, ['role' => 'owner']);

    $this->actingAs($this->member)->withSession(['currentTeam' => $this->team])
        ->postJson(archiveSiteUrl($application, '/general/archive/deploy'), ['uploadId' => (string) Str::uuid()])
        ->assertForbidden();
    $this->actingAs($otherOwner)->withSession(['currentTeam' => $otherTeam])
        ->postJson(archiveSiteUrl($application, '/general/archive/deploy'), ['uploadId' => (string) Str::uuid()])
        ->assertNotFound();

    expect(ApplicationDeploymentQueue::query()->count())->toBe(0);
});

it('refuses a new version for an application that is not an archive site', function () {
    $application = StaticSiteArchive::createApplication($this->environment, $this->destination);
    $application->update(['is_archive_source' => false]);

    $this->actingAs($this->owner)->withSession(['currentTeam' => $this->team])
        ->postJson(archiveSiteUrl($application, '/general/archive/deploy'), ['uploadId' => (string) Str::uuid()])
        ->assertOk()
        ->assertJsonPath('toasts.0.description', 'This application is not deployed from an uploaded archive.');

    expect(ApplicationDeploymentQueue::query()->count())->toBe(0);
});

it('sends the backups page of an archive site to its configuration page in both UIs', function (string $ui) {
    $application = StaticSiteArchive::createApplication($this->environment, $this->destination);

    $response = $this->actingAs($this->owner)->withSession(['currentTeam' => $this->team])
        ->get(archiveSiteUrl($application, '/backups')."?ui={$ui}")
        ->assertRedirect();

    expect(parse_url($response->headers->get('Location'), PHP_URL_PATH))->toBe(archiveSiteUrl($application, ''));
})->with(['svelte', 'livewire']);

it('updates an archive site through the API and refuses the fields that it does not use', function () {
    InstanceSettings::query()->sole()->update(['is_api_enabled' => true]);
    Once::flush();
    $application = StaticSiteArchive::createApplication($this->environment, $this->destination);
    $token = $this->owner->createToken('archive-test', ['*'], null, $this->team->id)->plainTextToken;
    $update = fn (array $fields) => $this->withToken($token)->patchJson("/api/v1/applications/{$application->uuid}", $fields);

    $update(['name' => 'renamed-site'])->assertOk();
    $update(['git_branch' => 'main', 'build_pack' => 'dockerfile'])->assertUnprocessable()->assertJsonValidationErrors(['git_branch', 'build_pack']);

    expect($application->fresh()->name)->toBe('renamed-site')
        ->and($application->fresh()->build_pack)->toBe('static');
});
