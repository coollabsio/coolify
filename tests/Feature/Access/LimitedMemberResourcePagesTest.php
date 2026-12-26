<?php

use App\Http\Middleware\HandleInertiaRequests;
use App\Http\Middleware\PreventRequestsDuringMaintenance;
use App\Livewire\Project\Database\ImportForm;
use App\Livewire\Project\Shared\Tags;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\S3Storage;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Tag;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cache;
use Livewire\Livewire;

uses(RefreshDatabase::class);

/*
 * What a member with access to one project sees of the team on the pages of a resource, in both UIs: only the tags of
 * resources that they can see, and no storages of the team in the import of a database.
 */

beforeEach(function () {
    $this->withoutMiddleware(PreventRequestsDuringMaintenance::class);
    Cache::flush();
    Server::flushIdentityMap();
    InstanceSettings::forceCreate(['id' => 0]);

    $this->team = Team::factory()->create(['show_boarding' => false]);
    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $placement = ['destination_id' => $destination->id, 'destination_type' => $destination->getMorphClass()];
    [$this->project, $hiddenProject] = Project::factory()->count(2)->create(['team_id' => $this->team->id]);
    $environment = Environment::factory()->create(['project_id' => $this->project->id]);
    $hiddenEnvironment = Environment::factory()->create(['project_id' => $hiddenProject->id]);

    $this->database = StandalonePostgresql::create([
        'name' => 'db', 'postgres_user' => 'postgres', 'postgres_password' => 'password', 'postgres_db' => 'db', 'image' => 'postgres:17',
        'status' => 'running:healthy', 'environment_id' => $environment->id, ...$placement,
    ]);
    $this->tags = collect(['hidden', 'unused', 'visible'])->mapWithKeys(fn (string $name): array => [$name => Tag::create(['name' => $name, 'team_id' => $this->team->id])->id])->all();
    Application::factory()->create(['environment_id' => $environment->id, ...$placement])->tags()->attach($this->tags['visible']);
    Application::factory()->create(['environment_id' => $hiddenEnvironment->id, ...$placement])->tags()->attach($this->tags['hidden']);
    $this->page = "/project/{$this->project->uuid}/environment/{$environment->uuid}/database/{$this->database->uuid}/tags";

    $this->signIn = function (string $actor): User {
        $grants = [
            'writer' => [['scope' => 'team', 'levels' => ['write']]],
            'limited' => [['scope' => 'project', 'uuid' => $this->project->uuid, 'levels' => ['root']]],
        ][$actor] ?? null;
        $user = User::factory()->create();
        $user->teams()->attach($this->team, ['role' => $actor === 'owner' ? 'owner' : 'member', 'access' => $grants ? json_encode($grants) : null]);
        $this->actingAs($user->fresh());
        session(['currentTeam' => $this->team]);

        return $user;
    };
});

dataset('listed tags', [
    'owner' => ['owner', ['hidden', 'unused', 'visible']],
    'member with write access to the team' => ['writer', ['hidden', 'unused', 'visible']],
    'member with access to one project' => ['limited', ['visible']],
]);

it('offers only the tags of resources that the user can see', function (string $actor, array $names) {
    ($this->signIn)($actor);

    $props = $this->withHeaders(['X-Inertia' => 'true', 'X-Inertia-Version' => (string) app(HandleInertiaRequests::class)->version(request())])
        ->get("{$this->page}?ui=svelte")->assertOk()->json('props.sectionProps');
    expect(array_column($props['available'], 'name'))->toBe($names);

    Livewire::test(Tags::class, ['resource' => $this->database])
        ->assertSet('filteredTags', fn ($tags): bool => $tags->pluck('name')->values()->all() === $names);
})->with('listed tags');

it('attaches by id only a tag of a resource that the user can see', function (string $actor, array $names) {
    ($this->signIn)($actor);

    foreach ($this->tags as $name => $id) {
        $expected = in_array($name, $names, true) ? 200 : 404;

        $this->postJson("{$this->page}/attach", ['id' => $id])->assertStatus($expected);
        expect($this->database->tags()->pluck('name')->all())->toBe($expected === 200 ? [$name] : []);
        $this->database->tags()->detach();

        Livewire::test(Tags::class, ['resource' => $this->database])->call('addTag', (string) $id)->assertStatus($expected);
        expect($this->database->tags()->pluck('name')->all())->toBe($expected === 200 ? [$name] : []);
        $this->database->tags()->detach();
    }
})->with('listed tags');

it('offers the visible tags after the session switches to another team', function () {
    $user = ($this->signIn)('limited');
    $ownTeam = Team::factory()->create();
    $user->teams()->attach($ownTeam, ['role' => 'owner']);
    $this->actingAs($user->fresh());
    $component = Livewire::test(Tags::class, ['resource' => $this->database]);
    session(['currentTeam' => $ownTeam]);

    $component->call('loadTags')->assertSet('filteredTags', fn ($tags): bool => $tags->pluck('name')->values()->all() === ['visible']);
    $component->call('addTag', (string) $this->tags['hidden'])->assertNotFound();
    expect($this->database->tags()->count())->toBe(0);
});

class LimitedMemberImportForm extends ImportForm
{
    public function mount($database = null): void
    {
        $this->resourceId = $database->id;
        $this->resourceType = $database::class;
        $this->loadAvailableS3Storages();
    }

    public function render(): string
    {
        return '<div></div>';
    }
}

it('lists the S3 storages for an import only to a user of the team credentials', function (string $actor, array $names) {
    S3Storage::create(['region' => 'us-east-1', 'key' => 'key', 'secret' => 'secret', 'bucket' => 'backups', 'endpoint' => 'https://s3.example.com', 'is_usable' => true, 'team_id' => $this->team->id, 'name' => 'team-s3']);
    ($this->signIn)($actor);

    expect($this->getJson("/resources/database-import/database/{$this->database->uuid}")->assertOk()->json('form.storages.*.name'))->toBe($names);
    Livewire::test(LimitedMemberImportForm::class, ['database' => $this->database])
        ->assertSet('availableS3Storages', fn (array $storages): bool => array_column($storages, 'name') === $names);
})->with([
    'owner' => ['owner', ['team-s3']],
    'member with write access to the team' => ['writer', ['team-s3']],
    'member with access to one project' => ['limited', []],
    'member' => ['member', []],
]);
